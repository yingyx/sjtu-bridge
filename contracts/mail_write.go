package contracts

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MailFlagsCapability       = "digital.mail.messages.flags"
	MailMoveCapability        = "digital.mail.messages.move"
	MailDraftCreateCapability = "digital.mail.drafts.create"
	MailDraftUpdateCapability = "digital.mail.drafts.update"
	MailDraftMaxBytes         = 32 << 10
)

var mailObjectID = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
var mailWriteAccount = regexp.MustCompile(`^sjtumail:account:[A-Za-z0-9-]{8,128}$`)

// MailWriteQuery has no recipients, sender, headers, MIME, attachments or raw
// SOAP fields. Capability ID selects the operation; data cannot select a verb.
type MailWriteQuery struct {
	AccountRef     string `json:"account_ref"`
	ResourceRef    string `json:"resource_ref"`
	View           string `json:"view"`
	Limit          int    `json:"limit"`
	MessageID      string `json:"message_id,omitempty"`
	ExpectedModSeq string `json:"expected_modseq,omitempty"`
	State          string `json:"state,omitempty"`
	Subject        string `json:"subject,omitempty"`
	Body           string `json:"body,omitempty"`
}
type MailWriteResult struct {
	Action    string `json:"action"`
	MessageID string `json:"message_id"`
	FolderID  string `json:"folder_id"`
	ModSeq    string `json:"modseq"`
	State     string `json:"state,omitempty"`
	Status    string `json:"status"`
}

// ValidMailWriteResult is the Engine-side fixed result check. A provider result
// cannot publish a different message, folder or flag state than its intent.
func ValidMailWriteResult(id string, q MailWriteQuery, r MailWriteResult) bool {
	if !q.Valid(id) || !mailObjectID.MatchString(r.MessageID) || !mailObjectID.MatchString(r.FolderID) || !mailObjectID.MatchString(r.ModSeq) {
		return false
	}
	wantFolder := strings.TrimPrefix(q.ResourceRef, "mail:folder:")
	wantAction := ""
	switch id {
	case MailFlagsCapability:
		wantAction = "flags"
	case MailMoveCapability:
		wantAction = "move"
		_, wantFolder, _ = MailMoveFolders(q.ResourceRef)
	case MailDraftCreateCapability:
		wantAction = "draft_create"
	case MailDraftUpdateCapability:
		wantAction = "draft_update"
	}
	if r.Action != wantAction || r.FolderID != wantFolder || r.State != q.State || (q.MessageID != "" && r.MessageID != q.MessageID) {
		return false
	}
	if r.Status == "unchanged" {
		return id == MailFlagsCapability && r.ModSeq == q.ExpectedModSeq
	}
	if r.Status != "verified" {
		return false
	}
	if q.ExpectedModSeq != "" {
		old, _ := strconv.ParseUint(q.ExpectedModSeq, 10, 64)
		current, _ := strconv.ParseUint(r.ModSeq, 10, 64)
		if current <= old {
			return false
		}
	}
	return true
}

func MailWriteIDs() []string {
	return []string{MailFlagsCapability, MailMoveCapability, MailDraftCreateCapability}
}
func IsMailWrite(id string) bool {
	// Updating overwrites an existing draft. Its strict protocol contract is
	// retained for review, but it is deliberately absent from executable IDs.
	if id == MailDraftUpdateCapability {
		return true
	}
	for _, candidate := range MailWriteIDs() {
		if id == candidate {
			return true
		}
	}
	return false
}
func MailWriteRules(id string) (CampusReadRules, bool) {
	if !IsMailWrite(id) {
		return CampusReadRules{}, false
	}
	return CampusReadRules{capability: id, View: "mail_changed_v1", MaxLimit: 1, MaxResources: 8}, true
}
func ValidMailWriteResource(id, ref string) bool {
	switch id {
	case MailFlagsCapability:
		parts := strings.Split(ref, ":")
		return len(parts) == 3 && parts[0] == "mail" && parts[1] == "folder" && mailObjectID.MatchString(parts[2]) && parts[2] != "1"
	case MailMoveCapability:
		source, target, ok := MailMoveFolders(ref)
		return ok && source != target && source != "1" && source != "6" && MailMoveDestination(target)
	case MailDraftCreateCapability, MailDraftUpdateCapability:
		return ref == "mail:folder:6"
	}
	return false
}
func MailMoveFolders(ref string) (string, string, bool) {
	parts := strings.Split(ref, ":")
	if len(parts) != 4 || parts[0] != "mail" || parts[1] != "move" || !mailObjectID.MatchString(parts[2]) || !mailObjectID.MatchString(parts[3]) {
		return "", "", false
	}
	return parts[2], parts[3], true
}

