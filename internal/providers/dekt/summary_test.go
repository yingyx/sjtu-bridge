package dekt

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

func TestSummaryUsesOfficialCountersNotListLengthsOrPrintFlags(t *testing.T) {
	s, f, q := setup(t)
	q.ResourceRef, q.View, q.Limit = "dekt:summary:self", "secondclass_summary_v1", 50
	f.entities["/personalHonor/getHonor"] = `{"totalScholarshipNo":3,"totalKechuangAwardNo":0,"studentScholarshipVos":[],"totalPartyHonorNo":77,"isPrint":1,"name":"MUST_NOT_RETURN"}`
	f.entities["/voluntaryPracticeInfo/getInfo"] = `{"totalVoluntaryCount":"2","totalVoluntaryTime":"4.5小时","totalSocialPracticeCount":0,"totalSocialPracticeTime":"0小时"}`
	f.entities["/student/education/labor"] = `{"totalLaborEducationCount":1,"totalLaborEducationTime":"1.5学时"}`
	f.entities["/student/education/noLabor"] = `{"totalLectureCount":4,"totalNewLectureCount":2,"totalCulturalActivityCount":0}`
	p, err := s.Read(context.Background(), []byte("SYNTHETIC_ROOT"), q.AccountRef, q, "")
	if err != nil || len(p.Rows) != 8 || len(p.UnavailableModules) != 4 || p.Next != "" || f.identityCalls != 2 {
		t.Fatalf("summary: rows=%d unavailable=%v error=%v", len(p.Rows), p.UnavailableModules, err)
	}
	if p.Rows[0].Count == nil || *p.Rows[0].Count != 3 || p.Rows[1].Count == nil || *p.Rows[1].Count != 0 || p.Rows[2].Duration != "4.5" || p.Rows[2].DurationUnit != "小时" {
		t.Fatal("counter or duration changed", p.Rows)
	}
	for _, row := range p.Rows {
		if _, err := contracts.ProjectSecondClassSummary(q, row); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(p)
	for _, forbidden := range []string{"MUST_NOT_RETURN", "isPrint", "totalPartyHonorNo", "passed", "eligible"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("forbidden data returned", forbidden)
		}
	}
	// No attempt is made to infer a print qualification or perform an export.
	for _, path := range f.calls {
		if strings.Contains(path, "export") || strings.Contains(path, "print") {
			t.Fatal("unreviewed print request")
		}
	}
}

func TestSummaryMissingIsUnavailableAndMalformedOrPartialFails(t *testing.T) {
	for _, value := range []string{`-1`, `1.5`, `"01"`, `true`, `{}`} {
		s, f, q := setup(t)
		q.ResourceRef, q.View, q.Limit = "dekt:summary:self", "secondclass_summary_v1", 50
		for _, source := range summarySources {
			f.entities[source.path] = `{}`
		}
		f.entities["/personalHonor/getHonor"] = `{"totalScholarshipNo":` + value + `}`
		if _, err := s.Read(context.Background(), []byte("SYNTHETIC_ROOT"), q.AccountRef, q, ""); err == nil {
			t.Fatal("malformed counter accepted", value)
		}
	}
	s, f, q := setup(t)
	q.ResourceRef, q.View, q.Limit = "dekt:summary:self", "secondclass_summary_v1", 50
	for _, source := range summarySources {
		f.entities[source.path] = `{}`
	}
	p, err := s.Read(context.Background(), []byte("SYNTHETIC_ROOT"), q.AccountRef, q, "")
	if err != nil || len(p.Rows) != 0 || len(p.UnavailableModules) != 12 {
		t.Fatal("missing counters treated as zero", p, err)
	}
	f.alter = func(u *url.URL, r transport.Reply) transport.Reply {
		if u.Path == "/student/education/labor" {
			r.Status = 503
		}
		return r
	}
	if _, err := s.Read(context.Background(), []byte("SYNTHETIC_ROOT"), q.AccountRef, q, ""); err == nil {
		t.Fatal("partial upstream failure accepted")
	}
}

func TestSummaryProjectionSeparatesFieldsAndDetachesCount(t *testing.T) {
	count := 2
	q := contracts.CampusQuery{AccountRef: "dekt:user:SYNTHETIC_USER", ResourceRef: "dekt:summary:self", View: "secondclass_summary_v1", Limit: 50}
	row := contracts.CampusRecord{Ref: "dekt:summary:scholarship", ResourceRef: q.ResourceRef, Module: "scholarship", Title: "奖学金", Count: &count, Organization: "MUST_NOT_RETURN"}
	got, err := contracts.ProjectSecondClassSummary(q, row)
	if err != nil || got.Organization != "" || got.Count == row.Count {
		t.Fatal("unsafe projection", got, err)
	}
	row.Module = "political_affiliation"
	if _, err := contracts.ProjectSecondClassSummary(q, row); err == nil {
		t.Fatal("unreviewed module accepted")
	}
	q.Path = "other"
	if contracts.SecondClassSummaryQueryValid(contracts.SecondClassSummaryCapability, q) {
		t.Fatal("query selector accepted")
	}
}
