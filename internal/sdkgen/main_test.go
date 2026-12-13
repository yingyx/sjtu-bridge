package main

import (
	"github.com/yingyx/sjtu-bridge/contracts"
	"testing"
)

// Content grants, navigation and controlled writes have separate execution
// semantics. They must never acquire a typed, repeatable page method.
func TestReadBoundary(t *testing.T) {
	ops, err := reads()
	if err != nil {
		t.Fatal(err)
	}
	generated := map[string]bool{}
	for _, op := range ops {
		generated[op.id] = true
	}
	for _, id := range []string{contracts.CanvasFileContent, contracts.MailMoveCapability, "digital.pan.files.upload", "campus.maps.navigate"} {
		if generated[id] {
			t.Errorf("non-page binding %s", id)
		}
	}
	for _, id := range []string{contracts.AssignmentsCapability, contracts.TimetableCapability, "public.calendars.list"} {
		if !generated[id] {
			t.Errorf("missing query %s", id)
		}
	}
}

func TestRejectUnsupportedInput(t *testing.T) {
	for _, raw := range []string{
		`{"type":"object","properties":{},"additionalProperties":true}`,
		`{"type":"object","properties":{"x":{"type":"array","items":{"type":"object"}}},"additionalProperties":false}`,
		`{"type":"object","properties":{"field\ninjected":{"type":"string"}},"additionalProperties":false}`,
	} {
		if _, err := queryModel("Query", []byte(raw)); err == nil {
			t.Error("unsafe or unsupported schema admitted")
		}
	}
}