// Trash/junk have retention/training effects; sent/drafts have special message
// semantics. The first bounded move view admits inbox and user mail folders.
func MailMoveDestination(id string) bool {
	if !mailObjectID.MatchString(id) {
		return false
	}
	if id == "2" {
		return true
	}
	if len(id) > 2 {
		return true
	}
	return len(id) == 2 && id >= "16"
}
func (q MailWriteQuery) Scope(id string) ReadScope {
	return ReadScope{Capability: id, AccountRef: q.AccountRef, ResourceRef: q.ResourceRef, View: q.View, Limit: q.Limit}
}
func (q MailWriteQuery) Valid(id string) bool {
	if !IsMailWrite(id) || !mailWriteAccount.MatchString(q.AccountRef) || q.View != "mail_changed_v1" || q.Limit != 1 || !ValidMailWriteResource(id, q.ResourceRef) {
		return false
	}
	if id == MailDraftCreateCapability {
		if q.MessageID != "" || q.ExpectedModSeq != "" || q.State != "" {
			return false
		}
	} else if !mailObjectID.MatchString(q.MessageID) || !mailObjectID.MatchString(q.ExpectedModSeq) {
		return false
	}
	if id == MailFlagsCapability {
		return (q.State == "read" || q.State == "unread") && q.Subject == "" && q.Body == ""
	}
	if id == MailMoveCapability {
		return q.State == "" && q.Subject == "" && q.Body == ""
	}
	return q.State == "" && len(q.Subject) <= 2048 && utf8.ValidString(q.Subject) && !strings.ContainsAny(q.Subject, "\x00\r\n") && len(q.Body) <= MailDraftMaxBytes && utf8.ValidString(q.Body) && !strings.ContainsRune(q.Body, 0) && (strings.TrimSpace(q.Subject) != "" || strings.TrimSpace(q.Body) != "")
}
func MailWriteInputSchema(id string) json.RawMessage {
	if !IsMailWrite(id) {
		return nil
	}
	str := func(n int) map[string]any { return map[string]any{"type": "string", "minLength": 1, "maxLength": n} }
	props := map[string]any{"account_ref": str(146), "resource_ref": str(128), "view": map[string]any{"type": "string", "enum": []string{"mail_changed_v1"}}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 1}}
	required := []string{"account_ref", "resource_ref", "view", "limit"}
	if id != MailDraftCreateCapability {
		for _, field := range []string{"message_id", "expected_modseq"} {
			props[field] = map[string]any{"type": "string", "pattern": mailObjectID.String()}
			required = append(required, field)
		}
	}
	if id == MailFlagsCapability {
		props["state"] = map[string]any{"type": "string", "enum": []string{"read", "unread"}}
		required = append(required, "state")
	}
	if id == MailDraftCreateCapability || id == MailDraftUpdateCapability {
		props["subject"] = map[string]any{"type": "string", "maxLength": 2048}
		props["body"] = map[string]any{"type": "string", "maxLength": MailDraftMaxBytes}
		required = append(required, "subject", "body")
	}
	raw, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": required})
	return raw
}
func MailWriteOutputSchema() json.RawMessage {
	props := map[string]any{}
	for _, field := range []string{"action", "message_id", "folder_id", "modseq", "state", "status"} {
		props[field] = map[string]any{"type": "string"}
	}
	raw, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": []string{"action", "message_id", "folder_id", "modseq", "status"}})
	return raw
}
func MailWriteMetadata() []Capability {
	defs := []struct{ id, title, description string }{{MailFlagsCapability, "修改本人邮件已读状态", "仅修改精确获准本人文件夹内一封邮件的read/unread状态，要求源modseq匹配；不改其他标志或批量操作。"}, {MailMoveCapability, "移动本人邮件", "仅在同一授权中绑定的源/目的私有文件夹之间移动一封邮件，要求源modseq匹配；目标仅收件箱或自建邮件文件夹，不进垃圾/废件/草稿/已发送。"}, {MailDraftCreateCapability, "新建本人纯文本草稿", "仅在本人系统草稿箱新建一封无收件人、无附件、无定时发送的纯文本草稿；不发送邮件，不自动重试。"}, {MailDraftUpdateCapability, "更新本人纯文本草稿", "只替换本人系统草稿箱内一封无收件人、无附件、无定时发送的纯文本草稿，要求原modseq严格匹配；不发送，不修改他人或委托邮箱。"}}
	out := []Capability{}
	for _, d := range defs {
		c := Capability{ID: d.id, ContractVersion: "1", Title: d.title, Category: "digital", CategoryLabel: "账号、网络与数字工具", TaskGroup: "communication", TaskGroupLabel: "沟通与协作", Service: "交大邮箱", Provider: "sjtumail", Aliases: []string{d.title}, Keywords: []string{"邮箱", "Zimbra", "草稿"}, Description: d.description, Operation: Write, DataClass: PersonalData, Effects: []Effect{NoEffect}, Reversibility: Reversible, ExecutionRule: GrantExecution, Delivery: QueryDelivery, Credentials: []string{"JAAuthCookie"}}
		if d.id == MailDraftUpdateCapability {
			c.Effects = []Effect{DestructiveEffect}
			c.Reversibility = UnknownReversibility
			c.ExecutionRule = DisabledExecution
			c.Description += " 原内容恢复机制尚未核验，覆盖属于破坏性变更；当前不开放授权或执行。"
		}
		out = append(out, c)
	}
	return out
}
