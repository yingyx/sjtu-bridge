package shuttle

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const guide = `<p>一、闵行---徐汇</p><p><img src="/web/static/images/user//1/20260101/1.jpg"></p><p>春节不运行</p><p>二、闵行---张江</p><p><img src="/web/static/images/user//1/20260101/2.jpg"></p><p>周末停驶。本时刻表2026年1月1日起执行。</p><p>校园巴士</p><p>一、闵行校区</p><p><img src="/web/static/images/user//1/20260101/3.png"></p><p>二、闵行校区---北校区</p><p><img src="/web/static/images/user//1/20260101/4.png"></p><p>投诉与建设</p><p>以官网临时调整为准</p>`

type fake struct{}

func (fake) Post(_ context.Context, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"code":200,"data":{"newsTitle":"班车查询","releaseMode":"以内容形式发布","viewTypeName":"公开查看","newsContent":` + strconv.Quote(guide) + `}}`)}, nil
}
func TestRoutesAndExplicitImageBoundary(t *testing.T) {
	items, e := parse(guide)
	if e != nil || len(items) != 4 || items[1].SourceID != "minhang-zhangjiang" || len(items[1].Content.Links) != 1 || !strings.Contains(items[1].Content.Text, "周末停驶") {
		t.Fatal(items, e)
	}
	p := &Provider{client: fake{}}
	r, e := p.List(context.Background(), contracts.ShuttleGet, contracts.ListInput{ItemID: "minhang-zhangjiang"})
	if e != nil || r.Meta.Completeness != "partial" || len(r.Warnings) != 1 || r.Warnings[0].Code != "TIMETABLE_IMAGE_ONLY" {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestChangedImageSourceRejected(t *testing.T) {
	for _, s := range []string{strings.ReplaceAll(guide, "/web/static/images/user//1/20260101/1.jpg", "https://other.invalid/x.jpg"), strings.ReplaceAll(guide, "二、闵行---张江", "另一个栏目"), guide + "<p>三、新增线路</p>", "maintenance"} {
		if _, e := parse(s); e == nil {
			t.Fatal("changed guide accepted")
		}
	}
	p := &Provider{client: fake{}}
	if _, e := p.List(context.Background(), contracts.ShuttleRoutes, contracts.ListInput{Limit: 1, Query: "not supported"}); e == nil {
		t.Fatal("unknown filter accepted")
	}
}
