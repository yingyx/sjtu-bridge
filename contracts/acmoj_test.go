package contracts

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAcmojContractsAreExplicitAndScopesAreRequirements(t *testing.T) {
	seen := map[string]bool{}
	metadata := AcmojMetadata()
	for i, id := range AcmojIDs() {
		if seen[id] {
			t.Fatal("duplicate ID")
		}
		seen[id] = true
		r, ok := AcmojRules(id)
		if !ok || r.View == "" || r.Coverage == "" || metadata[i].Provider != "acmoj" || len(AcmojScopes(id)) == 0 || AcmojScopes(id)[0] != "user:profile" {
			t.Fatal("incomplete reviewed contract")
		}
		if _, e := json.Marshal(AcmojRecordSchema(id)); e != nil {
			t.Fatal(e)
		}
	}
	q := CampusQuery{AccountRef: "acmoj:user:sample.user", ResourceRef: "acmoj:courses:catalog", View: "acmoj_courses_v1", Limit: 10, Semester: "1", Category: "2", Query: "programming"}
	if !AcmojQueryValid(AcmojCoursesCapability, q) {
		t.Fatal("valid courses query rejected")
	}
	q.ItemID = "7"
	if AcmojQueryValid(AcmojCoursesCapability, q) {
		t.Fatal("unrelated filter accepted")
	}
	q.ItemID = ""
	q.Semester = "1&x=2"
	if AcmojQueryValid(AcmojCoursesCapability, q) {
		t.Fatal("injected term accepted")
	}
	for _, resource := range []string{"acmoj:problem:0", "acmoj:problem:../7", "acmoj:problem:07", "acmoj:submission:7", "https://acm.sjtu.edu.cn/OnlineJudge/problem/7"} {
		if ValidAcmojResource(AcmojProblemCapability, resource) {
			t.Fatal("invalid exact resource accepted")
		}
	}
}
func TestAcmojProjectionIsViewSpecificBoundedAndDetached(t *testing.T) {
	r := &AcmojRecord{Kind: "submission", ProblemRef: "acmoj:problem:1000", Language: "cpp", Status: "accepted", CreatedAt: "2026-01-01T00:00:00Z", Code: "private-source", Attachments: []AcmojAttachment{{Name: "private.txt", SizeBytes: 7}}}
	p, e := ProjectAcmoj(AcmojSubmissionCapability, r)
	if e != nil || p.Code != "" || len(p.Attachments) != 0 {
		t.Fatal("cross-view fields escaped", e)
	}
	p.Status = "wrong_answer"
	if r.Status != "accepted" {
		t.Fatal("projection shares provider pointer")
	}
	r.Kind = "course"
	if _, e = ProjectAcmoj(AcmojSubmissionCapability, r); e == nil {
		t.Fatal("wrong kind accepted")
	}
	r.Kind = "submission"
	r.Message = strings.Repeat("x", 32769)
	if _, e = ProjectAcmoj(AcmojSubmissionCapability, r); e == nil {
		t.Fatal("oversized message accepted")
	}
}
