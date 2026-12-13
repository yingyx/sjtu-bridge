package contracts

import (
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

func TestActivityDetailProjectionMatchesOutputSchema(t *testing.T) {
	q := CampusQuery{AccountRef: "activity:user:7", ResourceRef: "activity:event:9", View: "activity_detail_v1", Limit: 1}
	method := 1
	yes := true
	row := CampusRecord{Ref: q.ResourceRef, ResourceRef: q.ResourceRef, Title: "合成活动", Sponsor: "合成主办", Location: "合成地点", Status: "published", ActivityTypeID: "2", ActivityTime: []string{"2030-01-01 10:00:00", "2030-01-01 11:00:00"}, ActivityDetail: &ActivityDetailRecord{Introduction: "介绍", Content: "正文", RegistrationTime: []string{"2029-12-31 10:00:00", "2030-01-01 09:00:00"}, RegistrationMethod: &method, Restrictions: []ActivityRestriction{{Kind: "college", Values: []string{"2"}}, {Kind: "education", Values: []string{"本科生"}}, {Kind: "grade", Values: []string{}, Unlimited: true}, {Kind: "gender", Values: []string{}, Unlimited: true}}, CancellationAllowed: &yes, CheckInRequired: &yes}}
	projected, err := ProjectActivityDetail(q, row)
	if err != nil {
		t.Fatal(err)
	}
	cap, ok := CampusCapability(ActivityDetailCapability, q.AccountRef, []string{q.ResourceRef}, q.View, q.Limit)
	if !ok {
		t.Fatal("scope rejected")
	}
	var schema jsonschema.Schema
	if err = json.Unmarshal(cap.OutputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(projected)
	var item map[string]any
	if err = json.Unmarshal(b, &item); err != nil {
		t.Fatal(err)
	}
	rules, _ := ActivityExpansionRules(ActivityDetailCapability)
	value := map[string]any{"schema_version": "1", "request_id": "synthetic", "data": map[string]any{"items": []any{item}}, "meta": map[string]any{"provider": "activity", "coverage": rules.Coverage, "fetched_at": "2030-01-01T00:00:00Z", "next_cursor": nil, "has_more": false}}
	if err = resolved.Validate(value); err != nil {
		t.Fatal("projected fields rejected by output schema", err)
	}
	item["sender"] = "PRIVATE"
	if err = resolved.Validate(value); err == nil {
		t.Fatal("unrelated private field accepted")
	}
}
