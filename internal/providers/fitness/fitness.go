// Package fitness reads official results from the student's own PE session.
// It does not upload exercise records, reserve examinations or derive graduation.
package fitness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"regexp"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/providers/campussession"
	"github.com/yingyx/sjtu-bridge/internal/providers/paging"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const Host = "pe.sjtu.edu.cn"
const origin = "https://" + Host
const profile = origin + "/sports/my/user"
const terms = origin + "/sports/physical/sports"
const results = origin + "/sports/physical/list"
const swimming = origin + "/sports/physical/swim"

var studentID = regexp.MustCompile(`^[A-Za-z0-9]{4,32}$`)
var numericStudentID = regexp.MustCompile(`^[0-9]{4,32}$`)

type Service struct{ Session campussession.Service }

func Allowed(u *url.URL) bool {
	if campussession.LoginAllowed(u, Host) {
		return true
	}
	if !transport.ExactHTTPS(u, Host) {
		return false
	}
	switch u.String() {
	case profile, terms, swimming:
		return true
	}
	if u.Path != "/sports/physical/list" || u.Fragment != "" {
		return false
	}
	q, e := url.ParseQuery(u.RawQuery)
	return e == nil && len(q) == 1 && len(q["id"]) == 1 && contracts.AcademicTermID("fitness:term:"+q.Get("id")) != "" && u.RawQuery == q.Encode()
}
func New() (*Service, func()) {
	p := transport.NewSecure(Host, Allowed)
	a := transport.NewSecure("jaccount.sjtu.edu.cn", campussession.AuthAllowed)
	return &Service{Session: campussession.Service{Host: Host, Start: origin + "/login", Portal: p, Auth: a}}, func() { p.Close(); a.Close() }
}
func (s *Service) Identity(ctx context.Context, secret []byte) (string, error) {
	session, e := s.Session.Login(ctx, secret)
	if e != nil {
		return "", e
	}
	return identity(ctx, session)
}
func identity(ctx context.Context, session *campussession.Session) (string, error) {
	r, e := session.Get(ctx, profile)
	if e != nil {
		return "", e
	}
	data, e := decode(r)
	if e != nil {
		var ce *contracts.Error
		if errors.As(e, &ce) && (ce.Code == "AUTH_REQUIRED" || ce.Code == "AUTH_EXPIRED") {
			copy := *ce
			copy.Message += " (stage=pe_identity)"
			e = &copy
		}
		return "", e
	}
	var rows []struct {
		ID          json.RawMessage `json:"studentNo"`
		StudentFlag json.RawMessage `json:"studentFlag"`
	}
	if strictjson.Decode(data, &rows) != nil || len(rows) != 1 {
		return "", contracts.Fail("UPSTREAM_CHANGED", "Expected one authenticated student PE identity")
	}
	var id string
	if json.Unmarshal(rows[0].ID, &id) != nil {
		var numeric json.Number
		if json.Unmarshal(rows[0].ID, &numeric) != nil || !numericStudentID.MatchString(numeric.String()) {
			return "", contracts.Fail("UPSTREAM_CHANGED", "Expected one authenticated student PE identity")
		}
		id = numeric.String()
	}
	flag, ok := scalar(rows[0].StudentFlag)
	// The first-party component maps studentFlag "0" to its student menu.
	// Do not infer student/teacher semantics from the property name.
	if !studentID.MatchString(id) || !ok || flag != "0" {
		return "", contracts.Fail("UPSTREAM_CHANGED", "Expected one authenticated student PE identity")
	}
	return "fitness:student:" + id, nil
}
func (s *Service) Read(ctx context.Context, secret []byte, account string, q contracts.CampusQuery, next string) (domain.CampusPage, error) {
	id := ""
	for _, candidate := range []string{contracts.FitnessTermsCapability, contracts.FitnessResultsCapability, contracts.FitnessSwimmingCapability} {
		r, _ := contracts.AcademicRules(candidate)
		if q.View == r.View {
			id = candidate
		}
	}
	if q.AccountRef != account || !contracts.AcademicQueryValid(id, q) || len(next) > 128 {
		return domain.CampusPage{}, contracts.Fail("INVALID_ARGUMENT", "Expected an own-account fixed PE result query")
	}
	session, e := s.Session.Login(ctx, secret)
	if e != nil {
		return domain.CampusPage{}, e
	}
	actual, e := identity(ctx, session)
	if e != nil {
		return domain.CampusPage{}, e
	}
	if actual != account {
		return domain.CampusPage{}, contracts.Fail("PERMISSION_DENIED", "PE account changed")
	}
	endpoint := terms
	var termName string
	if id == contracts.FitnessResultsCapability {
		r, e := session.Get(ctx, terms)
		if e != nil {
			return domain.CampusPage{}, e
		}
		available, e := parseTerms(r)
		if e != nil {
			return domain.CampusPage{}, e
		}
		for _, row := range available {
			if row.Academic.TermID == contracts.AcademicTermID(q.ResourceRef) {
				termName = row.Academic.TermName
			}
		}
		if termName == "" {
			return domain.CampusPage{}, contracts.Fail("NOT_FOUND", "Selected PE term is not available to this account")
		}
		endpoint = results + "?" + url.Values{"id": {contracts.AcademicTermID(q.ResourceRef)}}.Encode()
	} else if id == contracts.FitnessSwimmingCapability {
		endpoint = swimming
	}
	r, e := session.Get(ctx, endpoint)
	if e != nil {
		return domain.CampusPage{}, e
	}
	var rows []contracts.CampusRecord
	switch id {
	case contracts.FitnessTermsCapability:
		rows, e = parseTerms(r)
	case contracts.FitnessResultsCapability:
		rows, e = parseResults(r, q.ResourceRef, termName)
	case contracts.FitnessSwimmingCapability:
		rows, e = parseSwimming(r)
	}
	if e != nil {
		return domain.CampusPage{}, e
	}
	selected, continuation, e := paging.Slice(rows, q.Limit, next)
	if e != nil {
		return domain.CampusPage{}, e
	}
	rules, _ := contracts.AcademicRules(id)
	return domain.CampusPage{AccountRef: actual, Rows: selected, Next: continuation, Coverage: rules.Coverage}, nil
}
func decode(r transport.Reply) (json.RawMessage, error) {
	if r.Status >= 300 && r.Status < 400 {
		return nil, contracts.Fail("AUTH_REQUIRED", "PE session needs authentication")
	}
	if e := transport.Status(r.Status); e != nil {
		return nil, e
	}
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || media != "application/json" || len(r.Body) > 2<<20 || !utf8.Valid(r.Body) {
		return nil, changed()
	}
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if strictjson.Decode(r.Body, &envelope) != nil || envelope.Code == nil {
		return nil, changed()
	}
	if *envelope.Code == 401 || *envelope.Code == 1003 {
		return nil, contracts.Fail("AUTH_REQUIRED", "PE session needs authentication")
	}
	if *envelope.Code != 0 || len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return nil, changed()
	}
	return envelope.Data, nil
}
func changed() error { return contracts.Fail("UPSTREAM_CHANGED", "PE result response changed") }
func scalar(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return "", false
		}
		s = n.String()
	}
	return s, contracts.ValidStudentRecordText(s)
}
func stamp(row contracts.CampusRecord) contracts.CampusRecord {
	b, _ := json.Marshal(row)
	sum := sha256.Sum256(b)
	row.Ref = "fitness:record:" + hex.EncodeToString(sum[:])
	return row
}
func parseTerms(r transport.Reply) ([]contracts.CampusRecord, error) {
	data, e := decode(r)
	if e != nil {
		return nil, e
	}
	var terms []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if strictjson.Decode(data, &terms) != nil || terms == nil || len(terms) > 100 {
		return nil, changed()
	}
	rows := []contracts.CampusRecord{}
	seen := map[string]bool{}
	for _, term := range terms {
		if contracts.AcademicTermID("fitness:term:"+term.ID) == "" || term.Name == "" || !contracts.ValidStudentRecordText(term.Name) || seen[term.ID] {
			return nil, changed()
		}
		seen[term.ID] = true
		rows = append(rows, stamp(contracts.CampusRecord{ResourceRef: "fitness:self", Title: term.Name, Academic: &contracts.AcademicRecord{Kind: "term", TermID: term.ID, TermName: term.Name}}))
	}
	return rows, nil
}
func parseResults(r transport.Reply, resource, termName string) ([]contracts.CampusRecord, error) {
	data, e := decode(r)
	if e != nil {
		return nil, e
	}
	var list []map[string]json.RawMessage
	if strictjson.Decode(data, &list) != nil || list == nil || len(list) > 1 {
		return nil, changed()
	}
	rows := []contracts.CampusRecord{}
	for _, entry := range list {
		detail := &contracts.AcademicRecord{Kind: "summary", TermID: contracts.AcademicTermID(resource), TermName: termName}
		if detail.TermID == "" || termName == "" {
			return nil, changed()
		}
		for key, target := range map[string]*string{"grade": &detail.Grade, "level": &detail.Level, "score": &detail.Score, "createdAt": &detail.RecordedAt} {
			v, ok := scalar(entry[key])
			if !ok {
				return nil, changed()
			}
			*target = v
		}
		// New or unfinished official terms can carry only grade, and item rows
		// can contain only their labels. Absent scores remain absent, never zero.
		if detail.Grade != "" || detail.Level != "" || detail.Score != "" || detail.RecordedAt != "" {
			rows = append(rows, stamp(contracts.CampusRecord{ResourceRef: resource, Title: termName + " 体测总评", Academic: detail}))
		}
		var items []map[string]json.RawMessage
		if strictjson.Decode(entry["resulsportsDetail"], &items) != nil || items == nil || len(items) > 64 {
			return nil, changed()
		}
		seen := map[string]bool{}
		for _, item := range items {
			d := &contracts.AcademicRecord{Kind: "item", TermID: detail.TermID, TermName: termName}
			for key, target := range map[string]*string{"courseName": &d.ItemName, "keyValue": &d.ItemKey, "score": &d.Score, "rating": &d.Rating, "createdAt": &d.RecordedAt} {
				v, ok := scalar(item[key])
				if !ok {
					return nil, changed()
				}
				*target = v
			}
			if d.ItemName == "" || d.ItemKey == "" {
				return nil, changed()
			}
			if contracts.FitnessMeasurement(d.ItemKey, d.ItemName) {
				continue
			}
			if contracts.FitnessPerformanceResult(d.ItemKey) {
				for key, target := range map[string]*string{"result": &d.Result, "unit": &d.Unit} {
					v, ok := scalar(item[key])
					if !ok {
						return nil, changed()
					}
					*target = v
				}
			}
			row := stamp(contracts.CampusRecord{ResourceRef: resource, Title: d.ItemName, Academic: d})
			if seen[row.Ref] {
				return nil, changed()
			}
			seen[row.Ref] = true
			rows = append(rows, row)
		}
	}
	return rows, nil
}
func parseSwimming(r transport.Reply) ([]contracts.CampusRecord, error) {
	data, e := decode(r)
	if e != nil {
		return nil, e
	}
	var list []map[string]json.RawMessage
	if strictjson.Decode(data, &list) != nil || list == nil || len(list) > 100 {
		return nil, changed()
	}
	rows := []contracts.CampusRecord{}
	seen := map[string]bool{}
	for _, item := range list {
		d := &contracts.AcademicRecord{Kind: "swimming"}
		for key, target := range map[string]*string{"semesterName": &d.TermName, "result": &d.Result, "termTime": &d.RecordedAt} {
			v, ok := scalar(item[key])
			if !ok {
				return nil, changed()
			}
			*target = v
		}
		if d.TermName == "" || (d.Result != "" && d.Result != "0" && d.Result != "1") {
			return nil, changed()
		}
		row := stamp(contracts.CampusRecord{ResourceRef: "fitness:self", Title: d.TermName + " 游泳成绩", Academic: d})
		if seen[row.Ref] {
			return nil, changed()
		}
		seen[row.Ref] = true
		rows = append(rows, row)
	}
	return rows, nil
}
