package broker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

type mailMutationFake struct {
	campusFake
	writes int
	result func(contracts.MailWriteResult) contracts.MailWriteResult
}

func (f *mailMutationFake) Mutate(_ context.Context, _ []byte, account, id string, q contracts.MailWriteQuery) (contracts.MailWriteResult, error) {
	f.writes++
	if account != f.account || q.AccountRef != account {
		return contracts.MailWriteResult{}, contracts.Fail("PERMISSION_DENIED", "Synthetic account mismatch")
	}
	folder := strings.TrimPrefix(q.ResourceRef, "mail:folder:")
	if id == contracts.MailMoveCapability {
		_, folder, _ = contracts.MailMoveFolders(q.ResourceRef)
	}
	message := q.MessageID
	if message == "" {
		message = "8"
	}
	action := map[string]string{contracts.MailFlagsCapability: "flags", contracts.MailMoveCapability: "move", contracts.MailDraftCreateCapability: "draft_create", contracts.MailDraftUpdateCapability: "draft_update"}[id]
	r := contracts.MailWriteResult{Action: action, MessageID: message, FolderID: folder, ModSeq: "20", State: q.State, Status: "verified"}
	if f.result != nil {
		r = f.result(r)
	}
	return r, nil
}
func invokeMailWriteTest(h *harness, id string, q contracts.MailWriteQuery) ([]byte, error) {
	raw, _ := json.Marshal(q)
	var out []byte
	e := h.b.invoke(context.Background(), h.a, contracts.Invocation{Capability: id, Input: raw}, func(b []byte) error { out = append([]byte(nil), b...); return nil })
	return out, e
}

