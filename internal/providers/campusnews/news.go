// Package campusnews reads reviewed public article archives and the official
// teaching full-text search API. Callers cannot supply a URL or HTTP header.
package campusnews

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	ps "github.com/yingyx/sjtu-bridge/internal/providers/publicsource"
	"github.com/yingyx/sjtu-bridge/internal/transport"
	"golang.org/x/net/html"
)

const searchPath = "/aop_component//webber/search/search/search/queryPage"
const owner = "1707467176" // Public site identifier from the official search widget.
var newsArticle = regexp.MustCompile(`^/jdyw/([0-9]{8})/([1-9][0-9]{0,11})\.html$`)
var announcementArticle = regexp.MustCompile(`^/tg/([0-9]{8})/([1-9][0-9]{0,11})\.html$`)
var teachingArticle = regexp.MustCompile(`^/info/([1-9][0-9]{0,5})/([1-9][0-9]{0,9})\.htm$`)
var archivePage = regexp.MustCompile(`^/(?:jdyw|tg)/index(?:_([1-9][0-9]{0,3}))?\.html$`)
var totalPages = regexp.MustCompile(`totalPage\s*:\s*([1-9][0-9]{0,4})`)
var itemID = regexp.MustCompile(`^[0-9]{8}/[1-9][0-9]{0,11}$`)
var teachingID = regexp.MustCompile(`^[1-9][0-9]{0,5}/[1-9][0-9]{0,9}$`)
var dates = regexp.MustCompile(`[0-9]{4}[-.年][0-9]{1,2}[-.月][0-9]{1,2}日?`)

type Fetcher interface {
	Get(context.Context, *url.URL, http.Header) (transport.Reply, error)
	Post(context.Context, *url.URL, http.Header, []byte) (transport.Reply, error)
}
type Provider struct {
	clients map[string]Fetcher
	close   []func()
}

