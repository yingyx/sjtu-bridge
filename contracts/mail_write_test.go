package contracts

import "testing"

func TestMailMutationShapeAndAtomicMoveScope(t *testing.T) {
	for _, ref := range []string{"mail:move:2:16", "mail:move:16:2"} {
		if !ValidMailWriteResource(MailMoveCapability, ref) {
			t.Fatal("bounded private move rejected")
		}
	}
	for _, ref := range []string{"mail:move:2:3", "mail:move:2:4", "mail:move:2:5", "mail:move:2:6", "mail:move:6:16", "mail:move:2:2", "mail:move:2:owner:16", "mail:move:2:016", "mail:folder:2"} {
		if ValidMailWriteResource(MailMoveCapability, ref) {
			t.Fatal("invalid move admitted", ref)
		}
	}
	q := MailWriteQuery{AccountRef: "sjtumail:account:synthetic-account-01", ResourceRef: "mail:folder:2", View: "mail_changed_v1", Limit: 1, MessageID: "7", ExpectedModSeq: "19", State: "unread"}
	if !q.Valid(MailFlagsCapability) {
		t.Fatal("single-message flag rejected")
	}
	r := MailWriteResult{Action: "flags", MessageID: "7", FolderID: "2", ModSeq: "20", State: "unread", Status: "verified"}
	if !ValidMailWriteResult(MailFlagsCapability, q, r) {
		t.Fatal("fixed result rejected")
	}
	r.FolderID = "16"
	if ValidMailWriteResult(MailFlagsCapability, q, r) {
		t.Fatal("cross-folder result admitted")
	}
	q.State = "delete"
	if q.Valid(MailFlagsCapability) {
		t.Fatal("arbitrary action admitted")
	}
	q = MailWriteQuery{AccountRef: "sjtumail:account:synthetic-account-01", ResourceRef: "mail:folder:6", View: "mail_changed_v1", Limit: 1, Subject: "合成", Body: "正文\n"}
	if !q.Valid(MailDraftCreateCapability) {
		t.Fatal("plain draft rejected")
	}
	q.Subject = "bad\r\nBcc: other@example.invalid"
	if q.Valid(MailDraftCreateCapability) {
		t.Fatal("header injection admitted")
	}
}
