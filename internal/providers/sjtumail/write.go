package sjtumail

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
)

func unknownMailWrite() error {
	return contracts.Fail("WRITE_OUTCOME_UNKNOWN", "Mailbox change could not be verified; inspect the exact message on the official website before requesting another change")
}

// Mutate is called by the Engine's controlled write executor. It never sends,
// delegates or batches mail, and never retries a write or a failed verification.
func (s *Service) Mutate(ctx context.Context, secret []byte, account, id string, q contracts.MailWriteQuery) (contracts.MailWriteResult, error) {
	if account != q.AccountRef || !q.Valid(id) {
		return contracts.MailWriteResult{}, contracts.Fail("INVALID_ARGUMENT", "Invalid bounded mailbox change")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	x, actual, e := s.open(ctx, secret)
	if e != nil {
		return contracts.MailWriteResult{}, e
	}
	if actual != account {
		return contracts.MailWriteResult{}, contracts.Fail("PERMISSION_DENIED", "Mailbox account changed")
	}
	source := strings.TrimPrefix(q.ResourceRef, "mail:folder:")
	target := source
	if id == contracts.MailMoveCapability {
		source, target, _ = contracts.MailMoveFolders(q.ResourceRef)
	}
	folders := map[string]privateFolder{}
	if e = privateFolderChain(ctx, x, source, folders, false); e != nil {
		return contracts.MailWriteResult{}, e
	}
	if id == contracts.MailMoveCapability {
		if e = privateFolderChain(ctx, x, target, folders, true); e != nil {
			return contracts.MailWriteResult{}, e
		}
	}
	if id != contracts.MailDraftCreateCapability {
		m, e := writeMessage(ctx, x, q.MessageID, id == contracts.MailDraftUpdateCapability)
		if e != nil {
			return contracts.MailWriteResult{}, e
		}
		if m.Folder != source {
			return contracts.MailWriteResult{}, contracts.Fail("PERMISSION_DENIED", "Message is outside the granted source folder")
		}
		if m.Mod.String() != q.ExpectedModSeq {
			return contracts.MailWriteResult{}, contracts.Fail("CONFLICT", "Mailbox message version changed")
		}
		if id == contracts.MailFlagsCapability && strings.Contains(m.Flags, "u") == (q.State == "unread") {
			return contracts.MailWriteResult{Action: "flags", MessageID: m.ID, FolderID: m.Folder, ModSeq: m.Mod.String(), State: q.State, Status: "unchanged"}, nil
		}
		if id == contracts.MailDraftUpdateCapability {
			if _, e = plainDraft(m); e != nil {
				return contracts.MailWriteResult{}, e
			}
		}
	}
	operation := "MsgActionRequest"
	params := map[string]any{}
	verb := ""
	change := q.ExpectedModSeq
	switch id {
	case contracts.MailFlagsCapability:
		verb = "read"
		if q.State == "unread" {
			verb = "!read"
		}
		params["action"] = map[string]any{"id": q.MessageID, "op": verb}
	case contracts.MailMoveCapability:
		verb = "move"
		params["action"] = map[string]any{"id": q.MessageID, "op": verb, "l": target}
	case contracts.MailDraftCreateCapability, contracts.MailDraftUpdateCapability:
		operation = "SaveDraftRequest"
		m := map[string]any{"l": "6", "su": map[string]string{"_content": q.Subject}, "mp": []any{map[string]any{"ct": "text/plain", "content": map[string]string{"_content": q.Body}}}}
		if id == contracts.MailDraftUpdateCapability {
			m["id"] = q.MessageID
		}
		params["m"], params["wantModSeq"] = m, 1
	}
	raw, e := exchangeSOAP(ctx, x, operation, "urn:zimbraMail", params, change)
	if e != nil {
		var ce *contracts.Error
		if errors.As(e, &ce) && ce.Code == "CONFLICT" {
			return contracts.MailWriteResult{}, e
		}
		return contracts.MailWriteResult{}, unknownMailWrite()
	}
	message := q.MessageID
	if operation == "MsgActionRequest" {
		var response struct {
			Action struct {
				ID string `json:"id"`
				Op string `json:"op"`
			} `json:"action"`
		}
		if strictjson.Decode(raw, &response) != nil || response.Action.ID != message || response.Action.Op != verb {
			return contracts.MailWriteResult{}, unknownMailWrite()
		}
	} else {
		var response struct {
			Messages []messageWire `json:"m"`
		}
		if strictjson.Decode(raw, &response) != nil || len(response.Messages) != 1 || !messageID.MatchString(response.Messages[0].ID) || response.Messages[0].Folder != "6" || !strings.Contains(response.Messages[0].Flags, "d") || (q.MessageID != "" && response.Messages[0].ID != q.MessageID) {
			return contracts.MailWriteResult{}, unknownMailWrite()
		}
		message = response.Messages[0].ID
	}
	current, e := writeMessage(ctx, x, message, operation == "SaveDraftRequest")
	if e != nil || current.Folder != target || !messageID.MatchString(current.Mod.String()) {
		return contracts.MailWriteResult{}, unknownMailWrite()
	}
	if change != "" {
		old, _ := strconv.ParseUint(change, 10, 64)
		now, _ := strconv.ParseUint(current.Mod.String(), 10, 64)
		if now <= old {
			return contracts.MailWriteResult{}, unknownMailWrite()
		}
	}
	action := "move"
	switch id {
	case contracts.MailFlagsCapability:
		action = "flags"
		if (strings.Contains(current.Flags, "u")) != (q.State == "unread") {
			return contracts.MailWriteResult{}, unknownMailWrite()
		}
	case contracts.MailDraftCreateCapability:
		action = "draft_create"
	case contracts.MailDraftUpdateCapability:
		action = "draft_update"
	}
	if operation == "SaveDraftRequest" {
		text, e := plainDraft(current)
		if e != nil || current.Title != q.Subject || normalizeMailText(text) != normalizeMailText(q.Body) {
			return contracts.MailWriteResult{}, unknownMailWrite()
		}
	}
	return contracts.MailWriteResult{Action: action, MessageID: message, FolderID: target, ModSeq: current.Mod.String(), State: q.State, Status: "verified"}, nil
}

type privateFolder struct{ ID, Parent, View string }

func privateFolderNode(ctx context.Context, x *mailSession, id string) (map[string]json.RawMessage, error) {
	// Zimbra GetFolderSpec calls its base-folder ID selector "l". "id" is
	// not a selector and some servers ignore it, returning mailbox root instead.
	raw, e := soap(ctx, x, "GetFolderRequest", "urn:zimbraMail", map[string]any{"folder": map[string]any{"l": id}, "depth": 0, "tr": 0})
	if e != nil {
		return nil, e
	}
	var response struct {
		Folder json.RawMessage `json:"folder"`
	}
	if strictjson.Decode(raw, &response) != nil {
		return nil, mailChanged()
	}
	var nodes []map[string]json.RawMessage
	if strictjson.Decode(response.Folder, &nodes) != nil {
		var one map[string]json.RawMessage
		if strictjson.Decode(response.Folder, &one) != nil || one == nil {
			return nil, mailChanged()
		}
		nodes = []map[string]json.RawMessage{one}
	}
	if len(nodes) != 1 || nodes[0] == nil {
		return nil, mailChanged()
	}
	return nodes[0], nil
}

func privateFolderChain(ctx context.Context, x *mailSession, id string, known map[string]privateFolder, destination bool) error {
	seen := map[string]bool{}
	for depth := 0; depth < 12; depth++ {
		if !messageID.MatchString(id) || seen[id] {
			return mailChanged()
		}
		seen[id] = true
		if destination && id != "1" && !contracts.MailMoveDestination(id) {
			return contracts.Fail("PERMISSION_DENIED", "Move target ancestry includes a special system folder")
		}
		f, ok := known[id]
		if !ok {
			node, e := privateFolderNode(ctx, x, id)
			if e != nil {
				return e
			}
			field := func(key string) string { var value string; _ = json.Unmarshal(node[key], &value); return value }
			if field("id") != id || (id != "1" && field("view") != "message") {
				return contracts.Fail("PERMISSION_DENIED", "Expected an owned private mail folder")
			}
			for _, key := range []string{"owner", "zid", "rid", "ruuid", "oname"} {
				if raw := node[key]; len(raw) > 0 && string(raw) != "null" && string(raw) != `""` {
					return contracts.Fail("PERMISSION_DENIED", "Linked or delegated folders are outside this mailbox write view")
				}
			}
			if acl := node["acl"]; len(acl) > 0 && string(acl) != "null" {
				var a struct {
					Grant []json.RawMessage `json:"grant"`
				}
				if strictjson.Decode(acl, &a) != nil || len(a.Grant) > 0 {
					return contracts.Fail("PERMISSION_DENIED", "Shared folders are outside this mailbox write view")
				}
			}
			f = privateFolder{ID: id, Parent: field("l"), View: field("view")}
			known[id] = f
		}
		if id == "1" {
			return nil
		}
		id = f.Parent
	}
	return contracts.Fail("RESULT_LIMIT_EXCEEDED", "Mailbox folder ancestry exceeds bound")
}
func writeMessage(ctx context.Context, x *mailSession, id string, full bool) (messageWire, error) {
	maximum := 1
	if full {
		maximum = contracts.MailDraftMaxBytes + 1
	}
	raw, e := soap(ctx, x, "GetMsgRequest", "urn:zimbraMail", map[string]any{"m": map[string]any{"id": id, "read": 0, "html": 0, "max": maximum, "neuter": 1, "wantModSeq": 1, "wantContent": "full"}})
	if e != nil {
		return messageWire{}, e
	}
	var response struct {
		Messages []messageWire `json:"m"`
	}
	if strictjson.Decode(raw, &response) != nil || len(response.Messages) != 1 || response.Messages[0].ID != id || !messageID.MatchString(response.Messages[0].Folder) || !messageID.MatchString(response.Messages[0].Mod.String()) {
		return messageWire{}, mailChanged()
	}
	return response.Messages[0], nil
}
func plainDraft(m messageWire) (string, error) {
	deny := func() (string, error) {
		return "", contracts.Fail("UNSUPPORTED", "Only existing plain-text drafts without recipients, attachments, scheduling or reply/delegation metadata can be replaced")
	}
	if m.Folder != "6" || !strings.Contains(m.Flags, "d") || strings.Contains(m.Flags, "a") || m.AutoSend.String() != "" && m.AutoSend.String() != "0" || m.OriginalID != "" || m.ReplyType != "" || m.IdentityID != "" {
		return deny()
	}
	for _, person := range m.People {
		if person.Type != "f" && person.Type != "s" {
			return deny()
		}
	}
	if len(m.Parts) != 1 {
		return deny()
	}
	p := m.Parts[0]
	if p.Type != "text/plain" || p.Name != "" || len(p.Parts) > 0 || p.Size < 0 || p.Size > contracts.MailDraftMaxBytes || len(p.Content) > contracts.MailDraftMaxBytes || len(p.Truncated) > 0 && string(p.Truncated) != "false" && string(p.Truncated) != "0" {
		return deny()
	}
	return p.Content, nil
}
func normalizeMailText(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
