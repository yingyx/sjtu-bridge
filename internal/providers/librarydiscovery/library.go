// Package librarydiscovery reads the official anonymous 带你找书 catalogue.
package librarydiscovery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	ps "github.com/yingyx/sjtu-bridge/internal/providers/publicsource"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const host = "dainizhaoshu.lib.sjtu.edu.cn"
const searchPath = "/opac/instance/getInstanceList"
const detailPath = "/opac/instance/getInstanceDetail"
const appID = "638d13d3-292c-452d-95f7-6919de5aea9c" // Public web application identifier, not a user credential.
var bookID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type Fetcher interface {
	Get(context.Context, *url.URL, http.Header) (transport.Reply, error)
	Post(context.Context, *url.URL, http.Header, []byte) (transport.Reply, error)
}
type Provider struct {
	client Fetcher
	close  func()
}

func allowed(u *url.URL) bool {
	if !transport.ExactHTTPS(u, host) {
		return false
	}
	if u.Path == searchPath {
		return u.RawQuery == "" && !u.ForceQuery
	}
	return u.Path == detailPath && bookID.MatchString(u.Query().Get("id")) && len(u.Query()) == 1 && u.RawQuery == url.Values{"id": {u.Query().Get("id")}}.Encode()
}
func New() *Provider {
	c := transport.NewSecure(host, allowed)
	return &Provider{client: c, close: c.Close}
}
func (p *Provider) Close() {
	if p.close != nil {
		p.close()
	}
}

type book struct {
	ID         string     `json:"id"`
	InstanceID string     `json:"instanceId"`
	Title      string     `json:"title"`
	Author     string     `json:"author"`
	ISBN       string     `json:"isbn"`
	Publisher  string     `json:"publisher"`
	Pubdate    string     `json:"pubdate"`
	CallNo     string     `json:"callNo"`
	Holdings   *[]holding `json:"holdingItemVOList"`
}
type holding struct {
	Barcode            string `json:"barcode"`
	LibraryName        string `json:"libraryName"`
	LocationName       string `json:"locationName"`
	BookStatus         string `json:"bookStatus"`
	Borrowed           *bool  `json:"borrowed"`
	CallNo             string `json:"callNo"`
	ShelfDescribe      string `json:"shelfDescribe"`
	ShelfRowCode       string `json:"shelfRowCode"`
	ShelfColumnCode    string `json:"shelfColumnCode"`
	ShelfBookshelfCode string `json:"shelfBookshelfCode"`
}

