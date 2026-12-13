package teaching

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/providers/campussession"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const termHTML = `<!doctype html><html><select id="xnm" name="xnm"><option value="">全部</option><option value="2026" selected>2026-2027</option><option value="2025">2025-2026</option><option value="2024" disabled>2024-2025</option></select><select id="xqm"><option value="3" selected>秋季</option><option value="12">春季</option><option value="16">夏季</option></select><span>DO_NOT_RETURN</span></html>`

func termReply(body string) transport.Reply {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"text/html;charset=UTF-8"}}, Body: []byte(body)}
}
func TestTeachingTermSelectorsAreSourceChoices(t *testing.T) {
	rows, year, xqm, e := parseTermSelectors(termReply(termHTML))
	if e != nil || len(rows) != 6 || year != "2026" || xqm != "3" {
		t.Fatal(rows, year, xqm, e)
	}
	q := contracts.CampusQuery{AccountRef: "teaching:student:SYNTHETIC01", ResourceRef: "teaching:self", View: "teaching_terms_v1", Limit: 100}
	if rows[2].Academic.TermID != "teaching:term:2026:3" {
		t.Fatal("summer selector lost")
	}
	for _, row := range rows {
		if _, e := contracts.ProjectAcademic(contracts.TimetableTermsCapability, q, row); e != nil {
			t.Fatal(e)
		}
	}
	legacy := strings.Replace(termHTML, `<option value="2025">`, `<option value="1995">1995-1996</option><option value="1999">1999-2000</option><option value="2025">`, 1)
	if historicRows, _, _, e := parseTermSelectors(termReply(legacy)); e != nil || len(historicRows) != 6 {
		t.Fatal("historical options changed the supported current-year boundary", e)
	}
	for _, body := range []string{`<html>login</html>`, strings.Replace(termHTML, `id="xnm"`, `id="other"`, 1), strings.Replace(termHTML, `value="16"`, `value="99"`, 1), strings.Replace(termHTML, `value="2025"`, `value="2026"`, 1), strings.Replace(termHTML, `value="12"`, `value="12" selected`, 1)} {
		if _, _, _, e := parseTermSelectors(termReply(body)); e == nil {
			t.Fatal("invalid selector accepted")
		}
	}
}

type termStub struct {
	t        *testing.T
	identity string
	queried  bool
}

func (f *termStub) Get(_ context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	if !Allowed(u) || strings.Contains(h.Get("Cookie"), "JAAuthCookie") {
		f.t.Fatal("unreviewed request")
	}
	if u.String() == timetableIndex {
		return termReply(termHTML), nil
	}
	return transport.Reply{Status: 200, Header: http.Header{}}, nil
}
func (f *termStub) Post(_ context.Context, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
	f.queried = true
	q, _ := url.ParseQuery(string(b))
	if u.String() != endpoint || q.Get("xnm") != "2026" || q.Get("xqm") != "3" {
		f.t.Fatal("identity did not use source default term")
	}
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"xsxx":{"XH":"` + f.identity + `","XNM":"2026","XQM":"3"},"kbList":[]}`)}, nil
}
func TestTeachingTermsRequireSameSessionIdentity(t *testing.T) {
	f := &termStub{t: t, identity: "SYNTHETIC01"}
	s := Service{Session: campussession.Service{Host: Host, Start: "https://i.sjtu.edu.cn/jaccountlogin", Portal: f, Auth: f}}
	q := contracts.CampusQuery{AccountRef: "teaching:student:SYNTHETIC01", ResourceRef: "teaching:self", View: "teaching_terms_v1", Limit: 2}
	p, e := s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, "")
	if e != nil || len(p.Rows) != 2 || p.Next == "" || !f.queried {
		t.Fatal(p, e)
	}
	f.identity = "OTHER_SYNTHETIC"
	if _, e = s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, ""); e == nil {
		t.Fatal("changed identity accepted")
	}
	q.Date = "2026-10-01"
	if _, e = s.Read(context.Background(), []byte("SYNTHETIC_COOKIE"), q.AccountRef, q, ""); e == nil {
		t.Fatal("unreviewed date filter accepted")
	}
}