func allowed(u *url.URL) bool {
	if u == nil || u.RawQuery != "" || u.ForceQuery {
		return false
	}
	switch u.Hostname() {
	case "www.jwc.sjtu.edu.cn":
		return transport.ExactHTTPS(u, "www.jwc.sjtu.edu.cn") && (teachingArticle.MatchString(u.Path) || u.Path == searchPath)
	case "news.sjtu.edu.cn":
		if !transport.ExactHTTPS(u, "news.sjtu.edu.cn") {
			return false
		}
		return newsArticle.MatchString(u.Path) || validArchive(u.Path, "jdyw")
	case "www.sjtu.edu.cn":
		if !transport.ExactHTTPS(u, "www.sjtu.edu.cn") {
			return false
		}
		return announcementArticle.MatchString(u.Path) || validArchive(u.Path, "tg")
	}
	return false
}
func validArchive(path, kind string) bool {
	m := archivePage.FindStringSubmatch(path)
	if m == nil || !strings.HasPrefix(path, "/"+kind+"/") {
		return false
	}
	if m[1] == "" {
		return true
	}
	n, _ := strconv.Atoi(m[1])
	return n >= 2 && n <= 100
}
func New() *Provider {
	p := &Provider{clients: map[string]Fetcher{}}
	for _, host := range []string{"www.jwc.sjtu.edu.cn", "news.sjtu.edu.cn", "www.sjtu.edu.cn"} {
		c := transport.NewSecure(host, allowed)
		p.clients[host] = c
		p.close = append(p.close, c.Close)
	}
	return p
}
func (p *Provider) Close() {
	for _, f := range p.close {
		f()
	}
}
func (p *Provider) get(ctx context.Context, raw string) ([]byte, error) {
	u, _ := url.Parse(raw)
	if !allowed(u) {
		return nil, ps.Invalid()
	}
	r, err := p.clients[u.Hostname()].Get(ctx, u, nil)
	if err != nil {
		return nil, err
	}
	if err = ps.Check(r, "text/html", 3<<20); err != nil {
		return nil, err
	}
	return r.Body, nil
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
	switch id {
	case contracts.TeachingNoticesFulltext:
		return p.search(ctx, in)
	case contracts.TeachingNoticesGet, contracts.CampusNewsGet, contracts.CampusAnnouncementsGet:
		return p.article(ctx, id, in)
	case contracts.CampusNewsArchive, contracts.CampusAnnouncementsList:
		return p.archive(ctx, id, in)
	}
	return contracts.Response{}, contracts.Fail("UNSUPPORTED", "Unknown public article query")
}
func published(s string) *string {
	m := dates.FindString(s)
	for _, layout := range []string{"2006-01-02", "2006.01.02", "2006年01月02日", "2006年1月2日"} {
		if d, err := time.Parse(layout, m); err == nil {
			v := d.Format("2006-01-02")
			return &v
		}
	}
	return nil
}
func (p *Provider) article(ctx context.Context, id string, in contracts.ListInput) (contracts.Response, error) {
	if in.Query != "" || in.Cursor != "" {
		return contracts.Response{}, ps.Invalid()
	}
	host, kind := "news.sjtu.edu.cn", "jdyw"
	if id == contracts.CampusAnnouncementsGet {
		host, kind = "www.sjtu.edu.cn", "tg"
	}
	path := "/" + kind + "/" + in.ItemID + ".html"
	if id == contracts.TeachingNoticesGet {
		if !teachingID.MatchString(in.ItemID) {
			return contracts.Response{}, ps.Invalid()
		}
		host = "www.jwc.sjtu.edu.cn"
		path = "/info/" + in.ItemID + ".htm"
	} else if !itemID.MatchString(in.ItemID) {
		return contracts.Response{}, ps.Invalid()
	}
	raw := "https://" + host + path
	b, err := p.get(ctx, raw)
	if err != nil {
		return contracts.Response{}, err
	}
	doc, err := html.Parse(bytes.NewReader(b))
	if err != nil {
		return contracts.Response{}, ps.Changed()
	}
	titleClass, bodyClass := "Article-title", "Article_content"
	if id == contracts.TeachingNoticesGet {
		titleClass, bodyClass = "content-title", "v_news_content"
	}
	titles := ps.Nodes(doc, func(n *html.Node) bool { return ps.Class(n, titleClass) })
	bodies := ps.Nodes(doc, func(n *html.Node) bool { return ps.Class(n, bodyClass) })
	if len(titles) != 1 || len(bodies) != 1 {
		return contracts.Response{}, ps.Changed()
	}
	titleNode := titles[0]
	heads := ps.Nodes(titleNode, func(n *html.Node) bool { return n.Data == "h2" || n.Data == "h3" })
	title := ""
	if len(heads) > 0 {
		title = ps.Text(heads[0])
	} else {
		for n := titleNode.FirstChild; n != nil; n = n.NextSibling {
			if n.Type == html.TextNode {
				title += n.Data
			}
		}
		title = strings.TrimSpace(title)
	}
	if title == "" || len(title) > 2048 {
		return contracts.Response{}, ps.Changed()
	}
	u, _ := url.Parse(raw)
	content := ps.Content(bodies[0], u)
	if content.Text == "" && len(content.Links) == 0 {
		return contracts.Response{}, ps.Changed()
	}
	v := contracts.Item{Provider: "campusnews", SourceID: in.ItemID, Title: title, URL: raw, Content: content, PublishedDate: published(ps.Text(titles[0]))}
	if v.PublishedDate == nil {
		dateNodes := ps.Nodes(doc, func(n *html.Node) bool { return ps.Attr(n, "id") == "ivs_date" })
		if len(dateNodes) == 1 {
			v.PublishedDate = published(ps.Text(dateNodes[0]))
		}
	}
	r := ps.Response("campusnews", raw, "指定官方公开文章正文；链接仅供来源核对，不读取附件或关联页面。", []contracts.Item{v})
	if content.Truncated {
		r.Meta.Completeness = "partial"
		r.Warnings = append(r.Warnings, contracts.Warning{Code: "CONTENT_TRUNCATED", Message: "正文或公开链接超过预算，已截断"})
	}
	return r, nil
}
func (p *Provider) archive(ctx context.Context, id string, in contracts.ListInput) (contracts.Response, error) {
	if in.ItemID != "" || !utf8.ValidString(in.Query) || utf8.RuneCountInString(in.Query) > 128 {
		return contracts.Response{}, ps.Invalid()
	}
	c, err := ps.Start(in, id, in.Query, 100)
	if err != nil {
		return contracts.Response{}, err
	}
	host, kind := "news.sjtu.edu.cn", "jdyw"
	if id == contracts.CampusAnnouncementsList {
		host, kind = "www.sjtu.edu.cn", "tg"
	}
	path := "/" + kind + "/index.html"
	if c.Page > 1 {
		path = fmt.Sprintf("/%s/index_%d.html", kind, c.Page)
	}
	raw := "https://" + host + path
	b, err := p.get(ctx, raw)
	if err != nil {
		return contracts.Response{}, err
	}
	items, total, err := parseArchive(b, host, kind)
	if err != nil {
		return contracts.Response{}, err
	}
	digest := ps.Digest(items)
	if c.Offset > 0 && c.Digest != digest {
		return contracts.Response{}, contracts.Fail("STALE_CURSOR", "Archive page changed; restart the query")
	}
	filtered := []contracts.Item{}
	for _, v := range items {
		if strings.Contains(strings.ToLower(v.Title), strings.ToLower(in.Query)) {
			filtered = append(filtered, v)
		}
	}
	if c.Offset > len(filtered) {
		return contracts.Response{}, ps.Invalid()
	}
	c.Digest = digest
	r := ps.Response("campusnews", raw, "单个源站归档页；保留置顶与源站顺序。关键词只筛选当前页，空结果不表示其他页无匹配。", filtered)
	more := c.Page < total && c.Page < 100
	r = ps.Finish(r, c, filtered, more)
	if c.Page >= 100 && total > 100 {
		r.Meta.Completeness = "partial"
		r.Warnings = append(r.Warnings, contracts.Warning{Code: "PAGE_LIMIT", Message: "已达100页归档上限；官网仍有更早归档"})
	}
	return r, nil
}
func parseArchive(b []byte, host, kind string) ([]contracts.Item, int, error) {
	doc, err := html.Parse(bytes.NewReader(b))
	if err != nil {
		return nil, 0, ps.Changed()
	}
	m := totalPages.FindSubmatch(b)
	if m == nil {
		return nil, 0, ps.Changed()
	}
	total, _ := strconv.Atoi(string(m[1]))
	containers := ps.Nodes(doc, func(n *html.Node) bool {
		if kind == "jdyw" {
			return ps.Class(n, "list-card-h")
		}
		return n.Data == "ul" && ps.Class(n, "list-date")
	})
	if len(containers) != 1 {
		return nil, 0, ps.Changed()
	}
	cards := ps.Nodes(containers[0], func(n *html.Node) bool {
		if kind == "jdyw" {
			return n.Data == "a" && ps.Class(n, "card")
		}
		return n.Data == "li"
	})
	if len(cards) == 0 || len(cards) > 100 {
		return nil, 0, ps.Changed()
	}
	items := []contracts.Item{}
	seen := map[string]bool{}
	for _, card := range cards {
		a := card
		if kind != "jdyw" {
			links := ps.Nodes(card, func(n *html.Node) bool { return n.Data == "a" })
			if len(links) != 1 {
				return nil, 0, ps.Changed()
			}
			a = links[0]
		}
		path := ps.Attr(a, "href")
		match := newsArticle.FindStringSubmatch(path)
		if kind == "tg" {
			match = announcementArticle.FindStringSubmatch(path)
		}
		if match == nil || seen[path] {
			return nil, 0, ps.Changed()
		}
		seen[path] = true
		title := ps.Attr(a, "title")
		if title == "" {
			n := ps.Nodes(a, func(n *html.Node) bool { return n.Data == "p" && ps.Class(n, "dot") })
			if len(n) != 1 {
				return nil, 0, ps.Changed()
			}
			title = ps.Text(n[0])
		}
		dateNodes := ps.Nodes(card, func(n *html.Node) bool { return ps.Class(n, "time") })
		if len(dateNodes) != 1 || len(title) > 2048 || title == "" {
			return nil, 0, ps.Changed()
		}
		date := published(ps.Text(dateNodes[0]))
		if date == nil {
			return nil, 0, ps.Changed()
		}
		items = append(items, contracts.Item{Provider: "campusnews", SourceID: match[1] + "/" + match[2], Title: title, URL: "https://" + host + path, PublishedDate: date})
	}
	return items, total, nil
}
func (p *Provider) search(ctx context.Context, in contracts.ListInput) (contracts.Response, error) {
	q := strings.TrimSpace(in.Query)
	if q == "" || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 128 || in.ItemID != "" {
		return contracts.Response{}, ps.Invalid()
	}
	c, err := ps.Start(in, contracts.TeachingNoticesFulltext, q, 100)
	if err != nil {
		return contracts.Response{}, err
	}
	body, _ := json.Marshal(map[string]any{"aliasName": "article_data,open_data", "keyWord": q, "lastkeyWord": q, "searchType": "text", "searchScope": "1", "searchOperator": 1, "orderType": "date", "owner": owner, "token": "tourist", "urlPrefix": "/aop_component/", "auditing": []string{"1", "5"}, "filterTerm": map[string][]string{"wbsourceid": {"0", "6"}}, "page": map[string]int{"current": c.Page - 1, "size": in.Limit}, "lang": "i18n_zh_CN", "language": "chinese"})
	u, _ := url.Parse("https://www.jwc.sjtu.edu.cn" + searchPath)
	reply, err := p.clients[u.Hostname()].Post(ctx, u, http.Header{"Content-Type": {"application/json;charset=utf-8"}, "Authorization": {"tourist"}, "Owner": {owner}, "Appid": {"app-search"}}, body)
	if err != nil {
		return contracts.Response{}, err
	}
	if err = ps.Check(reply, "application/json", 2<<20); err != nil {
		return contracts.Response{}, err
	}
	var raw struct {
		Code string `json:"code"`
		Data *struct {
			Page *struct {
				Current *int `json:"current"`
				Size    *int `json:"size"`
				Total   *int `json:"total"`
				Records *[]struct {
					Title      string `json:"title"`
					Intro      string `json:"intro"`
					URL        string `json:"url"`
					CreateDate string `json:"createDate"`
					ColumnName string `json:"columnName"`
				} `json:"records"`
			} `json:"page"`
		} `json:"data"`
	}
	if ps.Decode(reply.Body, &raw) != nil || raw.Code != "0000" || raw.Data == nil || raw.Data.Page == nil {
		return contracts.Response{}, ps.Changed()
	}
	page := raw.Data.Page
	if page.Current == nil || *page.Current != c.Page-1 || page.Size == nil || *page.Size != in.Limit || page.Total == nil || *page.Total < 0 || page.Records == nil || len(*page.Records) > in.Limit {
		return contracts.Response{}, ps.Changed()
	}
	items := []contracts.Item{}
	for _, v := range *page.Records {
		link, err := url.Parse(v.URL)
		if err != nil {
			return contracts.Response{}, ps.Changed()
		}
		if link.Scheme == "" {
			link.Scheme = "https"
		}
		if (link.Scheme != "https" && link.Scheme != "http") || link.User != nil || link.Port() != "" || link.RawQuery != "" || link.Fragment != "" || (link.Hostname() != "jwc.sjtu.edu.cn" && link.Hostname() != "www.jwc.sjtu.edu.cn") {
			return contracts.Response{}, ps.Changed()
		}
		m := teachingArticle.FindStringSubmatch(link.Path)
		if m == nil {
			return contracts.Response{}, ps.Changed()
		}
		title := ps.Plain(v.Title)
		intro, truncated := ps.Bounded(ps.Plain(v.Intro), 4096)
		if title == "" || len(title) > 2048 || len(v.ColumnName) > 512 {
			return contracts.Response{}, ps.Changed()
		}
		items = append(items, contracts.Item{Provider: "campusnews", SourceID: m[1] + "/" + m[2], Title: title, URL: "https://www.jwc.sjtu.edu.cn" + link.Path, PublishedDate: published(v.CreateDate), Fields: []contracts.PublicField{ps.Field("column", "来源栏目", v.ColumnName)}, Content: &contracts.PublicContent{Text: intro, Links: []contracts.PublicLink{}, Truncated: truncated}})
	}
	if len(items) == 0 && *page.Total > (c.Page-1)*in.Limit {
		return contracts.Response{}, ps.Changed()
	}
	r := ps.Response("campusnews", "https://www.jwc.sjtu.edu.cn/aop_views/search/modules/resultpc/soso.html", "教务处官方全文检索，返回摘要；正文须另行请求。", items)
	if *page.Total > c.Page*in.Limit {
		r.Meta.Completeness = "partial"
		if c.Page < 100 {
			c.Page++
			c.Digest = ps.Digest(items)
			v := c.String()
			r.Meta.NextCursor = &v
			r.Meta.HasMore = true
		} else {
			r.Warnings = append(r.Warnings, contracts.Warning{Code: "PAGE_LIMIT", Message: "已达100页搜索上限；请缩小检索词"})
		}
	}
	return r, nil
}
