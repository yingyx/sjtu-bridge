package librarydiscovery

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

const syntheticID = "00000000-0000-0000-0000-000000000001"

type fake struct {
	call func(string, *url.URL, http.Header, []byte) (transport.Reply, error)
}

func (f fake) Get(_ context.Context, u *url.URL, h http.Header) (transport.Reply, error) {
	return f.call("GET", u, h, nil)
}
func (f fake) Post(_ context.Context, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
	return f.call("POST", u, h, b)
}
func reply(body string) transport.Reply {
	return transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json;charset=UTF-8"}}, Body: []byte(body)}
}
func TestSearchAndHoldings(t *testing.T) {
	calls := 0
	p := &Provider{client: fake{func(method string, u *url.URL, h http.Header, b []byte) (transport.Reply, error) {
		calls++
		if !allowed(u) || h.Get("Appid") != appID || h.Get("Cookie") != "" || h.Get("Authorization-Token") != "" {
			t.Fatal("unexpected destination or credential")
		}
		if method == "POST" {
			var q map[string]any
			if json.Unmarshal(b, &q) != nil || q["accountId"] != nil || q["keyword1"] != "测试" || q["pageIndex"] != float64(calls) {
				t.Fatalf("bad search body: %s", b)
			}
			return reply(`{"result":true,"code":200,"data":{"list":[{"id":"` + syntheticID + `","title":"测试书","callNo":"TEST/1"}],"totalCount":2}}`), nil
		}
		if u.Path != detailPath || u.Query().Get("id") != syntheticID {
			t.Fatal(u)
		}
		return reply(`{"result":true,"code":200,"data":{"instanceId":"` + syntheticID + `","title":"测试书","holdingItemVOList":[{"libraryName":"测试馆","locationName":"二层","bookStatus":"可外借","borrowed":true,"callNo":"TEST/1","shelfDescribe":"测试架","shelfRowCode":"002","shelfColumnCode":"03"}]}}`), nil
	}}}
	r, err := p.List(context.Background(), contracts.LibraryCatalogSearch, contracts.ListInput{Limit: 1, Query: "测试"})
	if err != nil || len(r.Data.Items) != 1 || r.Meta.NextCursor == nil {
		t.Fatalf("search: %+v %v", r, err)
	}
	_, err = p.List(context.Background(), contracts.LibraryCatalogSearch, contracts.ListInput{Limit: 1, Query: "测试", Cursor: *r.Meta.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	r, err = p.List(context.Background(), contracts.LibraryCatalogGet, contracts.ListInput{ItemID: syntheticID})
	if err != nil || !strings.Contains(r.Data.Items[0].Content.Text, "源站已借出标志：true") || !strings.Contains(r.Data.Items[0].Content.Text, "二层") {
		t.Fatalf("holdings: %+v %v", r, err)
	}
}
func TestFailClosed(t *testing.T) {
	p := &Provider{client: fake{func(string, *url.URL, http.Header, []byte) (transport.Reply, error) {
		return reply(`{"result":true,"code":200,"data":{"list":[],"totalCount":1}}`), nil
	}}}
	if _, e := p.List(context.Background(), contracts.LibraryCatalogSearch, contracts.ListInput{Limit: 5, Query: "测试"}); e == nil {
		t.Fatal("inconsistent empty search accepted")
	}
	for _, in := range []contracts.ListInput{{ItemID: "https://other.invalid/"}, {ItemID: syntheticID, Query: "wrong"}, {ItemID: syntheticID, RoomFeatures: map[string][]string{"x": {"y"}}}} {
		if _, e := p.List(context.Background(), contracts.LibraryCatalogGet, in); e == nil {
			t.Fatal("unexpected input accepted")
		}
	}
	for _, raw := range []string{"https://" + host + "/opac/record/itemRecord", "https://" + host + detailPath + "?id=" + syntheticID + "&accountId=other", "http://" + host + searchPath, "https://" + host + searchPath + "#fragment"} {
		u, _ := url.Parse(raw)
		if allowed(u) {
			t.Fatal("unsafe target accepted", raw)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := p.List(ctx, contracts.LibraryCatalogSearch, contracts.ListInput{Limit: 1, Query: "测试"}); e == nil {
		t.Fatal("cancellation ignored")
	}
}
