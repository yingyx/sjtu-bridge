package broker

import (
	"net/http"
	"time"

	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

// IPC records cover decisions outside the private Engine. Never log a path,
// request field, rejected identity, response body, or untrusted error text.
type ipcAudit struct {
	http.ResponseWriter
	event   storage.AuditEvent
	covered bool
	failed  bool
}

func (w *ipcAudit) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *ipcAudit) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.event.Bytes += n
	if err != nil || n != len(p) {
		w.failed = true
	}
	return n, err
}

func (w *ipcAudit) ownerAction(action string) {
	switch action {
	case "status_page", "verify", "courses", "resources", "import", "app_create", "app_rotate", "app_revoke", "grant", "grant_revoke", "credential_remove":
		w.event.Operation = "owner." + action
	}
}

func (b *Broker) auditIPC(w http.ResponseWriter, r *http.Request) *ipcAudit {
	op := "ipc"
	switch r.URL.Path {
	case "/owner/v1/manage":
		op = "owner"
	case "/v1/mcp":
		op = "mcp.connect"
	case "/v1/sdk/attach":
		op = "sdk.attach"
	case "/v1/invoke":
		op = "invoke"
	case "/v1/doctor":
		op = "doctor"
	case "/v1/capabilities":
		op = "discover"
	case "/v1/content/read":
		op = "content.read"
	case "/v1/content/describe":
		op = "content.describe"
	}
	a := &ipcAudit{ResponseWriter: w, event: storage.AuditEvent{Operation: op, RequestID: local.Random(), Decision: "allow", Code: "OK"}}
	if op != "owner" && op != "ipc" {
		a.event.ClientID, _ = b.Store.ApplicationID(bearer(r))
	}
	return a
}

func (b *Broker) finishIPC(a *ipcAudit, start time.Time) {
	if a.covered {
		return
	}
	if a.failed {
		a.event.Decision, a.event.Code = "error", "RESPONSE_INCOMPLETE"
	}
	a.event.ElapsedMS = time.Since(start).Milliseconds()
	// Rejections and non-private observations are best effort. Mandatory
	// private publication and committed changes keep their original gates.
	_ = b.Engine.Audit.Write(a.event)
}
