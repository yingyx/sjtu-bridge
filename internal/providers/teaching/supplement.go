package teaching

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/providers/paging"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
	"github.com/yingyx/sjtu-bridge/internal/transport"
	"golang.org/x/net/html"
)

func (s *Service) readSupplement(ctx context.Context, secret []byte, account string, q contracts.CampusQuery, next string) (domain.CampusPage, error) {
	if q.AccountRef != account || !contracts.AcademicQueryValid(contracts.TimetableSupplementCapability, q) || len(next) > 128 {
		return domain.CampusPage{}, contracts.Fail("INVALID_ARGUMENT", "Expected an own-account supplementary timetable query")
	}
	session, e := s.Session.Login(ctx, secret)
	if e != nil {
		return domain.CampusPage{}, e
	}
	parts := strings.Split(q.ResourceRef, ":")
	year, xqm := parts[2], map[string]string{"1": "3", "2": "12", "3": "16"}[parts[3]]
	form := url.Values{"xnm": {year}, "xqm": {xqm}, "kzlx": {"ck"}, "xsdm": {""}}
	r, e := session.Post(ctx, endpoint, "application/x-www-form-urlencoded", []byte(form.Encode()))
	if e != nil {
		return domain.CampusPage{}, e
	}
	rows, actual, e := parseSupplement(r, q.ResourceRef, year, xqm)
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
	rules, _ := contracts.AcademicRules(contracts.TimetableSupplementCapability)
	return domain.CampusPage{AccountRef: actual, Rows: selected, Next: continuation, Coverage: rules.Coverage}, nil
}

func parseSupplement(r transport.Reply, resource, year, xqm string) ([]contracts.CampusRecord, string, error) {
	fail := func() ([]contracts.CampusRecord, string, error) {
		return nil, "", contracts.Fail("UPSTREAM_CHANGED", "Teaching supplementary timetable structure changed")
	}
	if r.Status >= 300 && r.Status < 400 {
		return nil, "", contracts.Fail("AUTH_REQUIRED", "Teaching session needs authentication")
	}
	if e := transport.Status(r.Status); e != nil {
		return nil, "", e
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" || len(r.Body) > 2<<20 || !utf8.Valid(r.Body) {
		return fail()
	}
	var data struct {
		Student *struct {
			ID       string `json:"XH"`
			Year     string `json:"XNM"`
			Term     string `json:"XQM"`
			YearName string `json:"XNMC"`
			TermName string `json:"XQMMC"`
		} `json:"xsxx"`
		Practice   []map[string]json.RawMessage `json:"sjkList"`
		Activities []map[string]json.RawMessage `json:"jxhjkcList"`
	}
	if strictjson.Decode(r.Body, &data) != nil || data.Student == nil || !student.MatchString(data.Student.ID) || data.Student.Year != year || data.Student.Term != xqm || data.Practice == nil || data.Activities == nil || len(data.Practice)+len(data.Activities) > 500 {
		return fail()
	}
	termName := resource
	if data.Student.YearName != "" && data.Student.TermName != "" {
		termName = data.Student.YearName + " " + data.Student.TermName
	}
	if !safe(termName) {
		return fail()
	}
	rows := []contracts.CampusRecord{}
	seen := map[string]bool{}
	add := func(kind, raw string) bool {
		text, ok := schedulePlainText(raw)
		if !ok {
			return false
		}
		titles := map[string]string{"practice": "实践课程安排", "other": "其他课程安排", "teaching_activity": "教学环节安排"}
		row := contracts.CampusRecord{ResourceRef: resource, Title: titles[kind], Academic: &contracts.AcademicRecord{Kind: kind, TermID: resource, TermName: termName, ScheduleText: text}}
		b, _ := json.Marshal(row)
		sum := sha256.Sum256(b)
		row.Ref = "teaching:supplement:" + hex.EncodeToString(sum[:])
		if seen[row.Ref] {
			return false
		}
		seen[row.Ref] = true
		rows = append(rows, row)
		return true
	}
	for _, entry := range data.Practice {
		flag := string(bytes.TrimSpace(entry["sfsjk"]))
		kind, key := "other", "qtkcgs"
		if flag == "1" || flag == `"1"` {
			kind, key = "practice", "sjkcgs"
		} else if flag != "0" && flag != `"0"` {
			return fail()
		}
		var raw string
		if json.Unmarshal(entry[key], &raw) != nil || !add(kind, raw) {
			return fail()
		}
	}
	for _, entry := range data.Activities {
		var raw string
		if json.Unmarshal(entry["jxhjkcgs"], &raw) != nil || !add("teaching_activity", raw) {
			return fail()
		}
	}
	return rows, "teaching:student:" + data.Student.ID, nil
}

func schedulePlainText(raw string) (string, bool) {
	if len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", false
	}
	doc, e := html.Parse(strings.NewReader(raw))
	if e != nil {
		return "", false
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "iframe", "object", "noscript":
				return
			case "br", "p", "div", "li", "tr":
				b.WriteByte(' ')
			}
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	text := strings.Join(strings.Fields(b.String()), " ")
	return text, text != "" && safe(text)
}
