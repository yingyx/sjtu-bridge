package client_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
)

func TestPrepareReadsRequiresExplicitScopeChoice(t *testing.T) {
	cap := contracts.AssignmentCapability("canvas:user:7", []string{"canvas:course:1", "canvas:course:2"}, "deadlines_v1", 9)
	cap.Authorized = true
	for _, tc := range []struct{ input, code string }{
		{`{}`, "SELECTION_REQUIRED"},
		{`{"course_ref":"canvas:course:3"}`, "INVALID_ARGUMENT"},
		{`{"course_ref":"canvas:course:1","view":"summary_v1"}`, "INVALID_ARGUMENT"},
		{`{"course_ref":"canvas:course:2"}`, ""},
	} {
		q := contracts.Invocation{Capability: cap.ID, Input: json.RawMessage(tc.input)}
		out, err := client.BindReads([]contracts.Capability{cap}, []contracts.Invocation{q})
		if tc.code != "" {
			var e *contracts.Error
			if out != nil || !errors.As(err, &e) || e.Code != tc.code {
				t.Fatal("unsafe preparation", err)
			}
			continue
		}
		var selected contracts.AssignmentQuery
		if err != nil || len(out) != 1 || json.Unmarshal(out[0].Input, &selected) != nil || selected.AccountRef != "canvas:user:7" || selected.CourseRef != "canvas:course:2" || selected.Limit != 9 || selected.View != "deadlines_v1" {
			t.Fatal("failed to bind fixed fields", err)
		}
	}
}
