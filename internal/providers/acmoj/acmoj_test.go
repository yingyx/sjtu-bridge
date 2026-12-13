package acmoj

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const syntheticPAT = "acmoj-synthetic-test-token-not-real"
const syntheticAccount = "acmoj:user:sample.user"
const profile = `{"username":"sample.user","friendly_name":"PRIVATE_NAME","student_id":"PRIVATE_ID"}`
const course = `{"id":7,"name":"Programming","description":"Class description","term":{"id":1,"name":"Fall"},"tag":{"id":2,"name":"Lab"},"join_url":"/PRIVATE_JOIN"}`
const problemset = `{"id":8,"name":"Homework","type":"homework","course":{"id":7,"name":"Programming"},"description":"Practice","allowed_languages":["cpp","python"],"start_time":"2026-01-01T00:00:00+08:00","end_time":"2026-02-01T00:00:00+08:00","late_submission_deadline":null,"problems":[{"id":1000,"title":"A+B"},{"id":1001,"title":null}],"join_url":"/PRIVATE_JOIN"}`
const problem = `{"id":1000,"title":"A+B","description":"Add two numbers","input":"a b","output":"sum","data_range":"int32","examples":[{"name":"example","input":"1 2","output":"3","description":"sample"}],"languages_accepted":["cpp","python"],"attachments":[{"name":"handout.txt","size_bytes":3,"url":"/OnlineJudge/api/v1/problem/1000/attachment/handout.txt"}],"plan_summary":{"subtasks":[{"id":"main","name":"Main","score":100,"testpoints":[{"id":"1","limits":{"time_msecs":1000,"memory_bytes":67108864,"file_count":-1}}]}]}}`
const submission = `{"id":9,"friendly_name":"PRIVATE_NAME","problem":{"id":1000,"title":"A+B"},"status":"accepted","language":"cpp","score":100,"should_show_score":true,"should_auto_reload":false,"public":false,"created_at":"2026-01-01T00:00:00+08:00","message":"Accepted","details":{"tests":1},"time_msecs":10,"memory_bytes":1024,"code_url":"/OnlineJudge/api/v1/submission/9/code","abort_url":"/PRIVATE_ABORT"}`

type fakeHTTP struct {
	t             *testing.T
	data          map[string]transport.Reply
	calls         []string
	profiles      int
	switched      bool
	profileResult *transport.Reply
}

func reply(body string) transport.Reply {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json; charset=utf-8"}}, Body: []byte(body)}
}
func (f *fakeHTTP) Get(_ context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	f.t.Helper()
	if !Allowed(u) {
		f.t.Fatalf("unreviewed request: %s", u)
	}
	if h.Get("Authorization") != "Bearer "+syntheticPAT {
		f.t.Fatal("missing bearer")
	}
	f.calls = append(f.calls, u.RequestURI())
	if u.Path == base+"/user/profile" {
		f.profiles++
		if f.profileResult != nil {
			return *f.profileResult, nil
		}
		if f.switched && f.profiles > 1 {
			return reply(`{"username":"other.user"}`), nil
		}
		return reply(profile), nil
	}
	r, ok := f.data[u.RequestURI()]
	if !ok {
		f.t.Fatalf("unexpected request: %s", u.RequestURI())
	}
	return r, nil
}

