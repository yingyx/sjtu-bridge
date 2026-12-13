package fitness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/providers/campussession"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

func reply(data string) transport.Reply {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"code":0,"data":` + data + `}`)}
}

const resultFixture = `[{"grade":"良好","level":"B","score":0,"createdAt":"2026-10-01","height":1.7,"weight":60,"name":"DO_NOT_RETURN","resulsportsDetail":[{"courseName":"合成项目","keyValue":"PushUp","result":0,"unit":"次","score":"0","rating":null,"createdAt":"2026-10-01","private":"DO_NOT_RETURN"}]}]`

func TestOfficialResultProjectionKeepsZeroAndOmitsHealth(t *testing.T) {
	rows, e := parseResults(reply(resultFixture), "fitness:term:TERM1", "合成学期")
	if e != nil || len(rows) != 2 || rows[0].Academic.Score != "0" || rows[1].Academic.Result != "0" {
		t.Fatal(rows, e)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "DO_NOT_RETURN") || strings.Contains(string(b), "height") || strings.Contains(string(b), "weight") {
		t.Fatal("unselected health or identity data escaped")
	}
	for _, input := range []string{`[]`, `[{"semesterName":"合成学期","result":0,"termTime":"2026-01-01"}]`, `[{"semesterName":"合成学期","result":"1","termTime":"2026-01-01"}]`} {
		if _, e := parseSwimming(reply(input)); e != nil {
			t.Fatal(e)
		}
	}
}
func TestFitnessShapeFailures(t *testing.T) {
	for _, input := range []string{`null`, `{}`, `[{"score":5}]`, `[{"score":5,"resulsportsDetail":null}]`, strings.Replace(resultFixture, `"score":0`, `"score":true`, 1), strings.Replace(resultFixture, `"courseName":"合成项目"`, `"courseName":""`, 1), strings.Replace(resultFixture, `"score":0`, `"score":0,"score":1`, 1)} {
		if _, e := parseResults(reply(input), "fitness:term:TERM1", "合成学期"); e == nil {
			t.Fatal("changed result accepted")
		}
	}
	for _, input := range []string{`null`, `[{"id":"../other","name":"合成学期"}]`, `[{"id":"TERM1","name":""}]`, `[{"id":"TERM1","name":"一"},{"id":"TERM1","name":"二"}]`} {
		if _, e := parseTerms(reply(input)); e == nil {
			t.Fatal("changed term accepted")
		}
	}
	if _, e := parseSwimming(reply(`[{"semesterName":"合成学期","result":"2"}]`)); e == nil {
		t.Fatal("unreviewed swimming status accepted")
	}
	for _, r := range []transport.Reply{{Status: 302}, reply(`null`), {Status: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte("login")}, {Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"code":401,"data":[]}`)}} {
		if _, e := decode(r); e == nil {
			t.Fatal("non-success accepted")
		}
	}
}

func TestUnreportedFitnessScoresStayAbsent(t *testing.T) {
	body := `[{"grade":"未公布","sex":"PRIVATE_SEX","resulsportsDetail":[{"courseName":"合成运动项目","keyValue":"PushUp","unit":"次"},{"courseName":"身高","keyValue":"Height","unit":"cm"},{"courseName":"体重","keyValue":"Weight","unit":"kg"},{"courseName":"BMI","keyValue":"BMI","unit":"kg/m2"},{"courseName":"体脂率","keyValue":"BodyFatRate","unit":"%"}]}]`
	rows, e := parseResults(reply(body), "fitness:term:TERM1", "合成学期")
	if e != nil || len(rows) != 2 || rows[0].Academic.Grade != "未公布" {
		t.Fatal(rows, e)
	}
	for _, row := range rows {
		if row.Academic.Score != "" || row.Academic.Result != "" || row.Academic.Rating != "" {
			t.Fatal("missing score was synthesized")
		}
	}
	b, _ := json.Marshal(rows)
	for _, forbidden := range []string{`"score"`, `"result"`, `"rating"`, "PRIVATE_SEX", "Height", "Weight", "BMI", "BodyFatRate"} {
		if strings.Contains(string(b), forbidden) {
			t.Fatal("unreported score or excluded health attribute escaped")
		}
	}
	for _, row := range rows {
		q := contracts.CampusQuery{AccountRef: "fitness:student:SYNTHETIC01", ResourceRef: "fitness:term:TERM1", View: "fitness_results_v1", Limit: 10}
		if _, e := contracts.ProjectAcademic(contracts.FitnessResultsCapability, q, row); e != nil {
			t.Fatal(e)
		}
	}
	if rows, e := parseResults(reply(`[{"resulsportsDetail":[]}]`), "fitness:term:TERM1", "合成学期"); e != nil || len(rows) != 0 {
		t.Fatal("unreported empty result should remain empty", e)
	}
}

type fake struct {
	t       *testing.T
	account string
	paths   []string
}

