package broker

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/internal/storage"
)

type ipcEvents []storage.AuditEvent

func (a *ipcEvents) Write(e storage.AuditEvent) error { *a = append(*a, e); return nil }

func TestIPCAuditCoversRejectionsWithoutTrustingInput(t *testing.T) {
	h := setup(t)
	var events ipcEvents
	h.b.Engine.Audit = &events
	handler := h.b.Handler()
	for _, tc := range []struct{ method, path, token, body, op, identity, decision string }{
		{"GET", "/v1/doctor", "PRIVATE_TOKEN", "", "doctor", "", "deny"},
		{"GET", "/v1/doctor", h.a, "", "doctor", "a", "allow"},
		{"POST", "/v1/doctor", h.a, "", "doctor", "a", "deny"},
		{"GET", "/v1/capabilities", "PRIVATE_TOKEN", "", "discover", "", "deny"},
		{"GET", "/v1/capabilities", h.a, "", "discover", "a", "allow"},
		{"GET", "/v1/invoke", h.a, "", "invoke", "a", "deny"},
		{"POST", "/owner/v1/manage", h.a, `{"action":"app_revoke","client_id":"PRIVATE_APP"}`, "owner", "", "deny"},
		{"POST", "/owner/v1/manage", h.b.Owner, `{"action":"grant_revoke","grant_id":"PRIVATE_GRANT"}`, "owner.grant_revoke", "", "deny"},
		{"POST", "/owner/v1/manage", h.b.Owner, `{"action":"PRIVATE_ACTION","account_ref":"PRIVATE_USER"}`, "owner", "", "deny"},
		{"POST", "/owner/v1/manage", h.b.Owner, `{"action":"status_page"}`, "owner.status_page", "", "allow"},
		{"POST", "/v1/invoke", h.a, `{"capability":"PRIVATE_CAPABILITY","input":{}}`, "invoke.public", "a", "deny"},
		{"POST", "/v1/invoke", h.a, `{"capability":"PRIVATE_A","CAPABILITY":"PRIVATE_B","input":{}}`, "invoke", "a", "deny"},
		{"POST", "/v1/content/read", h.a, `{"PRIVATE_FIELD":"x"}`, "content.read", "a", "deny"},
		{"POST", "/PRIVATE_URL", h.a, "", "ipc", "", "deny"},
	} {
		events = nil
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Host = "bridge.local"
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if len(events) != 1 {
			t.Fatalf("%s: got %d audit records", tc.op, len(events))
		}
		e := events[0]
		raw, _ := json.Marshal(e)
		if e.Operation != tc.op || e.ClientID != tc.identity || e.Decision != tc.decision || e.RequestID == "" || e.Code == "" || (w.Code == 200) != (tc.decision == "allow") || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), h.a) || strings.Contains(string(raw), h.b.Owner) {
			t.Fatalf("%s: unexpected audit projection or response %d", tc.op, w.Code)
		}
	}
}
