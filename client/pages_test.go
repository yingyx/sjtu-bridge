package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
)

type pageAPI func(contracts.Invocation) (json.RawMessage, error)

func (f pageAPI) Invoke(_ context.Context, q contracts.Invocation) (json.RawMessage, error) {
	return f(q)
}

func TestAgendaRequiresFreshPublicSources(t *testing.T) {
	q, err := client.Query("public.calendars.list", map[string]int{"limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	const whole = `{"schema_version":"1","request_id":"test","data":{"items":[]},"meta":{"has_more":false,"next_cursor":null,"fetched_at":"2026-12-13T00:00:00Z","completeness":"complete","stale":false,"sources":[{"provider":"publicinfo","status":"ok","coverage":"complete"}]}}`
	for _, raw := range []string{whole, strings.Replace(whole, `"ok"`, `"failed"`, 1), strings.Replace(whole, `"complete"`, `"partial"`, 1), strings.Replace(whole, `"stale":false,`, "", 1)} {
		v, err := client.CollectAgenda(context.Background(), pageAPI(func(contracts.Invocation) (json.RawMessage, error) { return json.RawMessage(raw), nil }), []contracts.Invocation{q}, 1)
		if raw == whole && (err != nil || len(v) != 1) {
			t.Fatal("complete public calendar page refused", err)
		}
		if raw != whole && (err == nil || v != nil) {
			t.Fatal("incomplete public schedule treated as empty")
		}
	}
}

func TestAgendaRequiresCompleteSources(t *testing.T) {
	inv, err := client.Query(contracts.AssignmentsCapability, contracts.AssignmentQuery{AccountRef: "canvas:user:7", CourseRef: "canvas:course:1", View: "deadlines_v1", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	const envelope = `{"schema_version":"1","request_id":"example","meta":{"provider":"canvas","fetched_at":"2026-12-13T00:00:00Z",`
	const first = envelope + `"coverage":"page","has_more":true,"next_cursor":"more"},"data":{"items":[]}}`
	const last = envelope + `"coverage":"complete","has_more":false,"next_cursor":null},"data":{"items":[{"due_at":null}]}}`
	for _, tc := range []struct {
		name, tail, code string
		budget, calls    int
	}{
		{"empty first page", last, "", 2, 2}, {"budget", last, "PAGE_LIMIT", 1, 1},
		{"repeated", first, "RESPONSE_INCOMPLETE", 3, 2}, {"malformed", strings.Replace(first, `"more"`, `null`, 1), "RESPONSE_INCOMPLETE", 3, 2},
		{"stale", strings.Replace(last, `"has_more"`, `"stale":true,"has_more"`, 1), "RESPONSE_INCOMPLETE", 2, 2},
		{"missing modules", strings.Replace(last, `"has_more"`, `"unavailable_modules":["schedule"],"has_more"`, 1), "RESPONSE_INCOMPLETE", 2, 2},
		{"missing coverage", strings.Replace(last, `"coverage":"complete",`, "", 1), "RESPONSE_INCOMPLETE", 2, 2},
		{"revoked", "", "PERMISSION_DENIED", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			api := pageAPI(func(q contracts.Invocation) (json.RawMessage, error) {
				calls++
				var args contracts.AssignmentQuery
				if json.Unmarshal(q.Input, &args) != nil || args.CourseRef != "canvas:course:1" || args.Limit != 1 || args.View != "deadlines_v1" {
					t.Fatal("query scope changed")
				}
				if calls == 1 {
					return json.RawMessage(first), nil
				}
				if args.Cursor != "more" {
					t.Fatal("cursor missing")
				}
				if tc.tail == "" {
					return nil, contracts.Fail("PERMISSION_DENIED", "revoked")
				}
				return json.RawMessage(tc.tail), nil
			})
			v, err := client.CollectAgenda(context.Background(), api, []contracts.Invocation{inv}, tc.budget)
			if calls != tc.calls {
				t.Fatalf("calls=%d", calls)
			}
			if tc.code == "" {
				if err != nil || len(v) != 1 || len(v[0].Pages) != 2 || string(v[0].Pages[1]) != last {
					t.Fatal("complete agenda lost", err)
				}
			} else {
				var e *contracts.Error
				if v != nil || !errors.As(err, &e) || e.Code != tc.code {
					t.Fatalf("partial publication or wrong error %v", err)
				}
			}
		})
	}
	never := pageAPI(func(contracts.Invocation) (json.RawMessage, error) { return nil, fmt.Errorf("unexpected dispatch") })
	for _, id := range []string{contracts.MailMoveCapability, contracts.CanvasFileContent, "missing"} {
		unsafe := contracts.Invocation{Capability: id, Input: json.RawMessage(`{}`)}
		if _, _, e := client.ReadPage(context.Background(), never, unsafe); e == nil || !strings.Contains(e.Error(), "INVALID_ARGUMENT") {
			t.Fatal("non-read allowed", id, e)
		}
		if _, e := client.CollectAgenda(context.Background(), never, []contracts.Invocation{inv, unsafe}, 3); e == nil || !strings.Contains(e.Error(), "INVALID_ARGUMENT") {
			t.Fatal("partial dispatch", e)
		}
	}
}