// This exercises the mailbox-specific atomic source/destination scope and
// intent/result contract. Shared revocation and app matrices live elsewhere.
func TestMailWriteRequiresIndependentAtomicMoveGrantAndIntentAudit(t *testing.T) {
	h := setup(t)
	f := &mailMutationFake{campusFake: campusFake{account: "sjtumail:account:synthetic-account-01"}}
	h.b.Engine.CampusProviders = map[string]domain.Campus{"sjtumail": f}
	v, e := h.b.Manage(context.Background(), AdminRequest{Action: "import", Provider: "sjtumail", Secret: []byte("SYNTHETIC_JA_COOKIE"), ExpectedAccount: f.account, Label: "test"})
	if e != nil {
		t.Fatal(e)
	}
	credential := v.(storage.Credential).ID
	_, e = h.b.Manage(context.Background(), AdminRequest{Action: "grant", ClientID: "a", CredentialID: credential, Capability: contracts.MailCapability, AccountRef: f.account, Resources: []string{"mail:folder:inbox"}, View: "headers_v1", Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	q := contracts.MailWriteQuery{AccountRef: f.account, ResourceRef: "mail:move:2:16", View: "mail_changed_v1", Limit: 1, MessageID: "7", ExpectedModSeq: "19"}
	if _, e = invokeMailWriteTest(h, contracts.MailMoveCapability, q); e == nil || f.writes != 0 {
		t.Fatal("read grant authorized mutation")
	}
	_, e = h.b.Manage(context.Background(), AdminRequest{Action: "grant", ClientID: "a", CredentialID: credential, Capability: contracts.MailMoveCapability, AccountRef: f.account, Resources: []string{q.ResourceRef}, View: q.View, Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	for _, ref := range []string{"mail:move:2:17", "mail:move:17:16"} {
		other := q
		other.ResourceRef = ref
		if _, e = invokeMailWriteTest(h, contracts.MailMoveCapability, other); e == nil || f.writes != 0 {
			t.Fatal("atomic move grant escaped source or destination")
		}
	}
	original := h.b.Engine.Audit
	h.b.Engine.Audit = denyWriteAudit{}
	if _, e = invokeMailWriteTest(h, contracts.MailMoveCapability, q); e == nil || f.writes != 0 {
		t.Fatal("mutation ran without durable intent audit")
	}
	h.b.Engine.Audit = original
	var found bool
	e = h.b.discover(h.a, func(caps []contracts.Capability) error {
		for _, c := range caps {
			if c.ID == contracts.MailMoveCapability {
				found = true
				var s struct {
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
				}
				if !c.Authorized || json.Unmarshal(c.InputSchema, &s) != nil || len(s.Properties["resource_ref"].Enum) != 1 || s.Properties["resource_ref"].Enum[0] != q.ResourceRef {
					t.Fatal("mail discovery did not preserve exact move scope")
				}
			}
		}
		return nil
	})
	if e != nil || !found {
		t.Fatal("granted mailbox mutation missing from discovery", e)
	}
	out, e := invokeMailWriteTest(h, contracts.MailMoveCapability, q)
	if e != nil || f.writes != 1 {
		t.Fatal("authorized move failed", e)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(out, &fields) != nil || len(fields) != 5 || string(fields["folder_id"]) != `"16"` || string(fields["status"]) != `"verified"` {
		t.Fatal("mail result is not fixed projected metadata")
	}
	f.result = func(r contracts.MailWriteResult) contracts.MailWriteResult { r.ModSeq = q.ExpectedModSeq; return r }
	out, e = invokeMailWriteTest(h, contracts.MailMoveCapability, q)
	mustCode(t, e, "WRITE_OUTCOME_UNKNOWN")
	if len(out) != 0 || f.writes != 2 {
		t.Fatal("unverified nonadvancing modseq published or retried")
	}
}

func TestMailWriteDraftOutputWithholdsContent(t *testing.T) {
	h := setup(t)
	f := &mailMutationFake{campusFake: campusFake{account: "sjtumail:account:synthetic-account-01"}}
	h.b.Engine.CampusProviders = map[string]domain.Campus{"sjtumail": f}
	v, e := h.b.Manage(context.Background(), AdminRequest{Action: "import", Provider: "sjtumail", Secret: []byte("SYNTHETIC_JA_COOKIE"), ExpectedAccount: f.account, Label: "test"})
	if e != nil {
		t.Fatal(e)
	}
	q := contracts.MailWriteQuery{AccountRef: f.account, ResourceRef: "mail:folder:6", View: "mail_changed_v1", Limit: 1, Subject: "SYNTHETIC_PRIVATE_SUBJECT", Body: "SYNTHETIC_PRIVATE_BODY"}
	_, e = h.b.Manage(context.Background(), AdminRequest{Action: "grant", ClientID: "a", CredentialID: v.(storage.Credential).ID, Capability: contracts.MailDraftCreateCapability, AccountRef: f.account, Resources: []string{q.ResourceRef}, View: q.View, Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	out, e := invokeMailWriteTest(h, contracts.MailDraftCreateCapability, q)
	if e != nil || f.writes != 1 || strings.Contains(string(out), "SYNTHETIC_PRIVATE") {
		t.Fatal("draft result leaked content or failed", e)
	}
}

func TestMailWriteDraftReplacementCannotBeGrantedOrInvoked(t *testing.T) {
	h := setup(t)
	f := &mailMutationFake{campusFake: campusFake{account: "sjtumail:account:synthetic-account-01"}}
	h.b.Engine.CampusProviders = map[string]domain.Campus{"sjtumail": f}
	v, e := h.b.Manage(context.Background(), AdminRequest{Action: "import", Provider: "sjtumail", Secret: []byte("SYNTHETIC_JA_COOKIE"), ExpectedAccount: f.account, Label: "test"})
	if e != nil {
		t.Fatal(e)
	}
	q := contracts.MailWriteQuery{AccountRef: f.account, ResourceRef: "mail:folder:6", View: "mail_changed_v1", Limit: 1, MessageID: "7", ExpectedModSeq: "19", Subject: "Synthetic", Body: "Replacement"}
	_, e = h.b.Manage(context.Background(), AdminRequest{Action: "grant", ClientID: "a", CredentialID: v.(storage.Credential).ID, Capability: contracts.MailDraftUpdateCapability, AccountRef: f.account, Resources: []string{q.ResourceRef}, View: q.View, Limit: 1})
	mustCode(t, e, "PERMISSION_DENIED")
	out, e := invokeMailWriteTest(h, contracts.MailDraftUpdateCapability, q)
	mustCode(t, e, "PERMISSION_DENIED")
	if len(out) != 0 || f.writes != 0 {
		t.Fatal("disabled replacement reached the provider or published output")
	}
}
