package teaching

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

const supplementFixture = `{"xsxx":{"XH":"SYNTHETIC01","XNM":"2026","XQM":"16","XNMC":"2026-2027","XQMMC":"夏季"},"sjkList":[{"sfsjk":"1","sjkcgs":"<b>合成实践</b><br>第1周 <script>PRIVATE_SCRIPT</script>","studentNo":"PRIVATE_ID"},{"sfsjk":0,"qtkcgs":"其他合成安排","private":"PRIVATE_VALUE"}],"jxhjkcList":[{"jxhjkcgs":"<a href='https://private.example/?token=PRIVATE_TOKEN'>合成教学环节</a>"}]}`

func supplementReply(body string) transport.Reply {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}
}

func TestSupplementUsesOfficialFormattedFields(t *testing.T) {
	q := contracts.CampusQuery{AccountRef: "teaching:student:SYNTHETIC01", ResourceRef: "teaching:term:2026:3", View: "teaching_supplement_v1", Limit: 10}
	rows, account, e := parseSupplement(supplementReply(supplementFixture), q.ResourceRef, "2026", "16")
	if e != nil || account != q.AccountRef || len(rows) != 3 || rows[0].Academic.Kind != "practice" || rows[0].Academic.ScheduleText != "合成实践 第1周" || rows[1].Academic.Kind != "other" || rows[2].Academic.Kind != "teaching_activity" {
		t.Fatal(rows, account, e)
	}
	for _, row := range rows {
		if _, e := contracts.ProjectAcademic(contracts.TimetableSupplementCapability, q, row); e != nil {
			t.Fatal("provider row rejected by fixed projection", e)
		}
	}
	b, _ := json.Marshal(rows)
	for _, secret := range []string{"PRIVATE", "private.example", "studentNo", "<a", "<b"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("unselected field, link, or script escaped")
		}
	}
	for _, body := range []string{strings.Replace(supplementFixture, `"sfsjk":"1"`, `"sfsjk":"2"`, 1), strings.Replace(supplementFixture, `"sjkcgs":"<b>合成实践</b><br>第1周 <script>PRIVATE_SCRIPT</script>"`, `"sjkcgs":""`, 1), strings.Replace(supplementFixture, `"XQM":"16"`, `"XQM":"3"`, 1), `{"xsxx":{"XH":"SYNTHETIC01","XNM":"2026","XQM":"16"},"sjkList":null,"jxhjkcList":[]}`, strings.Replace(supplementFixture, `"sjkList":[`, `"sjkList":[{"sfsjk":1,"sjkcgs":[]},`, 1)} {
		if _, _, e := parseSupplement(supplementReply(body), q.ResourceRef, "2026", "16"); e == nil {
			t.Fatal("changed supplementary timetable accepted")
		}
	}
	if rows, _, e := parseSupplement(supplementReply(`{"xsxx":{"XH":"SYNTHETIC01","XNM":"2026","XQM":"16"},"sjkList":[],"jxhjkcList":[]}`), q.ResourceRef, "2026", "16"); e != nil || len(rows) != 0 {
		t.Fatal("legitimate empty source rejected", e)
	}
}

type supplementHTTP struct {
	t        *testing.T
	identity string
	writes   int
}

func (f *supplementHTTP) Get(_ context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	if u.Path != "/jaccountlogin" || strings.Contains(h.Get("Cookie"), "JAAuthCookie") {
		f.t.Fatal("unexpected diagnostic login")
	}
	return transport.Reply{Status: 200, Header: http.Header{}}, nil
}
func (f *supplementHTTP) Post(_ context.Context, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
	f.writes++
	form, e := url.ParseQuery(string(b))
	if e != nil || u.String() != endpoint || len(form) != 4 || form.Get("xnm") != "2026" || form.Get("xqm") != "16" || form.Get("xsdm") != "" || strings.Contains(h.Get("Cookie"), "JAAuthCookie") {
		f.t.Fatal("request left own fixed supplementary timetable")
	}
	return supplementReply(strings.Replace(supplementFixture, "SYNTHETIC01", f.identity, 1)), nil
}
func TestSupplementRequiresOwnIdentityAndBoundQuery(t *testing.T) {
	f := &supplementHTTP{t: t, identity: "SYNTHETIC01"}
	s := Service{Session: campussession.Service{Host: Host, Start: "https://i.sjtu.edu.cn/jaccountlogin", Portal: f, Auth: f}}
	q := contracts.CampusQuery{AccountRef: "teaching:student:SYNTHETIC01", ResourceRef: "teaching:term:2026:3", View: "teaching_supplement_v1", Limit: 2}
	p, e := s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, "")
	if e != nil || len(p.Rows) != 2 || p.Next == "" || f.writes != 1 {
		t.Fatal(p, e)
	}
	f.identity = "OTHER_SYNTHETIC"
	if _, e = s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, ""); e == nil {
		t.Fatal("other student accepted")
	}
	q.Date = "2026-10-01"
	before := f.writes
	if _, e = s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, ""); e == nil || f.writes != before {
		t.Fatal("unreviewed date filter queried")
	}
}
