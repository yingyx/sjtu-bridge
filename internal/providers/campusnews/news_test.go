package campusnews

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

type fake struct {
	call func(string, *url.URL, http.Header, []byte) (transport.Reply, error)
}

func (f fake) Get(_ context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	return f.call("GET", u, h, nil)
}
func (f fake) Post(_ context.Context, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
	return f.call("POST", u, h, b)
}
func response(kind, body string) transport.Reply {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {kind}}, Body: []byte(body)}
}

const archive = `<div class="list-card-h"><a class="card" href="/jdyw/20260101/100.html"><p class="dot">测试新闻甲</p><div class="time"><span>2026年01月01日</span></div></a><a class="card" href="/jdyw/20260102/101.html"><p class="dot">测试新闻乙</p><div class="time"><span>2026年01月02日</span></div></a></div><script>totalPage: 3</script>`

func TestArchivePaginationAndArticle(t *testing.T) {
	calls := []string{}
	f := fake{func(method string, u *url.URL, _ http.Header, _ []byte) (transport.Reply, error) {
		if method != "GET" || !allowed(u) {
			t.Fatal(u)
		}
		calls = append(calls, u.Path)
		if strings.Contains(u.Path, "index") {
			return response("text/html", archive), nil
		}
		return response("text/html", `<div class="Article-title"><h2>测试新闻</h2></div><span id="ivs_date">2026年01月01日</span><div class="Article_content"><p>测试正文</p><script>DO_NOT_RETURN</script><a href="/resource/test.pdf">测试附件</a></div>`), nil
	}}
	p := &Provider{clients: map[string]Fetcher{"news.sjtu.edu.cn": f}}
	r, e := p.List(context.Background(), contracts.CampusNewsArchive, contracts.ListInput{Limit: 1})
	if e != nil || r.Meta.NextCursor == nil || r.Data.Items[0].SourceID != "20260101/100" {
		t.Fatalf("%+v %v", r, e)
	}
	r, e = p.List(context.Background(), contracts.CampusNewsArchive, contracts.ListInput{Limit: 1, Cursor: *r.Meta.NextCursor})
	if e != nil || r.Meta.NextCursor == nil || r.Data.Items[0].SourceID != "20260102/101" {
		t.Fatalf("%+v %v", r, e)
	}
	_, e = p.List(context.Background(), contracts.CampusNewsArchive, contracts.ListInput{Limit: 1, Cursor: *r.Meta.NextCursor})
	if e != nil || calls[2] != "/jdyw/index_2.html" {
		t.Fatal(calls, e)
	}
	r, e = p.List(context.Background(), contracts.CampusNewsGet, contracts.ListInput{ItemID: "20260101/100"})
	if e != nil || r.Data.Items[0].Content.Text != "测试正文\n测试附件" || len(r.Data.Items[0].Content.Links) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestSchoolNoticesArchive(t *testing.T) {
	items, total, e := parseArchive([]byte(`<ul class="uli14 list-date border"><li><a href="/tg/20260101/100.html" title="学校通告">学校通告</a><span class="time">2026.01.01</span></li></ul><script>totalPage: 1</script>`), "www.sjtu.edu.cn", "tg")
	if e != nil || total != 1 || len(items) != 1 || items[0].SourceID != "20260101/100" {
		t.Fatal(items, total, e)
	}
}
func TestFulltextUsesOnlyQueryEndpoint(t *testing.T) {
	f := fake{func(method string, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
		if method != "POST" || u.Path != searchPath || !allowed(u) || h.Get("Authorization") != "tourist" || h.Get("Owner") != owner || h.Get("Cookie") != "" {
			t.Fatal("unexpected search request")
		}
		var q map[string]any
		if json.Unmarshal(b, &q) != nil || q["keyWord"] != "测试" || q["token"] != "tourist" {
			t.Fatal("bad query")
		}
		return response("application/json", `{"code":"0000","data":{"page":{"current":0,"size":10,"total":1,"records":[{"title":"<span>测试</span>通知","intro":"测试摘要","url":"//jwc.sjtu.edu.cn/info/1222/101.htm","createDate":"2026-01-01 12:00:00","columnName":"教学运行"}]}}}`), nil
	}}
	p := &Provider{clients: map[string]Fetcher{"www.jwc.sjtu.edu.cn": f}}
	r, e := p.List(context.Background(), contracts.TeachingNoticesFulltext, contracts.ListInput{Limit: 10, Query: "测试"})
	if e != nil || len(r.Data.Items) != 1 || r.Data.Items[0].Title != "测试通知" || r.Data.Items[0].SourceID != "1222/101" {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestFailureAndPathBoundaries(t *testing.T) {
	for _, raw := range []string{"https://news.sjtu.edu.cn/jdyw/index_101.html", "https://news.sjtu.edu.cn/jdyw/index_0.html", "https://news.sjtu.edu.cn/jdyw/20260101/100.html?x=1", "https://www.jwc.sjtu.edu.cn/aop_component//webber/search/search/search/clickButton", "https://other.invalid/tg/index.html"} {
		u, _ := url.Parse(raw)
		if allowed(u) {
			t.Fatal(raw)
		}
	}
	if _, _, e := parseArchive([]byte(`<html>maintenance</html>`), "news.sjtu.edu.cn", "jdyw"); e == nil {
		t.Fatal("maintenance accepted as empty")
	}
	if _, _, e := parseArchive([]byte(strings.ReplaceAll(archive, "/jdyw/20260101/100.html", "https://other.invalid/100.html")), "news.sjtu.edu.cn", "jdyw"); e == nil {
		t.Fatal("foreign article accepted")
	}
	p := &Provider{clients: map[string]Fetcher{}}
	for _, in := range []contracts.ListInput{{ItemID: "https://news.sjtu.edu.cn/jdyw/20260101/100.html"}, {ItemID: "../../other"}, {ItemID: "20260101/100", Query: "other"}} {
		if _, e := p.List(context.Background(), contracts.CampusNewsGet, in); e == nil {
			t.Fatal("invalid selector accepted")
		}
	}
}
