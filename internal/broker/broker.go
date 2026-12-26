// Package broker owns local IPC, owner management, and the single private Engine.
package broker

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/app"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/engine"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/providers/acmoj"
	"github.com/yingyx/sjtu-bridge/internal/providers/activity"
	"github.com/yingyx/sjtu-bridge/internal/providers/bath"
	"github.com/yingyx/sjtu-bridge/internal/providers/calendar"
	"github.com/yingyx/sjtu-bridge/internal/providers/campuscard"
	"github.com/yingyx/sjtu-bridge/internal/providers/canvas"
	"github.com/yingyx/sjtu-bridge/internal/providers/dekt"
	"github.com/yingyx/sjtu-bridge/internal/providers/electric"
	"github.com/yingyx/sjtu-bridge/internal/providers/fitness"
	"github.com/yingyx/sjtu-bridge/internal/providers/jcourse"
	"github.com/yingyx/sjtu-bridge/internal/providers/meeting"
	"github.com/yingyx/sjtu-bridge/internal/providers/mlearning"
	"github.com/yingyx/sjtu-bridge/internal/providers/myportal"
	"github.com/yingyx/sjtu-bridge/internal/providers/pan"
	"github.com/yingyx/sjtu-bridge/internal/providers/shuiyuan"
	"github.com/yingyx/sjtu-bridge/internal/providers/sjtumail"
	"github.com/yingyx/sjtu-bridge/internal/providers/teaching"
	"github.com/yingyx/sjtu-bridge/internal/providers/transcribe"
	"github.com/yingyx/sjtu-bridge/internal/storage"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

type Broker struct {
	adminMu     sync.Mutex
	sessions    sessionGroup
	Store       *storage.Store
	Engine      *engine.Personal
	Content     *engine.ContentStore
	Owner       string
	Endpoint    string
	public      publicAPI
	publicErr   error
	publicClose func()
	closeOnce   sync.Once
}

type publicAPI interface {
	Capabilities() []contracts.Capability
	Invoke(context.Context, contracts.Invocation) (contracts.Response, error)
}

func New(s *storage.Store, p domain.Canvas, a engine.Auditor, owner, endpoint string) *Broker {
	public, close, err := app.New("public")
	personal := engine.NewPersonal(s, p, a)
	content := engine.NewContentStore(personal)
	personal.Content = content
	return &Broker{Store: s, Engine: personal, Content: content, Owner: owner, Endpoint: endpoint, public: public, publicErr: err, publicClose: close}
}

// Close releases the shared public transport. Store ownership stays with the caller.
func (b *Broker) Close() {
	b.closeOnce.Do(func() {
		b.sessions.close()
		if b.Content != nil {
			b.Content.Close()
		}
		if b.publicClose != nil {
			b.publicClose()
		}
	})
}
func Initialize() error {
	d, e := local.DataDir()
	if e != nil {
		return storageError()
	}
	if e = local.SecureDir(d); e != nil {
		return storageError()
	}
	unlock, e := local.Lock(d)
	if e != nil {
		return contracts.Fail("BROKER_UNAVAILABLE", "Another Broker holds the singleton lock")
	}
	defer unlock()
	return storage.Init(d, storage.SystemKeyring{})
}
func storageError() error {
	return contracts.Fail("STORAGE_UNAVAILABLE", "Private local storage is unavailable or unsafe")
}
func Run(ctx context.Context) error {
	// Only tune the dedicated Broker process. Short-lived clients and
	// applications embedding the library keep their own runtime policy.
	if os.Getenv("GOGC") == "" && os.Getenv("GOMEMLIMIT") == "" {
		previous := debug.SetGCPercent(50)
		defer debug.SetGCPercent(previous)
	}
	d, e := local.DataDir()
	if e != nil {
		return storageError()
	}
	if e = local.Check(d); e != nil {
		return storageError()
	}
	unlock, e := local.Lock(d)
	if e != nil {
		return contracts.Fail("BROKER_UNAVAILABLE", "Another Broker holds the singleton lock")
	}
	defer unlock()
	audit := &storage.Audit{Path: filepath.Join(d, "audit.jsonl")}
	run := beginRun(d, audit)
	err := serveLocked(ctx, d, run)
	run.finish(err)
	return err
}