func (f *fake) Get(_ context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	f.paths = append(f.paths, u.Path)
	if !Allowed(u) || strings.Contains(h.Get("Cookie"), "JAAuthCookie") {
		f.t.Fatal("unreviewed request or root cookie")
	}
	switch u.Path {
	case "/login":
		return transport.Reply{Status: 302, Header: http.Header{"Location": {"/oauth2Login?code=synthetic&state=7"}}}, nil
	case "/oauth2Login":
		return transport.Reply{Status: 200, Header: http.Header{}}, nil
	case "/sports/my/user":
		return reply(`[{"studentNo":"` + f.account + `","studentFlag":"0","name":"DO_NOT_RETURN"}]`), nil
	case "/sports/physical/sports":
		return reply(`[{"id":"TERM1","name":"合成学期"}]`), nil
	case "/sports/physical/list":
		if u.Query().Get("id") != "TERM1" {
			f.t.Fatal("arbitrary term queried")
		}
		return reply(resultFixture), nil
	case "/sports/physical/swim":
		return reply(`[]`), nil
	}
	f.t.Fatal("unknown route")
	return transport.Reply{}, nil
}
func (f *fake) Post(context.Context, *url.URL, http.Header, []byte) (transport.Reply, error) {
	f.t.Fatal("PE read must not POST")
	return transport.Reply{}, nil
}
func TestFitnessSessionIdentityAndTermBinding(t *testing.T) {
	f := &fake{t: t, account: "SYNTHETIC01"}
	s := Service{Session: campussession.Service{Host: Host, Start: origin + "/login", Portal: f, Auth: f}}
	q := contracts.CampusQuery{AccountRef: "fitness:student:SYNTHETIC01", ResourceRef: "fitness:term:TERM1", View: "fitness_results_v1", Limit: 10}
	p, e := s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, "")
	if e != nil || len(p.Rows) != 2 {
		t.Fatal(p, e)
	}
	for _, row := range p.Rows {
		if _, e := contracts.ProjectAcademic(contracts.FitnessResultsCapability, q, row); e != nil {
			t.Fatal("Engine projection rejected provider record", e)
		}
	}
	bad := p.Rows[0]
	bad.Academic = &contracts.AcademicRecord{Kind: "summary", TermID: "OTHER", TermName: "合成学期", Score: "0"}
	if _, e := contracts.ProjectAcademic(contracts.FitnessResultsCapability, q, bad); e == nil {
		t.Fatal("wrong result term passed projection")
	}
	f.account = "OTHER_SYNTHETIC"
	if _, e = s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, ""); e == nil {
		t.Fatal("changed identity accepted")
	}
	f.account = "SYNTHETIC01"
	q.ResourceRef = "fitness:term:UNPUBLISHED"
	if _, e = s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, ""); e == nil {
		t.Fatal("unavailable term accepted")
	}
	for _, raw := range []string{results + "?id=TERM1&studentNo=OTHER", results + "?id=TERM1&id=TERM2", origin + "/api/running/result/upload", origin + "/sports/my/uid"} {
		u, _ := url.Parse(raw)
		if Allowed(u) {
			t.Fatal("unreviewed endpoint allowed")
		}
	}
}

func TestFitnessMeasurementsAreNotPublished(t *testing.T) {
	body := `[{"score":0,"resulsportsDetail":[{"courseName":"体脂率","keyValue":"BodyFatRate","result":20,"score":10},{"courseName":"未知新项目","keyValue":"NewMeasure","result":"DO_NOT_RETURN","unit":"PRIVATE_UNIT","score":0}]}]`
	rows, e := parseResults(reply(body), "fitness:term:TERM1", "合成学期")
	if e != nil || len(rows) != 2 || rows[1].Academic.Score != "0" || rows[1].Academic.Result != "" || rows[1].Academic.Unit != "" {
		t.Fatal(rows, e)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "DO_NOT_RETURN") || strings.Contains(string(b), "PRIVATE_UNIT") || strings.Contains(string(b), "BodyFatRate") {
		t.Fatal("raw measurements escaped")
	}
}

type profileShapeHTTP struct {
	*fake
	body string
}

func (f profileShapeHTTP) Get(ctx context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	if u.Path == "/sports/my/user" {
		return reply(f.body), nil
	}
	return f.fake.Get(ctx, u, h)
}
func TestFitnessIdentityAcceptsOnlyStudentStringOrIntegerFields(t *testing.T) {
	for _, tc := range []struct{ body, account string }{{`[{"studentNo":"SYNTHETIC01","studentFlag":"0"}]`, "fitness:student:SYNTHETIC01"}, {`[{"studentNo":"SYNTHETIC01","studentFlag":0}]`, "fitness:student:SYNTHETIC01"}, {`[{"studentNo":20260001,"studentFlag":0}]`, "fitness:student:20260001"}, {`[{"studentNo":true,"studentFlag":0}]`, ""}, {`[{"studentNo":1e30,"studentFlag":0}]`, ""}, {`[{"studentNo":"SYNTHETIC01","studentFlag":true}]`, ""}, {`[{"studentNo":"SYNTHETIC01","studentFlag":1}]`, ""}, {`[{"studentNo":"SYNTHETIC01","studentFlag":"2"}]`, ""}} {
		f := profileShapeHTTP{fake: &fake{t: t}, body: tc.body}
		s := Service{Session: campussession.Service{Host: Host, Start: origin + "/login", Portal: f, Auth: f}}
		account, e := s.Identity(context.Background(), []byte("SYNTHETIC_COOKIE"))
		if tc.account == "" {
			if e == nil {
				t.Fatal("unreviewed identity field type or non-student accepted")
			}
		} else if e != nil || account != tc.account {
			t.Fatal(account, e)
		}
	}
}
