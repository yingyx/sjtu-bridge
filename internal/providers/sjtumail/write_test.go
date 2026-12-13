package sjtumail

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

type writeHTTP struct {
	*fake
	folder, flags, subject, text, mod                                      string
	writes                                                                 int
	shared, scheduled, recipient, attachment, conflict, unknown, wrongPost bool
	folderNode                                                             func(string, map[string]any)
}

func (f *writeHTTP) Post(ctx context.Context, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
	var r struct {
		Header struct {
			Context map[string]json.RawMessage `json:"context"`
		} `json:"Header"`
		Body map[string]map[string]any `json:"Body"`
	}
	if json.Unmarshal(b, &r) != nil || len(r.Body) != 1 {
		f.t.Fatal("invalid SOAP envelope")
	}
	if r.Body["GetInfoRequest"] != nil {
		return f.fake.Post(ctx, u, h, b)
	}
	if u.String() != endpoint || h.Get("X-Zimbra-Csrf-Token") == "" || strings.Contains(h.Get("Cookie"), "JAAuthCookie") {
		f.t.Fatal("unreviewed credential destination")
	}
	for _, denied := range []string{"account", "targetServer", "session", "userAgent"} {
		if r.Header.Context[denied] != nil {
			f.t.Fatal("delegated context")
		}
	}
	var response map[string]any
	if p := r.Body["GetFolderRequest"]; p != nil {
		selector := p["folder"].(map[string]any)
		folder, ok := selector["l"].(string)
		if !ok || len(selector) != 1 || p["depth"] != float64(0) || p["tr"] != float64(0) {
			f.t.Fatal("GetFolder must use official l selector without mount traversal")
		}
		node := map[string]any{"id": folder, "l": "1", "view": "message"}
		if f.folderNode != nil {
			f.folderNode(folder, node)
		}
		if f.shared && folder != "1" {
			node["acl"] = map[string]any{"grant": []any{map[string]any{"gt": "all", "perm": "r"}}}
		}
		response = map[string]any{"GetFolderResponse": map[string]any{"folder": node}}
	} else if p := r.Body["GetMsgRequest"]; p != nil {
		m := p["m"].(map[string]any)
		if m["read"] != float64(0) || m["wantModSeq"] != float64(1) || (m["max"] != float64(1) && m["max"] != float64(contracts.MailDraftMaxBytes+1)) {
			f.t.Fatal("unsafe preflight read")
		}
		folder := f.folder
		if f.wrongPost && f.writes > 0 {
			folder = "3"
		}
		node := map[string]any{"id": m["id"], "l": folder, "f": f.flags, "ms": f.mod, "su": f.subject, "mp": []any{map[string]any{"ct": "text/plain", "content": f.text, "s": len(f.text)}}}
		if f.scheduled {
			node["autoSendTime"] = 123
		}
		if f.recipient {
			node["e"] = []any{map[string]any{"t": "t", "a": "synthetic@example.invalid"}}
		}
		if f.attachment {
			node["mp"] = []any{map[string]any{"ct": "application/pdf", "filename": "synthetic.pdf", "s": 5}}
		}
		response = map[string]any{"GetMsgResponse": map[string]any{"m": []any{node}}}
	} else {
		f.writes++
		if f.unknown {
			return transport.Reply{}, errors.New("synthetic network error")
		}
		if f.conflict {
			return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"Body":{"Fault":{"Code":"mail.MODIFY_CONFLICT","Reason":"DO_NOT_RETURN"}}}`)}, nil
		}
		if p := r.Body["MsgActionRequest"]; p != nil {
			var change struct {
				Token string `json:"token"`
				Type  string `json:"type"`
			}
			if json.Unmarshal(r.Header.Context["change"], &change) != nil || change.Token != "19" || change.Type != "mod" {
				f.t.Fatal("missing atomic modification condition")
			}
			a := p["action"].(map[string]any)
			op := a["op"].(string)
			if a["id"] != "7" {
				f.t.Fatal("not a single selected message")
			}
			if op == "read" || op == "!read" {
				if len(a) != 2 {
					f.t.Fatal("flag operation contains extra options")
				}
				f.flags = ""
				if op == "!read" {
					f.flags = "u"
				}
			} else if op == "move" {
				if len(a) != 3 || a["l"] != "16" {
					f.t.Fatal("move target escaped pair")
				}
				f.folder = "16"
			} else {
				f.t.Fatal("unreviewed action")
			}
			response = map[string]any{"MsgActionResponse": map[string]any{"action": map[string]any{"id": "7", "op": op}}}
		} else if p := r.Body["SaveDraftRequest"]; p != nil {
			m := p["m"].(map[string]any)
			if p["wantModSeq"] != float64(1) || m["l"] != "6" {
				f.t.Fatal("non-system draft save")
			}
			for key := range m {
				if key != "id" && key != "l" && key != "su" && key != "mp" {
					f.t.Fatal("unsafe draft field")
				}
			}
			if m["id"] != nil {
				if m["id"] != "7" || r.Header.Context["change"] == nil {
					f.t.Fatal("unconditional draft replacement")
				}
			} else if r.Header.Context["change"] != nil {
				f.t.Fatal("new draft unexpectedly overwrites an item")
			}
			f.subject = m["su"].(map[string]any)["_content"].(string)
			parts := m["mp"].([]any)
			part := parts[0].(map[string]any)
			if len(parts) != 1 || len(part) != 2 || part["ct"] != "text/plain" {
				f.t.Fatal("unsafe MIME tree")
			}
			f.text = part["content"].(map[string]any)["_content"].(string)
			f.folder, f.flags = "6", "d"
			response = map[string]any{"SaveDraftResponse": map[string]any{"m": []any{map[string]any{"id": "7", "l": "6", "f": "d", "ms": "20"}}}}
		} else {
			f.t.Fatal("unreviewed write")
		}
		f.mod = "20"
	}
	raw, _ := json.Marshal(map[string]any{"Body": response})
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/soap+json"}}, Body: raw}, nil
}
func writeService(t *testing.T) (Service, *writeHTTP) {
	f := &writeHTTP{fake: &fake{t: t}, folder: "2", flags: "u", mod: "19", subject: "合成草稿", text: "旧正文"}
	s := fakeService(f.fake)
	s.Session.Portal, s.Session.Auth = f, f
	return s, f
}
func writeQuery(id string) contracts.MailWriteQuery {
	q := contracts.MailWriteQuery{AccountRef: "sjtumail:account:synthetic-account-01", ResourceRef: "mail:folder:2", View: "mail_changed_v1", Limit: 1, MessageID: "7", ExpectedModSeq: "19"}
	switch id {
	case contracts.MailFlagsCapability:
		q.State = "read"
	case contracts.MailMoveCapability:
		q.ResourceRef = "mail:move:2:16"
	case contracts.MailDraftCreateCapability:
		q.ResourceRef, q.MessageID, q.ExpectedModSeq, q.Subject, q.Body = "mail:folder:6", "", "", "新合成草稿", "新正文\n"
	case contracts.MailDraftUpdateCapability:
		q.ResourceRef, q.Subject, q.Body = "mail:folder:6", "新合成草稿", "新正文\n"
	}
	return q
}
func TestControlledMailboxChangesUseSingleConditionalWrite(t *testing.T) {
	// The disabled draft-update adapter remains covered without granting it
	// an execution or application-discovery path.
	for _, id := range append(contracts.MailWriteIDs(), contracts.MailDraftUpdateCapability) {
		t.Run(id, func(t *testing.T) {
			s, f := writeService(t)
			if id == contracts.MailDraftUpdateCapability {
				f.folder, f.flags = "6", "d"
			}
			q := writeQuery(id)
			result, e := s.Mutate(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, id, q)
			if e != nil || f.writes != 1 || result.Status != "verified" || result.ModSeq != "20" {
				t.Fatal(result, e, f.writes)
			}
			if !contracts.ValidMailWriteResult(id, q, result) {
				t.Fatal("Engine result check failed")
			}
			raw, _ := json.Marshal(result)
			if strings.Contains(string(raw), "正文") || strings.Contains(string(raw), "草稿") {
				t.Fatal("private draft content leaked")
			}
		})
	}
}
func TestMailboxWritePreflightRejectsBeforeMutation(t *testing.T) {
	for _, kind := range []string{"version", "folder", "shared", "scheduled", "recipient", "attachment"} {
		t.Run(kind, func(t *testing.T) {
			s, f := writeService(t)
			id := contracts.MailFlagsCapability
			q := writeQuery(id)
			switch kind {
			case "version":
				q.ExpectedModSeq = "18"
			case "folder":
				f.folder = "16"
			case "shared":
				f.shared = true
			default:
				id = contracts.MailDraftUpdateCapability
				q = writeQuery(id)
				f.folder, f.flags = "6", "d"
				f.scheduled = kind == "scheduled"
				f.recipient = kind == "recipient"
				f.attachment = kind == "attachment"
			}
			if _, e := s.Mutate(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, id, q); e == nil || f.writes != 0 {
				t.Fatal("unsafe mutation reached upstream", e, f.writes)
			}
		})
	}
	s, f := writeService(t)
	f.flags = ""
	q := writeQuery(contracts.MailFlagsCapability)
	r, e := s.Mutate(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, contracts.MailFlagsCapability, q)
	if e != nil || f.writes != 0 || r.Status != "unchanged" {
		t.Fatal(r, e, f.writes)
	}
}
func TestMailboxWriteFailureNeverRetriesOrEchoesSOAP(t *testing.T) {
	for _, kind := range []string{"conflict", "network", "postcheck"} {
		t.Run(kind, func(t *testing.T) {
			s, f := writeService(t)
			f.conflict, f.unknown, f.wrongPost = kind == "conflict", kind == "network", kind == "postcheck"
			q := writeQuery(contracts.MailFlagsCapability)
			_, e := s.Mutate(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, contracts.MailFlagsCapability, q)
			var ce *contracts.Error
			if !errors.As(e, &ce) || f.writes != 1 || strings.Contains(e.Error(), "DO_NOT_RETURN") {
				t.Fatal(e, f.writes)
			}
			want := "WRITE_OUTCOME_UNKNOWN"
			if kind == "conflict" {
				want = "CONFLICT"
			}
			if ce.Code != want {
				t.Fatal(ce.Code, want)
			}
		})
	}
}

func TestMailboxWriteFolderSelectorAndOwnershipFailClosed(t *testing.T) {
	for _, kind := range []string{"root instead of selected", "foreign parent", "nonmail view", "owner", "zid", "numeric remote id", "remote uuid", "shared parent"} {
		t.Run(kind, func(t *testing.T) {
			s, f := writeService(t)
			f.folderNode = func(id string, node map[string]any) {
				if kind == "shared parent" {
					if id == "1" {
						node["acl"] = map[string]any{"grant": []any{map[string]any{"gt": "all", "perm": "r"}}}
					}
					return
				}
				if id == "1" {
					return
				}
				switch kind {
				case "root instead of selected":
					node["id"] = "1"
				case "foreign parent":
					node["l"] = "synthetic:remote"
				case "nonmail view":
					node["view"] = "contact"
				case "owner":
					node["owner"] = "synthetic@example.invalid"
				case "zid":
					node["zid"] = "synthetic-owner"
				case "numeric remote id":
					node["rid"] = 2
				case "remote uuid":
					node["ruuid"] = "synthetic-remote"
				}
			}
			q := writeQuery(contracts.MailDraftCreateCapability)
			_, e := s.Mutate(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, contracts.MailDraftCreateCapability, q)
			if e == nil || f.writes != 0 {
				t.Fatal("unsafe folder reached SaveDraft", e, f.writes)
			}
		})
	}
}