func item(b book) (contracts.Item, error) {
	id := b.ID
	if id == "" {
		id = b.InstanceID
	}
	if !bookID.MatchString(id) || b.Title == "" || len(b.Title) > 2048 {
		return contracts.Item{}, ps.Changed()
	}
	fields := []contracts.PublicField{}
	for _, v := range []struct{ k, l, v string }{{"author", "作者", b.Author}, {"isbn", "ISBN", b.ISBN}, {"publisher", "出版社", b.Publisher}, {"publication_year", "出版年", b.Pubdate}, {"call_number", "索书号", b.CallNo}} {
		if len(v.v) > 2048 {
			return contracts.Item{}, ps.Changed()
		}
		if v.v != "" {
			fields = append(fields, ps.Field(v.k, v.l, v.v))
		}
	}
	return contracts.Item{Provider: "librarydiscovery", SourceID: id, Title: b.Title, URL: "https://" + host + "/opac-mobile/#/book_detail?id=" + id, Fields: fields}, nil
}
func (p *Provider) List(ctx context.Context, id string, in contracts.ListInput) (contracts.Response, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Response{}, err
	}
	clean := in
	clean.Limit = 0
	clean.Cursor = ""
	clean.Query = ""
	clean.ItemID = ""
	if !reflect.DeepEqual(clean, contracts.ListInput{}) {
		return contracts.Response{}, ps.Invalid()
	}
	if id == contracts.LibraryCatalogGet {
		return p.get(ctx, in)
	}
	if id != contracts.LibraryCatalogSearch {
		return contracts.Response{}, contracts.Fail("UNSUPPORTED", "Unknown library query")
	}
	q := strings.TrimSpace(in.Query)
	if q == "" || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 128 || in.ItemID != "" {
		return contracts.Response{}, ps.Invalid()
	}
	c, err := ps.Start(in, id, q, 100)
	if err != nil {
		return contracts.Response{}, err
	}
	// This endpoint only performs search. No accountId, user token, search-history,
	// browse-record, route-record, or analytics requests are sent.
	body, _ := json.Marshal(map[string]any{"searchType": "simple", "wordType1": "any", "keyword1": q, "pageIndex": c.Page, "pageCounts": in.Limit, "searchSorts": []map[string]string{{"sortField": "_score", "sortOrder": "desc"}}, "searchFilters": map[string][]string{"author": {}, "publisher": {}, "pubdate": {}, "library": {}, "language": {}, "doctype": {}}})
	u, _ := url.Parse("https://" + host + searchPath)
	reply, err := p.client.Post(ctx, u, http.Header{"Content-Type": {"application/json"}, "Appid": {appID}}, body)
	if err != nil {
		return contracts.Response{}, err
	}
	if err = ps.Check(reply, "application/json", 2<<20); err != nil {
		return contracts.Response{}, err
	}
	var raw struct {
		Result bool `json:"result"`
		Code   int  `json:"code"`
		Data   *struct {
			List  *[]book `json:"list"`
			Total *int    `json:"totalCount"`
		} `json:"data"`
	}
	if ps.Decode(reply.Body, &raw) != nil || !raw.Result || raw.Code != 200 || raw.Data == nil || raw.Data.List == nil || raw.Data.Total == nil || *raw.Data.Total < 0 || len(*raw.Data.List) > in.Limit {
		return contracts.Response{}, ps.Changed()
	}
	items := []contracts.Item{}
	seen := map[string]bool{}
	for _, b := range *raw.Data.List {
		v, e := item(b)
		if e != nil || seen[v.SourceID] {
			return contracts.Response{}, ps.Changed()
		}
		seen[v.SourceID] = true
		items = append(items, v)
	}
	if len(items) == 0 && *raw.Data.Total > (c.Page-1)*in.Limit {
		return contracts.Response{}, ps.Changed()
	}
	r := ps.Response("librarydiscovery", "https://"+host+"/opac-mobile/#/simple_search", "官方馆藏任意字段检索；源站 totalCount 可能有结果窗口上限，不代表全库精确总量。", items)
	if *raw.Data.Total > c.Page*in.Limit {
		r.Meta.Completeness = "partial"
		if c.Page < 100 {
			c.Page++
			c.Digest = ps.Digest(items)
			r.Meta.HasMore = true
			v := c.String()
			r.Meta.NextCursor = &v
		} else {
			r.Warnings = append(r.Warnings, contracts.Warning{Code: "PAGE_LIMIT", Message: "已达100页查询上限；请缩小检索词"})
		}
	}
	return r, nil
}
func (p *Provider) get(ctx context.Context, in contracts.ListInput) (contracts.Response, error) {
	if !bookID.MatchString(in.ItemID) || in.Query != "" || in.Cursor != "" {
		return contracts.Response{}, ps.Invalid()
	}
	u, _ := url.Parse("https://" + host + detailPath + "?" + url.Values{"id": {in.ItemID}}.Encode())
	reply, err := p.client.Get(ctx, u, http.Header{"Appid": {appID}})
	if err != nil {
		return contracts.Response{}, err
	}
	if err = ps.Check(reply, "application/json", 2<<20); err != nil {
		return contracts.Response{}, err
	}
	var raw struct {
		Result bool  `json:"result"`
		Code   int   `json:"code"`
		Data   *book `json:"data"`
	}
	if ps.Decode(reply.Body, &raw) != nil || !raw.Result || raw.Code != 200 || raw.Data == nil || raw.Data.InstanceID != in.ItemID || raw.Data.Holdings == nil || len(*raw.Data.Holdings) > 500 {
		return contracts.Response{}, ps.Changed()
	}
	v, err := item(*raw.Data)
	if err != nil {
		return contracts.Response{}, err
	}
	lines := []string{}
	for i, h := range *raw.Data.Holdings {
		fields := []struct{ k, l, v string }{{"library", "馆藏地", h.LibraryName}, {"location", "所在区域", h.LocationName}, {"status", "源站状态", h.BookStatus}, {"call_number", "索书号", h.CallNo}, {"shelf", "在架位置", h.ShelfDescribe}, {"row", "排", h.ShelfRowCode}, {"column", "列", h.ShelfColumnCode}, {"shelf_code", "书架代码", h.ShelfBookshelfCode}}
		if h.Borrowed != nil {
			fields = append(fields, struct{ k, l, v string }{"borrowed", "源站已借出标志", strconv.FormatBool(*h.Borrowed)})
		}
		for _, f := range fields {
			if len(f.v) > 2048 {
				return contracts.Response{}, ps.Changed()
			}
			if f.v != "" {
				lines = append(lines, "馆藏 "+strconv.Itoa(i+1)+" "+f.l+"："+f.v)
			}
		}
	}
	text, truncated := ps.Bounded(strings.Join(lines, "\n"), 48<<10)
	v.Fields = append(v.Fields, ps.Field("holding_count", "源站馆藏册数", strconv.Itoa(len(*raw.Data.Holdings))))
	v.Content = &contracts.PublicContent{Text: text, Links: []contracts.PublicLink{}, Truncated: truncated}
	r := ps.Response("librarydiscovery", v.URL, "指定书目与源站馆藏册记录；空馆藏列表不推断无书或不可借，borrowed=false不推断可借。", []contracts.Item{v})
	if truncated {
		r.Meta.Completeness = "partial"
		r.Warnings = append(r.Warnings, contracts.Warning{Code: "CONTENT_TRUNCATED", Message: "馆藏文本超过48KiB，已截断"})
	}
	return r, nil
}
