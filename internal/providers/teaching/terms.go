package teaching

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/providers/paging"
	"github.com/yingyx/sjtu-bridge/internal/transport"
	"golang.org/x/net/html"
)

const timetableIndex = "https://i.sjtu.edu.cn/kbcx/xskbcx_cxXskbcxIndex.html?gnmkdm=N2151"

var yearOption = regexp.MustCompile(`^20[0-9]{2}$`)
var historicalYearOption = regexp.MustCompile(`^19[0-9]{2}$`)

type termOption struct {
	value, label string
	selected     bool
}

func termIndexAllowed(u *url.URL) bool {
	return transport.ExactHTTPS(u, Host) && u.String() == timetableIndex
}
func (s *Service) readTerms(ctx context.Context, secret []byte, account string, q contracts.CampusQuery, next string) (domain.CampusPage, error) {
	if q.AccountRef != account || !contracts.AcademicQueryValid(contracts.TimetableTermsCapability, q) || len(next) > 128 {
		return domain.CampusPage{}, contracts.Fail("INVALID_ARGUMENT", "Expected own teaching term selectors")
	}
	session, e := s.Session.Login(ctx, secret)
	if e != nil {
		return domain.CampusPage{}, e
	}
	r, e := session.Get(ctx, timetableIndex)
	if e != nil {
		return domain.CampusPage{}, e
	}
	rows, year, xqm, e := parseTermSelectors(r)
	if e != nil {
		return domain.CampusPage{}, e
	}
	term := map[string]string{"3": "1", "12": "2", "16": "3"}[xqm]
	// A page containing selectors is not identity proof. Query the official
	// selected/default offered term through the same authenticated session.
	_, actual, e := s.fetchSession(ctx, session, "teaching:term:"+year+":"+term, year, xqm)
	if e != nil {
		return domain.CampusPage{}, e
	}
	if actual != account {
		return domain.CampusPage{}, contracts.Fail("PERMISSION_DENIED", "Teaching account changed")
	}
	selected, continuation, e := paging.Slice(rows, q.Limit, next)
	if e != nil {
		return domain.CampusPage{}, e
	}
	rules, _ := contracts.AcademicRules(contracts.TimetableTermsCapability)
	return domain.CampusPage{AccountRef: actual, Rows: selected, Next: continuation, Coverage: rules.Coverage}, nil
}
func parseTermSelectors(r transport.Reply) ([]contracts.CampusRecord, string, string, error) {
	fail := func(stage string) ([]contracts.CampusRecord, string, string, error) {
		return nil, "", "", contracts.Fail("UPSTREAM_CHANGED", "Teaching term selector structure changed (stage="+stage+")")
	}
	if r.Status >= 300 && r.Status < 400 {
		return nil, "", "", contracts.Fail("AUTH_REQUIRED", "Teaching session needs authentication")
	}
	if e := transport.Status(r.Status); e != nil {
		return nil, "", "", e
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "text/html" || len(r.Body) > 2<<20 || !utf8.Valid(r.Body) {
		return fail("page_encoding")
	}
	doc, e := html.Parse(bytes.NewReader(r.Body))
	if e != nil {
		return fail("page_html")
	}
	selectors := map[string][]termOption{}
	counts := map[string]int{}
	attr := func(n *html.Node, key string) (string, bool) {
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val, true
			}
		}
		return "", false
	}
	var label func(*html.Node) string
	label = func(n *html.Node) string {
		if n.Type == html.TextNode {
			return n.Data
		}
		var b strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			b.WriteString(label(c))
		}
		return b.String()
	}
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "select" {
			id, _ := attr(n, "id")
			if id == "xnm" || id == "xqm" {
				counts[id]++
				options := []termOption{}
				var walk func(*html.Node, bool)
				walk = func(n *html.Node, disabled bool) {
					_, ownDisabled := attr(n, "disabled")
					disabled = disabled || ownDisabled
					if n.Type == html.ElementNode && n.Data == "option" && !disabled {
						value, _ := attr(n, "value")
						_, selected := attr(n, "selected")
						if value != "" {
							// The portal also offers historical 19xx years. Keep the
							// capability's existing 20xx resource boundary rather than
							// rejecting the current selector or widening old grants.
							if id != "xnm" || !historicalYearOption.MatchString(value) {
								options = append(options, termOption{value, strings.TrimSpace(label(n)), selected})
							}
						}
					}
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						walk(c, disabled)
					}
				}
				walk(n, false)
				selectors[id] = options
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(doc)
	if counts["xnm"] != 1 || counts["xqm"] != 1 || len(selectors["xnm"]) < 1 || len(selectors["xnm"]) > 50 || len(selectors["xqm"]) < 1 || len(selectors["xqm"]) > 3 {
		return fail("selector_cardinality")
	}
	for id, opts := range selectors {
		seen := map[string]bool{}
		selected := 0
		for _, opt := range opts {
			if opt.label == "" || !safe(opt.label) || seen[opt.value] || (id == "xnm" && !yearOption.MatchString(opt.value)) || (id == "xqm" && opt.value != "3" && opt.value != "12" && opt.value != "16") {
				return fail("option_value_or_label")
			}
			seen[opt.value] = true
			if opt.selected {
				selected++
			}
		}
		if selected > 1 {
			return fail("multiple_selected")
		}
	}
	year, xqm := selectors["xnm"][0].value, selectors["xqm"][0].value
	for _, opt := range selectors["xnm"] {
		if opt.selected {
			year = opt.value
		}
	}
	for _, opt := range selectors["xqm"] {
		if opt.selected {
			xqm = opt.value
		}
	}
	rows := []contracts.CampusRecord{}
	for _, y := range selectors["xnm"] {
		for _, term := range selectors["xqm"] {
			name := y.label + " " + term.label
			if !safe(name) {
				return fail("combined_label")
			}
			ref := "teaching:term:" + y.value + ":" + map[string]string{"3": "1", "12": "2", "16": "3"}[term.value]
			row := contracts.CampusRecord{ResourceRef: "teaching:self", Title: name, Academic: &contracts.AcademicRecord{Kind: "term", TermID: ref, TermName: name}}
			b, _ := json.Marshal(row)
			sum := sha256.Sum256(b)
			row.Ref = "teaching:term-option:" + hex.EncodeToString(sum[:])
			rows = append(rows, row)
		}
	}
	return rows, year, xqm, nil
}
