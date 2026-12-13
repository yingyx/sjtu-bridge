// Package shuttle reads the current public transport guide. Timetable images
// remain source references: the provider never guesses departure times or OCRs.
package shuttle

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	"github.com/yingyx/sjtu-bridge/contracts"
	ps "github.com/yingyx/sjtu-bridge/internal/providers/publicsource"
	"github.com/yingyx/sjtu-bridge/internal/transport"
	"golang.org/x/net/html"
)

const sourceURL = "https://houqin.sjtu.edu.cn/web/fwdh/jtzn"

var imagePath = regexp.MustCompile(`^/web/static/images/user//[0-9]{1,12}/[0-9]{8}/[0-9]{1,24}\.(?:jpg|png)$`)
var effectiveDate = regexp.MustCompile(`([0-9]{4})年([0-9]{1,2})月([0-9]{1,2})日.*(?:执行|实施|起)`)
var routeHeading = regexp.MustCompile(`^[一二三四五六七八九十]+、`)

type Fetcher interface {
	Post(context.Context, *url.URL, http.Header, []byte) (transport.Reply, error)
}
type Provider struct {
	client Fetcher
	close  func()
}

func allowed(u *url.URL) bool {
	return transport.ExactHTTPS(u, "houqin.sjtu.edu.cn") && u.String() == sourceURL
}
func New() *Provider {
	c := transport.NewSecure("houqin.sjtu.edu.cn", allowed)
	return &Provider{client: c, close: c.Close}
}
func (p *Provider) Close() {
	if p.close != nil {
		p.close()
	}
}
func (p *Provider) List(ctx context.Context, id string, in contracts.ListInput) (contracts.Response, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Response{}, err
	}
	clean := in
	clean.Limit = 0
	clean.Cursor = ""
	clean.ItemID = ""
	if !reflect.DeepEqual(clean, contracts.ListInput{}) {
		return contracts.Response{}, ps.Invalid()
	}
	if id != contracts.ShuttleRoutes && id != contracts.ShuttleGet {
		return contracts.Response{}, contracts.Fail("UNSUPPORTED", "Unknown shuttle query")
	}
	if id == contracts.ShuttleRoutes && in.ItemID != "" || id == contracts.ShuttleGet && (in.ItemID == "" || in.Cursor != "") {
		return contracts.Response{}, ps.Invalid()
	}
	var c ps.Cursor
	var err error
	if id == contracts.ShuttleRoutes {
		c, err = ps.Start(in, id, "", 1)
		if err != nil {
			return contracts.Response{}, err
		}
	}
	u, _ := url.Parse(sourceURL)
	// Official loadGywm calls this fixed endpoint with an empty form to retrieve
	// newsContent/newsAttach. No reservation, payment or other endpoint is used.
	reply, err := p.client.Post(ctx, u, http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, []byte{})
	if err != nil {
		return contracts.Response{}, err
	}
	if err = ps.Check(reply, "application/json", 2<<20); err != nil {
		return contracts.Response{}, err
	}
	var raw struct {
		Code int `json:"code"`
		Data *struct {
			Title     string `json:"newsTitle"`
			Content   string `json:"newsContent"`
			Mode      string `json:"releaseMode"`
			View      string `json:"viewTypeName"`
			Published string `json:"releaseDate"`
		} `json:"data"`
	}
	if ps.Decode(reply.Body, &raw) != nil || raw.Code != 200 || raw.Data == nil || raw.Data.Title != "班车查询" || raw.Data.Mode != "以内容形式发布" || raw.Data.View != "公开查看" {
		return contracts.Response{}, ps.Changed()
	}
	items, err := parse(raw.Data.Content)
	if err != nil {
		return contracts.Response{}, err
	}
	r := ps.Response("shuttle", sourceURL, "后勤当前发布的线路运行规则与时刻表图片；发车时刻仍为图片，结构化时刻尚未接入，不保证当日或假期实际运行。", items)
	r.Meta.Completeness = "partial"
	r.Warnings = append(r.Warnings, contracts.Warning{Code: "TIMETABLE_IMAGE_ONLY", Message: "源站发车时刻以图片发布；结果提供当前图片来源和文字运行条件，不能作为结构化时刻或实时运行保证"})
	if id == contracts.ShuttleGet {
		for _, v := range items {
			if v.SourceID == in.ItemID {
				r.Data.Items = []contracts.Item{v}
				return r, nil
			}
		}
		return contracts.Response{}, ps.Invalid()
	}
	digest := ps.Digest(items)
	if c.Offset > len(items) {
		return contracts.Response{}, ps.Invalid()
	}
	if in.Cursor != "" && c.Digest != digest {
		return contracts.Response{}, contracts.Fail("STALE_CURSOR", "Transport guide changed; restart the query")
	}
	c.Digest = digest
	r = ps.Finish(r, c, items, false)
	r.Meta.Completeness = "partial"
	return r, nil
}
func parse(raw string) ([]contracts.Item, error) {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return nil, ps.Changed()
	}
	paragraphs := ps.Nodes(doc, func(n *html.Node) bool { return n.Data == "p" })
	items := []contracts.Item{}
	current := -1
	global := false
	common := []string{}
	seen := map[string]bool{}
	for _, n := range paragraphs {
		text := ps.Text(n)
		route, title := "", ""
		compact := strings.ReplaceAll(text, " ", "")
		switch compact {
		case "一、闵行---徐汇":
			route, title = "minhang-xuhui", "闵行—徐汇通勤班车"
		case "二、闵行---张江":
			route, title = "minhang-zhangjiang", "闵行—张江通勤班车"
		case "一、闵行校区":
			route, title = "minhang-campus", "闵行校区校园巴士"
		case "二、闵行校区---北校区":
			route, title = "minhang-north-campus", "闵行—北校区校园巴士"
		case "投诉与建设":
			global = true
			current = -1
		}
		if route != "" {
			if seen[route] {
				return nil, ps.Changed()
			}
			seen[route] = true
			items = append(items, contracts.Item{Provider: "shuttle", SourceID: route, Title: title, URL: sourceURL, Fields: []contracts.PublicField{ps.Field("timetable_format", "时刻发布格式", "official_image"), ps.Field("direction_coverage", "方向覆盖", "请核对本线路官方图片，未推断方向或班次")}, Content: &contracts.PublicContent{Text: "", Links: []contracts.PublicLink{}}})
			current = len(items) - 1
			continue
		}
		if routeHeading.MatchString(compact) {
			return nil, ps.Changed()
		}
		if global {
			if text != "" {
				common = append(common, text)
			}
			continue
		}
		if current < 0 || compact == "校园巴士" {
			continue
		}
		v := &items[current]
		if text != "" {
			v.Content.Text += text + "\n"
			if m := effectiveDate.FindStringSubmatch(text); m != nil {
				v.Fields = append(v.Fields, ps.Field("effective_from_source", "源站生效日期", m[1]+"-"+m[2]+"-"+m[3]))
			}
		}
		for _, img := range ps.Nodes(n, func(n *html.Node) bool { return n.Data == "img" }) {
			path := ps.Attr(img, "src")
			if !imagePath.MatchString(path) {
				return nil, ps.Changed()
			}
			if len(v.Content.Links) >= 12 {
				return nil, ps.Changed()
			}
			v.Content.Links = append(v.Content.Links, contracts.PublicLink{Title: v.Title + "官方时刻图片", URL: "https://houqin.sjtu.edu.cn" + path, Kind: "timetable_image"})
		}
	}
	if len(items) != 4 {
		return nil, ps.Changed()
	}
	for i := range items {
		v := &items[i]
		if len(v.Content.Links) == 0 {
			return nil, ps.Changed()
		}
		if len(common) > 0 {
			v.Content.Text += "共同说明\n" + strings.Join(common, "\n")
		}
		v.Content.Text = strings.TrimSpace(v.Content.Text)
		if len(v.Content.Text) > 16<<10 {
			return nil, ps.Changed()
		}
	}
	return items, nil
}
