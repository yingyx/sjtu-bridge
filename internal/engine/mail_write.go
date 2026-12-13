package engine

import (
	"context"
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/policy"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
)

type mailWriter interface {
	Mutate(context.Context, []byte, string, string, contracts.MailWriteQuery) (contracts.MailWriteResult, error)
}

func (p *Personal) invokeMailWrite(ctx context.Context, token string, inv contracts.Invocation, send func([]byte) error) (err error) {
	ctx, request := p.startRequest(ctx, inv.Capability)
	defer request.finish(&err)
	m, ok := contracts.PersonalMetadata(inv.Capability)
	if !ok || !policy.ExecutableWrite(m) || !contracts.IsMailWrite(inv.Capability) || inv.AccountRef != "" {
		return contracts.Fail("PERMISSION_DENIED", "Mailbox write capability is unavailable")
	}
	var q contracts.MailWriteQuery
	if len(inv.Input) > contracts.MaxJSONBytes || strictjson.Decode(inv.Input, &q) != nil || !q.Valid(inv.Capability) {
		return contracts.Fail("INVALID_ARGUMENT", "Expected a single bounded mailbox change")
	}
	var schema jsonschema.Schema
	var value any
	if json.Unmarshal(contracts.MailWriteInputSchema(inv.Capability), &schema) != nil || json.Unmarshal(inv.Input, &value) != nil {
		return contracts.Fail("INVALID_ARGUMENT", "Invalid mailbox change")
	}
	resolved, e := schema.Resolve(nil)
	if e != nil || resolved.Validate(value) != nil {
		return contracts.Fail("INVALID_ARGUMENT", "Mailbox parameters do not match the fixed schema")
	}
	source, ok := p.CampusProviders[m.Provider].(mailWriter)
	if !ok {
		return contracts.Fail("PERMISSION_DENIED", "Mailbox write provider unavailable")
	}
	scope := q.Scope(inv.Capability)
	lease, e := p.Store.ResolveRead(token, scope)
	if e != nil {
		return e
	}
	request.bind(lease, scope, "")
	canonical, _ := json.Marshal(q)
	defer clear(canonical)
	var result contracts.MailWriteResult
	e = request.fetchWrite(ctx, token, canonical, func(ctx context.Context, secret []byte) error {
		var e error
		result, e = source.Mutate(ctx, secret, lease.Grant.AccountRef, inv.Capability, q)
		return e
	})
	if e != nil {
		return e
	}
	if !contracts.ValidMailWriteResult(inv.Capability, q, result) {
		return contracts.Fail("WRITE_OUTCOME_UNKNOWN", "Mailbox result could not be verified; inspect the exact message before another change")
	}
	// Rebuild the public result explicitly so future provider fields cannot
	// silently enlarge the fixed mailbox write projection.
	projected := contracts.MailWriteResult{Action: result.Action, MessageID: result.MessageID, FolderID: result.FolderID, ModSeq: result.ModSeq, State: result.State, Status: result.Status}
	raw, e := json.Marshal(projected)
	if e != nil {
		return contracts.Fail("WRITE_OUTCOME_UNKNOWN", "Mailbox result unavailable")
	}
	if e = request.publish(ctx, token, raw, send); e != nil {
		return contracts.Fail("WRITE_OUTCOME_UNKNOWN", "Mailbox change may have completed but its result was withheld; inspect the official website before another change")
	}
	return nil
}
