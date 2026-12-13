package broker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yingyx/sjtu-bridge/contracts"
	adapter "github.com/yingyx/sjtu-bridge/internal/adapters/mcp"
	"github.com/yingyx/sjtu-bridge/internal/adapters/sdkstdio"
	"github.com/yingyx/sjtu-bridge/internal/link"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

// HTTP Server.Close does not own hijacked connections. Track both pending
// handoffs and established sessions until their adapters have returned.
type sessionGroup struct {
	mu      sync.Mutex
	stopped bool
	active  map[*session]string
	wg      sync.WaitGroup
}

type session struct {
	context.Context
	cancel context.CancelFunc
	api    sessionAPI
}

func (b *Broker) reserve(token string) (*session, error) {
	app, err := b.Store.ApplicationID(token)
	if err != nil {
		return nil, err
	}
	g := &b.sessions
	g.mu.Lock()
	defer g.mu.Unlock()
	count := 0
	for _, id := range g.active {
		if id == app {
			count++
		}
	}
	if g.stopped || len(g.active) >= 16 || count >= 4 {
		return nil, contracts.Fail("RATE_LIMITED", "Local session capacity reached")
	}
	if g.active == nil {
		g.active = make(map[*session]string)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{ctx, cancel, sessionAPI{b, token, app}}
	g.active[s] = app
	g.wg.Add(1)
	return s, nil
}

func (s *session) release() {
	s.cancel()
	g := &s.api.b.sessions
	g.mu.Lock()
	delete(g.active, s)
	g.mu.Unlock()
	g.wg.Done()
}

func (g *sessionGroup) close() {
	g.mu.Lock()
	g.stopped = true
	for s := range g.active {
		s.cancel()
	}
	g.mu.Unlock()
	g.wg.Wait()
}

func (b *Broker) registerSessions(mux *http.ServeMux) {
	mux.HandleFunc("/v1/mcp", b.openMCP)
	mux.HandleFunc("/v1/sdk/attach", b.attachSDK)
}

func (b *Broker) openMCP(w http.ResponseWriter, r *http.Request) {
	focus := r.Header.Get("X-Sjtu-Focus")
	if r.Method != "GET" || r.ContentLength != 0 || r.Header.Get("Connection") != "Upgrade" ||
		r.Header.Get("Upgrade") != link.Upgrade || !link.ValidFocus(focus) || len(r.Header.Values("X-Sjtu-Focus")) > 1 {
		writeError(w, contracts.Fail("INVALID_ARGUMENT", "Invalid local MCP upgrade"))
		return
	}
	s, err := b.reserve(bearer(r))
	if err != nil {
		writeError(w, err)
		return
	}
	defer s.release()
	c, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		writeError(w, contracts.Fail("BROKER_UNAVAILABLE", "Local upgrade unavailable"))
		return
	}
	defer c.Close()
	stop := context.AfterFunc(s.Context, func() { c.Close() })
	defer stop()
	server, err := adapter.NewRemoteFocused(s.Context, s.api, focus)
	if err != nil {
		return
	}
	if _, err = io.WriteString(c, link.Accepted); err != nil || c.SetDeadline(time.Time{}) != nil {
		return
	}
	s.run(c, buf.Reader, server)
}

const handoffTimeout = 5 * time.Second

// The helper submits two independent challenges over the authenticated
// Broker connection. Only a fresh address goes back through its stdout.
func (b *Broker) attachSDK(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Proof []byte `json:"proof"`
	}
	if r.Method != "POST" || r.ContentLength > 512 || decode(r, &q) != nil || len(q.Proof) != 64 || bytes.Equal(q.Proof[:32], q.Proof[32:]) {
		clear(q.Proof)
		writeError(w, contracts.Fail("INVALID_ARGUMENT", "Invalid SDK handshake"))
		return
	}
	s, err := b.reserve(bearer(r))
	if err != nil {
		clear(q.Proof)
		writeError(w, err)
		return
	}
	l, endpoint, err := local.ListenSession(b.Endpoint)
	if err != nil {
		clear(q.Proof)
		s.release()
		writeError(w, contracts.Fail("BROKER_UNAVAILABLE", "Private local stream unavailable"))
		return
	}
	go s.acceptSDK(l, q.Proof)
	writeJSON(w, map[string]string{"endpoint": endpoint})
}

func (s *session) acceptSDK(l net.Listener, proof []byte) {
	defer s.release()
	defer clear(proof)
	deadline := time.Now().Add(handoffTimeout)
	timer := time.AfterFunc(handoffTimeout, func() { l.Close() })
	stop := context.AfterFunc(s.Context, func() { l.Close() })
	c, err := l.Accept()
	timer.Stop()
	stop()
	l.Close()
	if err != nil {
		return
	}
	defer c.Close()
	stop = context.AfterFunc(s.Context, func() { c.Close() })
	defer stop()
	if c.SetDeadline(deadline) != nil {
		return
	}
	if _, err = c.Write(proof[:32]); err != nil {
		return
	}
	var reply [32]byte
	_, err = io.ReadFull(c, reply[:])
	ok := err == nil && subtle.ConstantTimeCompare(reply[:], proof[32:]) == 1
	clear(reply[:])
	clear(proof)
	if !ok || c.SetDeadline(time.Time{}) != nil {
		return
	}
	s.run(c, bufio.NewReader(c), nil)
}

func (s *session) run(c net.Conn, buf *bufio.Reader, server *sdk.Server) {
	stream := &sessionStream{session: s, conn: c, pending: make(map[string]storage.Publication), sdkGreeting: server == nil}
	// Keep reading during upstream work so a disconnect cancels the operation.
	in, out := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer s.cancel()
		defer out.Close()
		stream.feed(buf, out, server != nil)
	}()
	if server == nil {
		_ = sdkstdio.ServeConnected(s.Context, in, stream, s.api)
	} else {
		_ = server.Run(s.Context, &sdk.IOTransport{Reader: in, Writer: stream})
	}
	in.Close()
	c.Close()
	<-done
}
