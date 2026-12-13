package broker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

func TestOwnerStatusPagesAndGrantLifecycle(t *testing.T) {
	h := setup(t)
	now := time.Now()
	// More than a single owner response, with each application well below
	// the grant count limit. No campus requests or real credentials.
	err := h.b.Store.Update(nil, func(s *storage.State) error {
		s.Grants = map[string]storage.Grant{}
		courses := make([]string, 100)
		for i := range courses {
			courses[i] = fmt.Sprintf("canvas:course:%d", 999999999999999999-i)
		}
		for i := 0; i < 5; i++ {
			app := fmt.Sprintf("app-%d", i)
			a := s.Apps["a"]
			a.ID = app
			a.TokenHash = storage.Hash(app)
			s.Apps[app] = a
			for j, id := range contracts.CanvasCapabilityIDs() {
				rules, _ := contracts.CanvasRules(id)
				key := fmt.Sprintf("%s-%03d", app, j)
				g := storage.Grant{ID: key, ClientID: app, Capability: id, Version: "1", Generation: 1, Active: j != 1, CredentialID: h.cred, AccountRef: "canvas:user:7", View: rules.View, Courses: courses, Limit: 1, Expires: now.Add(time.Hour)}
				if j == 0 {
					g.Expires = now.Add(-time.Second)
				}
				s.Grants[key] = g
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := h.b.Handler()
	calls := 0
	fetch := func(q AdminRequest, page *statusPage) error {
		calls++
		raw, _ := json.Marshal(q)
		r := httptest.NewRequest(http.MethodPost, "/owner/v1/manage", bytes.NewReader(raw))
		r.Host = "bridge.local"
		r.Header.Set("Authorization", "Bearer "+h.b.Owner)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || w.Body.Len() > contracts.MaxJSONBytes || strings.Contains(w.Body.String(), "token_hash") {
			t.Fatalf("invalid owner status: %d, %d bytes", w.Code, w.Body.Len())
		}
		return json.Unmarshal(w.Body.Bytes(), page)
	}
	type result struct {
		Apps        []appSummary
		Credentials map[string]storage.Credential
		Grants      map[string]grantSummary
	}
	var all, filtered, credentials result
	if err := readStatus(AdminRequest{}, &all, fetch); err != nil || calls < 2 || len(all.Grants) != 5*len(contracts.CanvasCapabilityIDs()) {
		t.Fatalf("incomplete large state (%d calls): %v", calls, err)
	}
	if err := readStatus(AdminRequest{ClientID: "app-1", StatusView: "grants"}, &filtered, fetch); err != nil || len(filtered.Grants) != len(contracts.CanvasCapabilityIDs()) || len(filtered.Apps)+len(filtered.Credentials) != 0 {
		t.Fatalf("grant projection: %v", err)
	}
	if filtered.Grants["app-1-000"].Status != "expired" || filtered.Grants["app-1-001"].Status != "revoked" || filtered.Grants["app-1-002"].Status != "active" {
		t.Fatal("grant lifecycle state")
	}
	if err := readStatus(AdminRequest{StatusView: "credentials"}, &credentials, fetch); err != nil || len(credentials.Credentials) != 1 || len(credentials.Apps)+len(credentials.Grants) != 0 {
		t.Fatalf("credential projection: %v", err)
	}
	var out json.RawMessage
	err = readStatus(AdminRequest{}, &out, func(q AdminRequest, page *statusPage) error {
		if q.StatusOffset != 0 {
			_, err := h.b.Manage(context.Background(), AdminRequest{Action: "app_revoke", ClientID: "app-2"})
			if err != nil {
				t.Fatal(err)
			}
		}
		p, err := h.b.Manage(context.Background(), q)
		if err == nil {
			*page = p.(statusPage)
		}
		return err
	})
	if err == nil || err.(*contracts.Error).Code != "STATUS_CHANGED" || len(out) != 0 {
		t.Fatalf("mixed revisions: %v", err)
	}
}