func serveLocked(ctx context.Context, d string, run *runRecord) error {
	audit := run.audit
	s, e := storage.Open(d, storage.SystemKeyring{})
	if e != nil {
		return e
	}
	defer s.Close()
	owner, e := storage.Owner(storage.SystemKeyring{})
	if e != nil {
		return e
	}
	endpoint, e := local.Endpoint()
	if e != nil {
		return storageError()
	}
	l, e := local.Listen(endpoint)
	if e != nil {
		return contracts.Fail("BROKER_UNAVAILABLE", "Cannot open private local endpoint")
	}
	upstream := transport.NewSecure(canvas.Host, canvas.Allowed)
	defer upstream.Close()
	maintenanceCtx, stopMaintenance := context.WithCancel(ctx)
	defer stopMaintenance()
	go audit.Maintain(maintenanceCtx)
	recordings := transport.NewSecure(canvas.RecordingHost, canvas.RecordingAllowed)
	defer recordings.Close()
	b := New(s, canvas.Service{Client: upstream, RecordingClient: recordings}, audit, owner, endpoint)
	teachingService, closeTeaching := teaching.New()
	defer closeTeaching()
	acmojService, closeAcmoj := acmoj.New()
	defer closeAcmoj()
	fitnessService, closeFitness := fitness.New()
	defer closeFitness()
	mailService, closeMail := sjtumail.New()
	defer closeMail()
	activityService, closeActivity := activity.New()
	defer closeActivity()
	dektService, closeDekt := dekt.New()
	defer closeDekt()
	electricService, closeElectric := electric.New()
	defer closeElectric()
	bathService, closeBath := bath.New()
	defer closeBath()
	jcourseService, closeJCourse := jcourse.New()
	defer closeJCourse()
	panService, closePan := pan.New()
	defer closePan()
	forumService, closeForum := shuiyuan.New()
	defer closeForum()
	ml, closeML := mlearning.New()
	defer closeML()
	card, closeCard := campuscard.New()
	defer closeCard()
	cal, closeCal := calendar.New()
	defer closeCal()
	my, closeMy := myportal.New()
	defer closeMy()
	meet, closeMeet := meeting.New()
	defer closeMeet()
	ai, closeAI := transcribe.New()
	defer closeAI()
	b.Engine.CampusProviders = map[string]domain.Campus{"acmoj": acmojService, "fitness": fitnessService, "teaching": teachingService, "sjtumail": mailService, "activity": activityService, "dekt": dektService, "electric": electricService, "bath": bathService, "jcourse": jcourseService, "pan": panService, "shuiyuan": forumService, "mlearning": ml, "campuscard": card, "calendar": cal, "myportal": my, "meeting": meet, "transcribe": ai}
	run.serving = true
	return b.Serve(ctx, l)
}
func (b *Broker) Serve(ctx context.Context, l net.Listener) error {
	defer b.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer l.Close()
	if b.publicErr != nil {
		return engine.Safe(b.publicErr)
	}
	server := &http.Server{Handler: b.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			b.Engine.Invalidate("", "")
			server.Close()
		case <-done:
		}
	}()
	e := server.Serve(l)
	if errors.Is(e, http.ErrServerClosed) || ctx.Err() != nil {
		return nil
	}
	return contracts.Fail("BROKER_UNAVAILABLE", "Local Broker stopped")
}
func (b *Broker) Handler() http.Handler {
	mux := http.NewServeMux()
	b.registerContent(mux)
	b.registerSessions(mux)
	// Authenticate without expanding the grant catalog or reading credentials.
	mux.HandleFunc("/v1/doctor", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, contracts.Fail("PERMISSION_DENIED", "Method denied"))
			return
		}
		if err := b.Store.PublishApplication(bearer(r), func() error {
			writeJSON(w, local.Build())
			return nil
		}); err != nil {
			writeError(w, err)
		}
	})
	mux.HandleFunc("/v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writeError(w, contracts.Fail("PERMISSION_DENIED", "Method denied"))
			return
		}
		e := b.discover(bearer(r), func(caps []contracts.Capability) error {
			writeJSONBounded(w, caps, contracts.MaxDiscoveryJSONBytes)
			return nil
		})
		if e != nil {
			writeError(w, e)
			return
		}
	})
	mux.HandleFunc("/v1/invoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			writeError(w, contracts.Fail("PERMISSION_DENIED", "Method denied"))
			return
		}
		var inv contracts.Invocation
		if e := decode(r, &inv); e != nil {
			writeError(w, e)
			return
		}
		a := w.(*ipcAudit)
		if _, known := contracts.PersonalMetadata(inv.Capability); known {
			a.event.Operation = "invoke.private"
			a.event.Capability = inv.Capability
		} else {
			a.event.Operation = "invoke.public"
		}
		published := false
		e := b.invoke(r.Context(), bearer(r), inv, func(buf []byte) error {
			published = true
			a.covered = a.event.Operation == "invoke.private"
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", itoa(len(buf)))
			n, e := w.Write(buf)
			if e == nil && n != len(buf) {
				return io.ErrShortWrite
			}
			return e
		})
		if e != nil && !published {
			writeError(w, e)
		}
	})
	mux.HandleFunc("/owner/v1/manage", func(w http.ResponseWriter, r *http.Request) {
		t := bearer(r)
		if len(t) != 64 || len(b.Owner) != 64 || subtle.ConstantTimeCompare([]byte(t), []byte(b.Owner)) != 1 {
			writeError(w, contracts.Fail("CLIENT_UNAUTHORIZED", "Owner authentication required"))
			return
		}
		if r.Method != "POST" {
			writeError(w, contracts.Fail("PERMISSION_DENIED", "Method denied"))
			return
		}
		var q AdminRequest
		if e := decode(r, &q); e != nil {
			writeError(w, e)
			return
		}
		defer clear(q.Secret)
		a := w.(*ipcAudit)
		a.ownerAction(q.Action)
		v, e := b.Manage(r.Context(), q)
		if e != nil {
			writeError(w, e)
			return
		}
		switch q.Action {
		case "import", "app_create", "app_rotate", "app_revoke", "grant", "grant_revoke", "credential_remove":
			// b.changed already recorded the authoritative state revision.
			a.covered = true
		}
		if courses, ok := v.(courseSelection); ok {
			e = b.Store.PublishCredential(courses.credential, func() error {
				writeJSON(w, courses.courses)
				return nil
			})
			if e != nil {
				writeError(w, e)
			}
			return
		}
		if verified, ok := v.(sourceVerification); ok {
			e = b.Store.PublishSourceCredential(verified.source, func() error { writeJSON(w, map[string]string{"account_ref": verified.account}); return nil })
			if e != nil {
				writeError(w, e)
			}
			return
		}
		if binding, ok := v.(resourceVerification); ok {
			e = b.Store.PublishSourceCredential(binding.source, func() error {
				writeJSON(w, map[string]any{"account_ref": binding.account, "resource_refs": []string{binding.resource}})
				return nil
			})
			if e != nil {
				writeError(w, e)
			}
			return
		}
		if categories, ok := v.(categoryVerification); ok {
			e = b.Store.PublishCredential(categories.credential, func() error {
				writeJSON(w, categories.payload())
				return nil
			})
			if e != nil {
				writeError(w, e)
			}
			return
		}
		writeJSON(w, v)
	})
	return http.HandlerFunc(func(raw http.ResponseWriter, r *http.Request) {
		w := b.auditIPC(raw, r)
		defer b.finishIPC(w, time.Now())
		w.Header().Set("Cache-Control", "no-store")
		if b.publicErr != nil {
			writeError(w, b.publicErr)
			return
		}
		if w.event.Operation == "ipc" || r.URL.RawQuery != "" || r.URL.Host != "" || r.Host != "bridge.local" || r.URL.RawPath != "" {
			writeError(w, contracts.Fail("PERMISSION_DENIED", "Invalid local request"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (b *Broker) discover(token string, send func([]contracts.Capability) error) error {
	return b.Engine.Discover(token, func(private []contracts.Capability) error {
		if b.publicErr != nil {
			return b.publicErr
		}
		caps := append(b.public.Capabilities(), private...)
		sort.Slice(caps, func(i, j int) bool { return caps[i].ID < caps[j].ID })
		return send(caps)
	})
}

func (b *Broker) invoke(ctx context.Context, token string, inv contracts.Invocation, send func([]byte) error) error {
	// An explicit connection always requires a valid application, including for
	// public queries. Do not build a full capability catalog for authentication.
	if _, err := b.Store.ApplicationID(token); err != nil {
		return err
	}
	_, canvasRead := contracts.CanvasRules(inv.Capability)
	if _, campus := contracts.CampusRules(inv.Capability); campus || contracts.IsMailWrite(inv.Capability) || contracts.IsPanWrite(inv.Capability) || inv.Capability == contracts.AssignmentsCapability || canvasRead {
		return b.Engine.Invoke(ctx, token, inv, send)
	}
	if b.publicErr != nil {
		return b.publicErr
	}
	return b.Engine.Do(ctx, func(ctx context.Context) error {
		if _, err := b.Store.ApplicationID(token); err != nil {
			return err
		}
		// All upstream I/O runs outside the Store locks and revocation fences.
		result, err := b.public.Invoke(ctx, inv)
		if err != nil {
			return err
		}
		buf, err := json.Marshal(result)
		if err != nil || len(buf) > contracts.MaxJSONBytes {
			return contracts.Fail("RESPONSE_TOO_LARGE", "Response exceeds 256 KiB")
		}
		return b.Store.PublishApplication(token, func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return send(buf)
		})
	})
}
func bearer(r *http.Request) string {
	v := r.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(v, "Bearer ")
}
func decode(r *http.Request, v any) error {
	b, e := io.ReadAll(io.LimitReader(r.Body, contracts.MaxJSONBytes+1))
	defer clear(b)
	if e != nil || len(b) > contracts.MaxJSONBytes {
		return contracts.Fail("RESPONSE_TOO_LARGE", "Input exceeds 256 KiB")
	}
	var fields map[string]json.RawMessage
	if strictjson.Decode(b, &fields) != nil || fields == nil {
		return contracts.Fail("INVALID_ARGUMENT", "Expected one unambiguous JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return contracts.Fail("INVALID_ARGUMENT", "Expected one versioned JSON request")
	}
	return nil
}
func writeJSON(w http.ResponseWriter, v any) {
	writeJSONBounded(w, v, contracts.MaxJSONBytes)
}
func writeJSONBounded(w http.ResponseWriter, v any, limit int) {
	buf, e := json.Marshal(v)
	if e != nil || len(buf) > limit {
		writeError(w, contracts.Fail("RESPONSE_TOO_LARGE", "Response exceeds endpoint byte limit"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(buf)
}
func writeError(w http.ResponseWriter, e error) {
	safe := engine.Safe(e).(*contracts.Error)
	if a, ok := w.(*ipcAudit); ok {
		a.event.Code, a.event.Decision = safe.Code, "deny"
		// Private failures have already passed through privateRequest.finish.
		a.covered = safe.RequestID != "" && (a.event.Operation == "invoke.private" || a.event.Operation == "content.read" || a.event.Operation == "content.describe")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]any{"error": safe})
}