func TestPATFailuresExposeOnlySafeStageAndStatus(t *testing.T) {
	f := &fakeHTTP{t: t}
	_, e := (&Service{HTTP: f}).Identity(context.Background(), []byte("not-an-acmoj-pat"))
	var ce *contracts.Error
	if !errors.As(e, &ce) || ce.Code != "INVALID_ARGUMENT" || Diagnose(e).Stage != "credential_format" || len(f.calls) != 0 {
		t.Fatal("local credential format confused with upstream rejection")
	}
	for _, tc := range []struct {
		r           transport.Reply
		stage, code string
	}{{transport.Reply{Status: 401, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"message":"` + syntheticPAT + `"}`)}, "profile_response", "AUTH_REQUIRED"}, {transport.Reply{Status: 403}, "profile_response", "PERMISSION_DENIED"}, {reply(`{"username":null,"student_id":"PRIVATE_ID"}`), "profile_identity", "UPSTREAM_CHANGED"}, {transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte(syntheticPAT)}, "profile_payload", "UPSTREAM_CHANGED"}} {
		f = &fakeHTTP{t: t, profileResult: &tc.r}
		_, e = (&Service{HTTP: f}).Identity(context.Background(), []byte(syntheticPAT))
		ce = nil
		d := Diagnose(e)
		if !errors.As(e, &ce) || ce.Code != tc.code || d.Stage != tc.stage || d.Status != tc.r.Status {
			t.Fatalf("safe diagnosis %+v %v", d, e)
		}
		b, _ := json.Marshal(d)
		if strings.Contains(e.Error(), syntheticPAT) || strings.Contains(e.Error(), "PRIVATE_ID") || strings.Contains(string(b), "sample.user") {
			t.Fatal("private diagnostic escaped")
		}
	}
}
func query(id, resource string) contracts.CampusQuery {
	r, _ := contracts.AcmojRules(id)
	return contracts.CampusQuery{AccountRef: syntheticAccount, ResourceRef: resource, View: r.View, Limit: min(10, r.MaxLimit)}
}
func errCode(err error) string {
	if err == nil {
		return ""
	}
	b, _ := json.Marshal(err)
	return string(b)
}

func TestReadOfficialSurfaceAndDropPersonalAndActionFields(t *testing.T) {
	tests := []struct{ id, resource, path, body, kind string }{
		{contracts.AcmojCoursesCapability, "acmoj:courses:catalog", base + "/course/", `{"courses":[` + course + `],"next":null}`, "course"},
		{contracts.AcmojMyCoursesCapability, "acmoj:courses:self", base + "/user/courses", `{"courses":[` + course + `]}`, "course"},
		{contracts.AcmojCourseCapability, "acmoj:course:7", base + "/course/7", course, "course"},
		{contracts.AcmojCourseProblemsetsCapability, "acmoj:course:7", base + "/course/7/problemsets", `{"problemsets":[` + problemset + `]}`, "problemset"},
		{contracts.AcmojMyProblemsetsCapability, "acmoj:problemsets:self", base + "/user/problemsets", `{"problemsets":[` + problemset + `]}`, "problemset"},
		{contracts.AcmojProblemsetCapability, "acmoj:problemset:8", base + "/problemset/8", problemset, "problemset"},
		{contracts.AcmojProblemsCapability, "acmoj:problems:catalog", base + "/problem/", `{"problems":[{"id":1000,"title":"A+B"}],"next":null}`, "problem"},
		{contracts.AcmojProblemCapability, "acmoj:problem:1000", base + "/problem/1000", problem, "problem"},
		{contracts.AcmojSubmissionsCapability, "acmoj:submissions:self", base + "/submission/?username=sample.user", `{"submissions":[` + submission + `],"next":null}`, "submission"},
		{contracts.AcmojSubmissionCapability, "acmoj:submission:9", base + "/submission/9", submission, "submission"},
		{contracts.AcmojLanguagesCapability, "acmoj:languages:catalog", base + "/meta/info/language", `{"cpp":{"name":"C++","extension":"cpp"}}`, "language"},
		{contracts.AcmojJudgeStatusesCapability, "acmoj:statuses:catalog", base + "/meta/info/judge-status", `{"accepted":{"name":"Accepted","name_short":"AC","color":"green"}}`, "judge_status"},
		{contracts.AcmojRunnersCapability, "acmoj:runners:visible", base + "/meta/runner-status", `[{"id":"runner1","name":"Judge","hardware":"x64","provider":"School","status":{"name":"Idle","color":"blue"},"message":"Ready","last_seen":"2026-01-01T00:00:00Z"}]`, "runner"},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			f := &fakeHTTP{t: t, data: map[string]transport.Reply{tc.path: reply(tc.body)}}
			s := &Service{HTTP: f}
			p, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, query(tc.id, tc.resource), "")
			if e != nil || len(p.Rows) != 1 || p.Rows[0].Acmoj.Kind != tc.kind {
				t.Fatalf("read: %+v %v", p, e)
			}
			if p.AccountRef != syntheticAccount || f.profiles != 2 {
				t.Fatal("missing live identity checks")
			}
			b, _ := json.Marshal(p)
			for _, secret := range []string{"PRIVATE_ID", "PRIVATE_NAME", "PRIVATE_JOIN", "PRIVATE_ABORT", "acmoj-synthetic"} {
				if strings.Contains(string(b), secret) {
					t.Fatal("unreviewed field escaped")
				}
			}
			if tc.id == contracts.AcmojProblemCapability {
				r := p.Rows[0].Acmoj
				if len(r.Plan) != 1 || r.Plan[0].Testpoints[0].Limits == nil || len(r.Attachments) != 1 || len(r.Examples) != 1 {
					t.Fatalf("incomplete problem: %+v", r)
				}
			}
		})
	}
}

func TestDeployedNaiveTimestampsArePreservedWithoutInventedTimezone(t *testing.T) {
	localProblemset := strings.ReplaceAll(problemset, "+08:00", "")
	v, e := object([]byte(localProblemset))
	if e != nil {
		t.Fatal(e)
	}
	row, e := decodeProblemset(v, "acmoj:problemsets:self")
	if e != nil || row.Acmoj.StartAt != "2026-01-01T00:00:00" {
		t.Fatal("local problemset", e)
	}
	v, _ = object([]byte(strings.ReplaceAll(submission, "+08:00", "")))
	row, e = decodeSubmission(v, "acmoj:submissions:self", false)
	if e != nil || row.Acmoj.CreatedAt != "2026-01-01T00:00:00" {
		t.Fatal("local submission", e)
	}
	runners, e := decodeRunners([]byte(`[{"id":"r1","name":"Synthetic runner","status":{"name":"Idle","color":"blue"},"last_seen":"2026-01-01T00:00:00.123456"}]`), "acmoj:runners:visible")
	if e != nil || len(runners) != 1 || runners[0].Acmoj.LastSeen != "2026-01-01T00:00:00.123456" {
		t.Fatal("local runner", e)
	}
	for _, input := range []string{"2026-02-30T00:00:00", "2026-01-01T00:00:00EVIL", "2026-01-01T25:00:00", "2026-01-01T00:00:00.1234567890", "2026-01-01T00:00:00,1"} {
		b, _ := json.Marshal(input)
		_, e := sourceTime(sourceObject{"created_at": b}, "created_at")
		if e == nil || Diagnose(e).Stage != "timestamp_created_at" {
			t.Fatal("invalid timestamp accepted or unsafe diagnostics", input, e)
		}
	}
}

func TestFullProblemsetSetPaginationIgnoresOnlySetOrdering(t *testing.T) {
	path := base + "/user/problemsets"
	other := strings.Replace(problemset, `"id":8`, `"id":9`, 1)
	f := &fakeHTTP{t: t, data: map[string]transport.Reply{path: reply(`{"problemsets":[` + other + `,` + problemset + `]}`)}}
	s := &Service{HTTP: f}
	q := query(contracts.AcmojMyProblemsetsCapability, "acmoj:problemsets:self")
	q.Limit = 1
	p, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
	if e != nil || len(p.Rows) != 1 || p.Rows[0].Ref != "acmoj:problemset:8" || p.Next == "" {
		t.Fatal("first", p, e)
	}
	f.data[path] = reply(`{"problemsets":[` + strings.Replace(problemset, `["cpp","python"]`, `["python","cpp"]`, 1) + `,` + other + `]}`)
	p2, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, p.Next)
	if e != nil || len(p2.Rows) != 1 || p2.Rows[0].Ref != "acmoj:problemset:9" {
		t.Fatal("set reordering invalidated pagination", p2, e)
	}
	f.data[path] = reply(`{"problemsets":[` + strings.Replace(problemset, `"Practice"`, `"Changed content"`, 1) + `,` + other + `]}`)
	if _, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, p.Next); e == nil {
		t.Fatal("actual content change accepted")
	}
}

func TestCodeRedirectDiagnosticNeverFollowsOrReturnsLocation(t *testing.T) {
	location := "https://unreviewed.example/private?token=PRIVATE_VALUE"
	f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/submission/9": reply(submission), base + "/submission/9/code": {Status: 302, Header: http.Header{"Location": {location}}}}}
	s := &Service{HTTP: f}
	_, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, query(contracts.AcmojSubmissionCodeCapability, "acmoj:submission:9"), "")
	if e == nil || Diagnose(e).Stage != "code_redirect_external_or_insecure" || Diagnose(e).Status != 302 || strings.Contains(e.Error(), "PRIVATE") || strings.Contains(e.Error(), "unreviewed.example") {
		t.Fatal("unsafe redirect diagnostic", e)
	}
	if len(f.calls) != 3 {
		t.Fatal("unexpected redirect followed", f.calls)
	}
}

func TestCodeRedirectClassifiesOfficialObjectRouteWithoutAllowingIt(t *testing.T) {
	origin, _ := url.Parse(root + base + "/submission/9/code")
	for _, tc := range []struct{ path, stage string }{{"/OnlineJudge/oj-submissions/9.code?X-Amz-Signature=SYNTHETIC", "code_redirect_exact_submission_s3"}, {"/OnlineJudge/oj-submissions/8.code?X-Amz-Signature=SYNTHETIC", "code_redirect_other_submission_s3"}, {"/OnlineJudge/login?next=PRIVATE", "code_redirect_first_party_sign_in"}} {
		u, _ := url.Parse(root + tc.path)
		if Allowed(u) {
			t.Fatal("unreviewed redirect admitted")
		}
		r := transport.Reply{Status: 302, Header: http.Header{"Location": {tc.path}}}
		if got := codeResponseStage(origin, r); got != tc.stage {
			t.Fatal("wrong fixed route stage", got)
		}
	}
}

func TestBoundedSourceHasSeparateView(t *testing.T) {
	f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/submission/9": reply(submission), base + "/submission/9/code": {Status: 200, Header: http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, Body: []byte("int main() {}\n")}}}
	s := &Service{HTTP: f}
	q := query(contracts.AcmojSubmissionCodeCapability, "acmoj:submission:9")
	p, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
	if e != nil || len(p.Rows) != 1 || p.Rows[0].Acmoj.Code != "int main() {}\n" || p.Rows[0].Acmoj.Score != nil || p.Rows[0].Acmoj.Message != "" {
		t.Fatalf("code projection %+v %v", p, e)
	}
	f.data[base+"/submission/9"] = reply(strings.Replace(submission, "/OnlineJudge/api/v1/submission/9/code", "https://evil.example/code", 1))
	if _, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, ""); e == nil {
		t.Fatal("external source URL accepted")
	}
	f.data[base+"/submission/9"] = reply(submission)
	r := f.data[base+"/submission/9/code"]
	r.Body = make([]byte, 32769)
	f.data[base+"/submission/9/code"] = r
	if _, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, ""); e == nil {
		t.Fatal("large code accepted")
	}
}
func TestPaginationPreservesLocalRowsAndValidatesNextURL(t *testing.T) {
	first := `{"courses":[` + course + `,` + strings.Replace(course, `"id":7`, `"id":6`, 1) + `],"next":"/OnlineJudge/api/v1/course/?cursor=5&keyword=test"}`
	f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/course/?keyword=test": reply(first), base + "/course/?cursor=5&keyword=test": reply(`{"courses":[],"next":null}`)}}
	s := &Service{HTTP: f}
	q := query(contracts.AcmojCoursesCapability, "acmoj:courses:catalog")
	q.Query = "test"
	q.Limit = 1
	p, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
	if e != nil || len(p.Rows) != 1 || len(p.Next) > 64 || p.Next == "" {
		t.Fatalf("page1 %+v %v", p, e)
	}
	p, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, p.Next)
	if e != nil || p.Rows[0].Ref != "acmoj:course:6" || p.Next != "1:5:0:-" {
		t.Fatalf("page2 %+v %v", p, e)
	}
	p, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, p.Next)
	if e != nil || len(p.Rows) != 0 || p.Next != "" {
		t.Fatalf("page3 %+v %v", p, e)
	}
	for _, next := range []string{"https://evil.example/OnlineJudge/api/v1/course/?cursor=5&keyword=test", "/OnlineJudge/api/v1/course/?cursor=5&keyword=changed", "/OnlineJudge/api/v1/submission/?cursor=5&username=other"} {
		f.data[base+"/course/?keyword=test"] = reply(strings.Replace(first, "/OnlineJudge/api/v1/course/?cursor=5&keyword=test", next, 1))
		if _, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, ""); e == nil {
			t.Fatal("unreviewed next accepted")
		}
	}
}
func TestMalformedOrChangedIdentityFailsWithoutResults(t *testing.T) {
	q := query(contracts.AcmojCourseCapability, "acmoj:course:7")
	for _, body := range []string{`null`, `{}`, strings.Replace(course, `"id":7`, `"id":8`, 1), strings.Replace(course, `"id":7`, `"id":7,"ID":8`, 1), `{"id":7,"name":"x","description":123}`} {
		f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/course/7": reply(body)}}
		_, e := (&Service{HTTP: f}).Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
		if e == nil {
			t.Fatal("malformed response accepted")
		}
	}
	f := &fakeHTTP{t: t, switched: true, data: map[string]transport.Reply{base + "/course/7": reply(course)}}
	p, e := (&Service{HTTP: f}).Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
	if e == nil || len(p.Rows) != 0 {
		t.Fatal("changed identity published")
	}
}
func TestFixedReadDestinationsAndHTTPFailures(t *testing.T) {
	for _, raw := range []string{root + base + "/problem/1000/submit", root + base + "/course/7/join", root + base + "/submission/9/abort", root + base + "/oauth/token", root + base + "/problem/1000?x=1", root + base + "/submission/?username=other&username=sample.user", root + base + "/problem/1000/attachment/../secret", root + base + "/problem/1000/attachment/a%2fb", strings.Replace(root, "https", "http", 1) + base + "/user/profile"} {
		u, _ := url.Parse(raw)
		if Allowed(u) {
			t.Fatalf("allowed %s", raw)
		}
	}
	q := query(contracts.AcmojCourseCapability, "acmoj:course:7")
	for _, st := range []int{302, 401, 403, 404, 429, 500} {
		f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/course/7": {Status: st, Header: http.Header{"Location": {"https://evil.example/"}}, Body: []byte(syntheticPAT)}}}
		p, e := (&Service{HTTP: f}).Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
		if e == nil || len(p.Rows) != 0 || strings.Contains(errCode(e), syntheticPAT) {
			t.Fatalf("status %d leaked result or secret: %+v %v", st, p, e)
		}
	}
	q.ItemID = "9"
	f := &fakeHTTP{t: t, data: map[string]transport.Reply{}}
	if _, e := (&Service{HTTP: f}).Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, ""); e == nil || len(f.calls) != 0 {
		t.Fatal("irrelevant query field fetched")
	}
}

type rangeFake struct {
	fakeHTTP
	etag       string
	wrongRange bool
	rangeCalls int
}

func (f *rangeFake) GetBounded(_ context.Context, u *url.URL, h http.Header, max int) (transport.Reply, error) {
	f.t.Helper()
	if !Allowed(u) || u.Path != base+"/problem/1000/attachment/handout.txt" || h.Get("Authorization") != "Bearer "+syntheticPAT || max > contracts.ContentChunkSize {
		f.t.Fatal("unreviewed bounded content request")
	}
	f.rangeCalls++
	var start, end int64
	if _, e := fmt.Sscanf(h.Get("Range"), "bytes=%d-%d", &start, &end); e != nil || end-start+1 != int64(max) {
		f.t.Fatal("wrong range")
	}
	etag := f.etag
	if etag == "" {
		etag = `"v1"`
	}
	headers := http.Header{"Content-Type": {"text/plain"}, "Etag": {etag}, "Content-Range": {fmt.Sprintf("bytes %d-%d/3", start, end)}}
	if f.wrongRange {
		headers.Set("Content-Range", "bytes 0-2/3")
	}
	data := []byte("abc")[start : end+1]
	return transport.Reply{Status: 206, Header: headers, Body: append([]byte{}, data...)}, nil
}
func TestAttachmentExactMembershipRangeAndVersion(t *testing.T) {
	f := &rangeFake{fakeHTTP: fakeHTTP{t: t, data: map[string]transport.Reply{base + "/problem/1000": reply(problem)}}}
	s := &Service{HTTP: f}
	q := query(contracts.AcmojAttachmentContentCapability, "acmoj:problem:1000")
	q.ItemID = "handout.txt"
	scope := q.Scope(contracts.AcmojAttachmentContentCapability)
	d, e := s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, q.ItemID)
	if e != nil || d.Size != 3 || d.Name != q.ItemID || d.Version == "" {
		t.Fatalf("describe %+v %v", d, e)
	}
	r, e := s.ReadContent(context.Background(), []byte(syntheticPAT), scope, q.ItemID, d.Version, 1, 2)
	if e != nil || string(r.Data) != "bc" || r.Size != 3 {
		t.Fatalf("read %+v %v", r, e)
	}
	f.etag = `"v2"`
	if _, e = s.ReadContent(context.Background(), []byte(syntheticPAT), scope, q.ItemID, d.Version, 0, 3); e == nil {
		t.Fatal("changed version accepted")
	}
	f.etag = `W/"v2"`
	if _, e = s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, q.ItemID); e == nil {
		t.Fatal("weak version accepted")
	}
	f.etag = `"v1"`
	f.wrongRange = true
	if _, e = s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, q.ItemID); e == nil {
		t.Fatal("wrong range accepted")
	}
	f.wrongRange = false
	calls := f.rangeCalls
	if _, e = s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, "not-listed.txt"); e == nil || calls != f.rangeCalls {
		t.Fatal("unlisted attachment fetched")
	}
}
