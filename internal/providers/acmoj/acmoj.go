// Package acmoj adapts the official ACM Class OnlineJudge API v1. All requests
// use a user-imported PAT, exact destinations and bounded reads. Business
// writes and automatic judge polling are deliberately not implemented here.
package acmoj

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const Host = "acm.sjtu.edu.cn"
const root = "https://" + Host
const base = "/OnlineJudge/api/v1"
const maxJSON = 2 << 20
const maxRows = 1000

type HTTP interface {
	Get(context.Context, *url.URL, http.Header) (transport.Reply, error)
}
type Service struct {
	HTTP    HTTP
	Objects boundedHTTP
}

func New() (*Service, func()) {
	c := transport.NewSecure(Host, Allowed)
	objects := transport.NewSecure(Host, objectAllowed)
	return &Service{HTTP: c, Objects: objects}, func() { c.Close(); objects.Close() }
}

var number = regexp.MustCompile(`^[1-9][0-9]{0,15}$`)
var word = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
var itemPath = regexp.MustCompile(`^/OnlineJudge/api/v1/(course|problemset|problem|submission)/[1-9][0-9]{0,15}$`)

// Allowed never includes submit, membership, abort, OAuth or PAT-management
// endpoints. An upstream URL is not authority to extend this allowlist.
func Allowed(u *url.URL) bool {
	if !transport.ExactHTTPS(u, Host) {
		return false
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q) > 6 {
		return false
	}
	for _, v := range q {
		if len(v) != 1 || len(v[0]) > 128 {
			return false
		}
	}
	allowedKeys := map[string]bool{}
	switch u.Path {
	case base + "/user/profile", base + "/user/courses", base + "/user/problemsets", base + "/meta/info/language", base + "/meta/info/judge-status", base + "/meta/runner-status":
		return len(q) == 0
	case base + "/course/":
		allowedKeys = map[string]bool{"keyword": true, "term": true, "tag": true, "cursor": true}
	case base + "/problem/":
		allowedKeys = map[string]bool{"keyword": true, "problemset_id": true, "cursor": true}
	case base + "/submission/":
		allowedKeys = map[string]bool{"username": true, "problem_id": true, "status": true, "lang": true, "cursor": true}
		if !word.MatchString(q.Get("username")) {
			return false
		}
	default:
		if itemPath.MatchString(u.Path) {
			return len(q) == 0
		}
		parts := strings.Split(strings.TrimPrefix(u.Path, base+"/"), "/")
		if len(parts) == 3 && parts[0] == "course" && number.MatchString(parts[1]) && parts[2] == "problemsets" {
			return len(q) == 0
		}
		if len(parts) == 3 && parts[0] == "submission" && number.MatchString(parts[1]) && parts[2] == "code" {
			return len(q) == 0
		}
		return len(parts) == 4 && parts[0] == "problem" && number.MatchString(parts[1]) && parts[2] == "attachment" && contracts.ValidAcmojAttachmentName(parts[3]) && len(q) == 0
	}
	for k, v := range q {
		if !allowedKeys[k] {
			return false
		}
		switch k {
		case "keyword":
			if !contracts.AcmojText(v[0], 128) {
				return false
			}
		case "username":
			if !word.MatchString(v[0]) {
				return false
			}
		case "status":
			if !contracts.ValidAcmojStatus(v[0]) {
				return false
			}
		case "lang":
			if !contracts.ValidAcmojLanguage(v[0]) {
				return false
			}
		default:
			if !number.MatchString(v[0]) {
				return false
			}
		}
	}
	return true
}
func ValidPAT(secret []byte) bool {
	if len(secret) < 12 || len(secret) > 1024 || !strings.HasPrefix(string(secret), "acmoj-") {
		return false
	}
	for _, b := range secret {
		if b < 0x21 || b > 0x7e {
			return false
		}
	}
	return true
}
func auth(secret []byte) http.Header {
	return http.Header{"Authorization": {"Bearer " + string(secret)}, "Accept": {"application/json"}}
}
func changed() error {
	return contracts.Fail("UPSTREAM_CHANGED", "ACMOJ returned missing, invalid or out-of-scope data")
}
func status(r transport.Reply) error {
	switch r.Status {
	case 200, 206:
		return nil
	case 401:
		return contracts.Fail("AUTH_REQUIRED", "ACMOJ PAT is missing or expired")
	case 403:
		return contracts.Fail("PERMISSION_DENIED", "ACMOJ denied the requested resource or PAT scope")
	case 404:
		return contracts.Fail("NOT_FOUND", "ACMOJ resource was not found")
	case 429:
		return contracts.Fail("RATE_LIMITED", "ACMOJ rate limit reached")
	case 412:
		return contracts.Fail("CONTENT_CHANGED", "ACMOJ attachment version changed")
	}
	return contracts.Fail("UPSTREAM_UNAVAILABLE", "ACMOJ returned an unexpected status or redirect")
}
func payload(r transport.Reply) ([]byte, error) {
	if e := status(r); e != nil {
		return nil, e
	}
	if r.Status != 200 {
		return nil, changed()
	}
	mt, p, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || mt != "application/json" || p["charset"] != "" && !strings.EqualFold(p["charset"], "utf-8") {
		return nil, changed()
	}
	if len(r.Body) > maxJSON {
		return nil, contracts.Fail("RESPONSE_TOO_LARGE", "ACMOJ JSON exceeds 2 MiB")
	}
	if strictjson.Decode(r.Body, new(any)) != nil {
		return nil, changed()
	}
	return r.Body, nil
}
func (s *Service) get(ctx context.Context, secret []byte, path string, args url.Values) ([]byte, error) {
	if !ValidPAT(secret) {
		return nil, withDiagnostic(contracts.Fail("INVALID_ARGUMENT", "Invalid ACMOJ PAT format"), "credential_format", 0)
	}
	u, _ := url.Parse(root + path)
	u.RawQuery = args.Encode()
	if !Allowed(u) {
		return nil, contracts.Fail("PERMISSION_DENIED", "Unreviewed ACMOJ destination")
	}
	if s.HTTP == nil {
		return nil, contracts.Fail("UNSUPPORTED", "ACMOJ transport unavailable")
	}
	r, e := s.HTTP.Get(ctx, u, auth(secret))
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		stage := "api_request"
		if path == base+"/user/profile" {
			stage = "profile_request"
		}
		return nil, withDiagnostic(e, stage, 0)
	}
	b, e := payload(r)
	if e != nil {
		stage := "api_response"
		if path == base+"/user/profile" {
			stage = "profile_response"
			if r.Status == 200 {
				stage = "profile_payload"
			}
		}
		return nil, withDiagnostic(e, stage, r.Status)
	}
	return b, nil
}
func (s *Service) Identity(ctx context.Context, secret []byte) (string, error) {
	b, e := s.get(ctx, secret, base+"/user/profile", nil)
	if e != nil {
		return "", e
	}
	var v struct {
		Username string `json:"username"`
	}
	if json.Unmarshal(b, &v) != nil || !word.MatchString(v.Username) {
		return "", withDiagnostic(changed(), "profile_identity", 200)
	}
	return "acmoj:user:" + v.Username, nil
}
func (s *Service) verify(ctx context.Context, secret []byte, account string) error {
	if !contracts.ValidAcmojAccount(account) {
		return contracts.Fail("PERMISSION_DENIED", "Invalid ACMOJ account binding")
	}
	a, e := s.Identity(ctx, secret)
	if e != nil {
		return e
	}
	if a != account {
		return contracts.Fail("PERMISSION_DENIED", "ACMOJ identity no longer matches the bound account")
	}
	return nil
}

type sourceObject map[string]json.RawMessage

func object(raw []byte) (sourceObject, error) {
	var v sourceObject
	if json.Unmarshal(raw, &v) != nil || v == nil {
		return nil, changed()
	}
	return v, nil
}
func stringValue(v sourceObject, key string, required bool, max int) (string, error) {
	b, ok := v[key]
	if !ok || string(b) == "null" {
		if required {
			return "", changed()
		}
		return "", nil
	}
	var s string
	if json.Unmarshal(b, &s) != nil || !contracts.AcmojText(s, max) || required && s == "" {
		return "", changed()
	}
	return s, nil
}
func numberValue(v sourceObject, key string) (int64, error) {
	b, ok := v[key]
	if !ok {
		return 0, changed()
	}
	var n int64
	if json.Unmarshal(b, &n) != nil || n < 1 || n > 9999999999999999 {
		return 0, changed()
	}
	return n, nil
}
func optionalInt(v sourceObject, key string) (*int64, error) {
	b, ok := v[key]
	if !ok || string(b) == "null" {
		return nil, nil
	}
	var n int64
	if json.Unmarshal(b, &n) != nil || n < 0 {
		return nil, changed()
	}
	return &n, nil
}
func optionalBool(v sourceObject, key string) (*bool, error) {
	b, ok := v[key]
	if !ok || string(b) == "null" {
		return nil, nil
	}
	var n bool
	if json.Unmarshal(b, &n) != nil {
		return nil, changed()
	}
	return &n, nil
}
func array(v sourceObject, key string, required bool) ([]sourceObject, error) {
	b, ok := v[key]
	if !ok || string(b) == "null" {
		if required {
			return nil, changed()
		}
		return []sourceObject{}, nil
	}
	var rows []sourceObject
	if json.Unmarshal(b, &rows) != nil || len(rows) > maxRows {
		return nil, changed()
	}
	return rows, nil
}
func ref(kind string, n int64) string { return "acmoj:" + kind + ":" + strconv.FormatInt(n, 10) }
func sourceTime(v sourceObject, key string) (string, error) {
	s, e := stringValue(v, key, false, 128)
	if e != nil || s == "" {
		return s, e
	}
	if _, e = time.Parse(time.RFC3339Nano, s); e == nil {
		return s, nil
	}
	// The deployed API returns a naive ISO local datetime despite its OpenAPI
	// date-time annotation. Preserve that representation without inventing a
	// timezone or depending on the machine's location.
	if localTimestamp.MatchString(s) {
		if _, e = time.Parse("2006-01-02T15:04:05.999999999", s); e == nil {
			return s, nil
		}
	}
	return "", withDiagnostic(changed(), "timestamp_"+key, 200)
}

var localTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?$`)

func listLanguages(v sourceObject, key string) ([]string, error) {
	b, ok := v[key]
	if !ok || string(b) == "null" {
		return nil, nil
	}
	var langs []string
	if json.Unmarshal(b, &langs) != nil || len(langs) > 32 {
		return nil, changed()
	}
	for _, s := range langs {
		if !contracts.ValidAcmojLanguage(s) {
			return nil, changed()
		}
	}
	return langs, nil
}

func decodeCourse(v sourceObject, resource string) (contracts.CampusRecord, error) {
	n, e := numberValue(v, "id")
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	name, e := stringValue(v, "name", true, 2048)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	r := &contracts.AcmojRecord{Kind: "course"}
	r.Description, e = stringValue(v, "description", false, 32768)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	for _, key := range []string{"term", "tag"} {
		if b := v[key]; len(b) > 0 && string(b) != "null" {
			o, e := object(b)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
			s, e := stringValue(o, "name", true, 2048)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
			if key == "term" {
				r.Term = s
			} else {
				r.Tag = s
			}
		}
	}
	return contracts.CampusRecord{Ref: ref("course", n), ResourceRef: resource, Title: name, Acmoj: r}, nil
}
func decodeProblemBrief(v sourceObject) (contracts.AcmojProblemBrief, error) {
	n, e := numberValue(v, "id")
	if e != nil {
		return contracts.AcmojProblemBrief{}, e
	}
	title, e := stringValue(v, "title", false, 2048)
	if e != nil {
		return contracts.AcmojProblemBrief{}, e
	}
	return contracts.AcmojProblemBrief{Ref: ref("problem", n), Title: title, Available: title != ""}, nil
}
func decodeProblemset(v sourceObject, resource string) (contracts.CampusRecord, error) {
	n, e := numberValue(v, "id")
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	name, e := stringValue(v, "name", true, 2048)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	r := &contracts.AcmojRecord{Kind: "problemset"}
	r.Description, e = stringValue(v, "description", false, 32768)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	if b := v["course"]; len(b) > 0 && string(b) != "null" {
		o, e := object(b)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		n, e := numberValue(o, "id")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		r.CourseRef = ref("course", n)
	}
	r.Type, e = stringValue(v, "type", true, 32)
	if e != nil || r.Type != "contest" && r.Type != "homework" && r.Type != "exam" {
		return contracts.CampusRecord{}, changed()
	}
	r.Languages, e = listLanguages(v, "allowed_languages")
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	for _, entry := range []struct {
		key string
		dst *string
	}{{"start_time", &r.StartAt}, {"end_time", &r.EndAt}, {"late_submission_deadline", &r.LateDeadline}} {
		*entry.dst, e = sourceTime(v, entry.key)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
	}
	ps, e := array(v, "problems", false)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	for _, p := range ps {
		b, e := decodeProblemBrief(p)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		r.Problems = append(r.Problems, b)
	}
	return contracts.CampusRecord{Ref: ref("problemset", n), ResourceRef: resource, Title: name, Acmoj: r}, nil
}
func decodeSubmission(v sourceObject, resource string, detail bool) (contracts.CampusRecord, error) {
	n, e := numberValue(v, "id")
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	r := &contracts.AcmojRecord{Kind: "submission"}
	r.Status, e = stringValue(v, "status", true, 64)
	if e != nil || !contracts.ValidAcmojStatus(r.Status) {
		return contracts.CampusRecord{}, changed()
	}
	r.Language, e = stringValue(v, "language", true, 32)
	if e != nil || !contracts.ValidAcmojLanguage(r.Language) {
		return contracts.CampusRecord{}, changed()
	}
	r.CreatedAt, e = sourceTime(v, "created_at")
	if e != nil || r.CreatedAt == "" {
		return contracts.CampusRecord{}, changed()
	}
	p, e := object(v["problem"])
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	brief, e := decodeProblemBrief(p)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	r.ProblemRef = brief.Ref
	if detail {
		score, e := optionalInt(v, "score")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		show, e := optionalBool(v, "should_show_score")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		if score != nil && show != nil && *show {
			n := int(*score)
			r.Score = &n
		}
		r.TimeMS, e = optionalInt(v, "time_msecs")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		r.MemoryBytes, e = optionalInt(v, "memory_bytes")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		r.Message, e = stringValue(v, "message", false, 32768)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		r.Pending, e = optionalBool(v, "should_auto_reload")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		r.Public, e = optionalBool(v, "public")
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		if b := v["details"]; len(b) > 0 && string(b) != "null" {
			if len(b) > 32768 {
				return contracts.CampusRecord{}, contracts.Fail("RESPONSE_TOO_LARGE", "ACMOJ judge detail exceeds 32 KiB")
			}
			var details map[string]any
			if json.Unmarshal(b, &details) != nil || details == nil {
				return contracts.CampusRecord{}, changed()
			}
			r.Details = string(b)
		}
	}
	return contracts.CampusRecord{Ref: ref("submission", n), ResourceRef: resource, Title: brief.Title, Acmoj: r}, nil
}

func decodeProblem(v sourceObject, resource string) (contracts.CampusRecord, error) {
	b, e := decodeProblemBrief(v)
	if e != nil || !b.Available {
		return contracts.CampusRecord{}, changed()
	}
	r := &contracts.AcmojRecord{Kind: "problem"}
	for _, s := range []struct {
		key string
		dst *string
	}{{"description", &r.Description}, {"input", &r.Input}, {"output", &r.Output}, {"data_range", &r.DataRange}} {
		*s.dst, e = stringValue(v, s.key, false, 32768)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
	}
	r.Languages, e = listLanguages(v, "languages_accepted")
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	ex, e := array(v, "examples", false)
	if e != nil || len(ex) > 100 {
		return contracts.CampusRecord{}, changed()
	}
	for _, s := range ex {
		x := contracts.AcmojExample{}
		for _, f := range []struct {
			key string
			dst *string
		}{{"name", &x.Name}, {"input", &x.Input}, {"output", &x.Output}, {"description", &x.Description}} {
			*f.dst, e = stringValue(s, f.key, false, 32768)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
		}
		r.Examples = append(r.Examples, x)
	}
	if len(ex) == 0 {
		input, e := stringValue(v, "example_input", false, 32768)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		output, e := stringValue(v, "example_output", false, 32768)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		if input != "" || output != "" {
			r.Examples = []contracts.AcmojExample{{Input: input, Output: output}}
		}
	}
	at, e := attachments(v, b.Ref)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	for _, a := range at {
		r.Attachments = append(r.Attachments, contracts.AcmojAttachment{Name: a.Name, SizeBytes: a.Size})
	}
	if raw := v["plan_summary"]; len(raw) > 0 && string(raw) != "null" {
		plan, e := object(raw)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
		subs, e := array(plan, "subtasks", true)
		if e != nil || len(subs) > 100 {
			return contracts.CampusRecord{}, changed()
		}
		for _, sub := range subs {
			x := contracts.AcmojSubtask{}
			x.ID, e = stringValue(sub, "id", true, 128)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
			x.Name, e = stringValue(sub, "name", false, 2048)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
			if raw := sub["score"]; len(raw) > 0 && string(raw) != "null" {
				var n float64
				if json.Unmarshal(raw, &n) != nil || n < 0 {
					return contracts.CampusRecord{}, changed()
				}
				x.Score = &n
			}
			points, e := array(sub, "testpoints", true)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
			x.Testpoints = []contracts.AcmojTestpoint{}
			for _, point := range points {
				tp := contracts.AcmojTestpoint{}
				tp.ID, e = stringValue(point, "id", true, 128)
				if e != nil {
					return contracts.CampusRecord{}, e
				}
				tp.Name, e = stringValue(point, "name", false, 2048)
				if e != nil {
					return contracts.CampusRecord{}, e
				}
				if raw := point["limits"]; len(raw) > 0 && string(raw) != "null" {
					o, e := object(raw)
					if e != nil {
						return contracts.CampusRecord{}, e
					}
					lim := &contracts.AcmojLimits{}
					for _, f := range []struct {
						key string
						dst **int64
					}{{"time_msecs", &lim.TimeMS}, {"memory_bytes", &lim.MemoryBytes}, {"file_count", &lim.FileCount}, {"file_size_bytes", &lim.FileSizeBytes}} {
						if raw := o[f.key]; len(raw) > 0 && string(raw) != "null" {
							var n int64
							if json.Unmarshal(raw, &n) != nil || n < -1 {
								return contracts.CampusRecord{}, changed()
							}
							*f.dst = &n
						}
					}
					tp.Limits = lim
				}
				x.Testpoints = append(x.Testpoints, tp)
			}
			r.Plan = append(r.Plan, x)
		}
	}
	return contracts.CampusRecord{Ref: b.Ref, ResourceRef: resource, Title: b.Title, Acmoj: r}, nil
}

type attachment struct {
	Name string
	Size int64
	URL  *url.URL
}

func attachments(v sourceObject, problemRef string) ([]attachment, error) {
	rows, e := array(v, "attachments", false)
	if e != nil || len(rows) > 100 {
		return nil, changed()
	}
	result := []attachment{}
	seen := map[string]bool{}
	for _, o := range rows {
		n, e := stringValue(o, "name", true, 255)
		if e != nil || !contracts.ValidAcmojAttachmentName(n) || seen[n] {
			return nil, changed()
		}
		seen[n] = true
		size, e := optionalInt(o, "size_bytes")
		if e != nil || size == nil || *size > contracts.MaxContentBytes {
			return nil, changed()
		}
		raw, e := stringValue(o, "url", true, 1024)
		if e != nil {
			return nil, e
		}
		u, e := url.Parse(raw)
		if e != nil {
			return nil, changed()
		}
		u = (&url.URL{Scheme: "https", Host: Host}).ResolveReference(u)
		want := base + "/problem/" + strings.TrimPrefix(problemRef, "acmoj:problem:") + "/attachment/" + n
		if !Allowed(u) || u.Path != want {
			return nil, changed()
		}
		result = append(result, attachment{Name: n, Size: *size, URL: u})
	}
	return result, nil
}

// A continuation binds the unchanged upstream page by hash before applying its
// local offset. For another upstream page only a validated numeric cursor is
// retained; no arbitrary upstream URL is ever returned or followed.
type continuation struct {
	Cursor string
	Offset int
	Digest string
}

func parseContinuation(token string) (continuation, error) {
	if token == "" {
		return continuation{}, nil
	}
	parts := strings.Split(token, ":")
	if len(parts) != 4 || parts[0] != "1" || parts[1] != "0" && !number.MatchString(parts[1]) {
		return continuation{}, contracts.Fail("CURSOR_INVALID", "Invalid ACMOJ continuation")
	}
	n, e := strconv.Atoi(parts[2])
	if e != nil || n < 0 || n > maxRows || parts[3] != "-" && (len(parts[3]) != 24 || !regexp.MustCompile(`^[0-9a-f]+$`).MatchString(parts[3])) {
		return continuation{}, contracts.Fail("CURSOR_INVALID", "Invalid ACMOJ continuation")
	}
	c := continuation{Offset: n, Digest: parts[3]}
	if parts[1] != "0" {
		c.Cursor = parts[1]
	}
	return c, nil
}
func nextPage(raw json.RawMessage, path string, args url.Values, current string) (string, error) {
	if len(raw) == 0 {
		return "", changed()
	}
	if string(raw) == "null" {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || len(s) > 1024 {
		return "", changed()
	}
	u, e := url.Parse(s)
	if e != nil {
		return "", changed()
	}
	u = (&url.URL{Scheme: "https", Host: Host}).ResolveReference(u)
	if !Allowed(u) || u.Path != path {
		return "", changed()
	}
	q := u.Query()
	cursor := q.Get("cursor")
	if !number.MatchString(cursor) || cursor == current {
		return "", changed()
	}
	q.Del("cursor")
	original := url.Values{}
	for k, v := range args {
		original[k] = append([]string{}, v...)
	}
	original.Del("cursor")
	if q.Encode() != original.Encode() {
		return "", changed()
	}
	return cursor, nil
}
func paginate(rows []contracts.CampusRecord, c continuation, limit int, upstreamNext string) ([]contracts.CampusRecord, string, error) {
	b, _ := json.Marshal(rows)
	sum := sha256.Sum256(b)
	digest := hex.EncodeToString(sum[:12])
	if c.Offset > 0 && (c.Offset >= len(rows) || c.Digest != digest) {
		return nil, "", contracts.Fail("CURSOR_INVALID", "ACMOJ page changed; restart the query")
	}
	end := min(c.Offset+limit, len(rows))
	out := append([]contracts.CampusRecord{}, rows[c.Offset:end]...)
	cursor := c.Cursor
	if cursor == "" {
		cursor = "0"
	}
	if end < len(rows) {
		return out, fmt.Sprintf("1:%s:%d:%s", cursor, end, digest), nil
	}
	if upstreamNext != "" {
		return out, "1:" + upstreamNext + ":0:-", nil
	}
	return out, "", nil
}

func (s *Service) Read(ctx context.Context, secret []byte, account string, q contracts.CampusQuery, token string) (domain.CampusPage, error) {
	id := ""
	for _, candidate := range contracts.AcmojIDs() {
		r, _ := contracts.AcmojRules(candidate)
		if r.View == q.View {
			id = candidate
			break
		}
	}
	if id == "" || id == contracts.AcmojAttachmentContentCapability || q.AccountRef != account || !contracts.AcmojQueryValid(id, q) {
		return domain.CampusPage{}, contracts.Fail("INVALID_ARGUMENT", "Invalid ACMOJ read query")
	}
	c, e := parseContinuation(token)
	if e != nil {
		return domain.CampusPage{}, e
	}
	rules, _ := contracts.AcmojRules(id)
	if !rules.Paginated && token != "" {
		return domain.CampusPage{}, contracts.Fail("CURSOR_INVALID", "ACMOJ detail is not paginated")
	}
	if e = s.verify(ctx, secret, account); e != nil {
		return domain.CampusPage{}, e
	}
	path := ""
	key := ""
	args := url.Values{}
	upstreamPaging := false
	resourceID := q.ResourceRef[strings.LastIndex(q.ResourceRef, ":")+1:]
	switch id {
	case contracts.AcmojCoursesCapability:
		path = base + "/course/"
		key = "courses"
		upstreamPaging = true
		if q.Query != "" {
			args.Set("keyword", q.Query)
		}
		if q.Semester != "" {
			args.Set("term", q.Semester)
		}
		if q.Category != "" {
			args.Set("tag", q.Category)
		}
	case contracts.AcmojMyCoursesCapability:
		path = base + "/user/courses"
		key = "courses"
	case contracts.AcmojCourseCapability:
		path = base + "/course/" + resourceID
	case contracts.AcmojCourseProblemsetsCapability:
		path = base + "/course/" + resourceID + "/problemsets"
		key = "problemsets"
	case contracts.AcmojMyProblemsetsCapability:
		path = base + "/user/problemsets"
		key = "problemsets"
	case contracts.AcmojProblemsetCapability:
		path = base + "/problemset/" + resourceID
	case contracts.AcmojProblemsCapability:
		path = base + "/problem/"
		key = "problems"
		upstreamPaging = true
		if q.Query != "" {
			args.Set("keyword", q.Query)
		}
		if strings.HasPrefix(q.ResourceRef, "acmoj:problemset:") {
			args.Set("problemset_id", resourceID)
		}
	case contracts.AcmojProblemCapability:
		path = base + "/problem/" + resourceID
	case contracts.AcmojSubmissionsCapability:
		path = base + "/submission/"
		key = "submissions"
		upstreamPaging = true
		args.Set("username", strings.TrimPrefix(account, "acmoj:user:"))
		if q.ItemID != "" {
			args.Set("problem_id", q.ItemID)
		}
		if q.Language != "" {
			args.Set("lang", q.Language)
		}
		if q.Mode != "" {
			args.Set("status", q.Mode)
		}
	case contracts.AcmojSubmissionCapability, contracts.AcmojSubmissionCodeCapability:
		path = base + "/submission/" + resourceID
	case contracts.AcmojLanguagesCapability:
		path = base + "/meta/info/language"
	case contracts.AcmojJudgeStatusesCapability:
		path = base + "/meta/info/judge-status"
	case contracts.AcmojRunnersCapability:
		path = base + "/meta/runner-status"
	}
	if upstreamPaging && c.Cursor != "" {
		args.Set("cursor", c.Cursor)
	} else if !upstreamPaging && c.Cursor != "" {
		return domain.CampusPage{}, contracts.Fail("CURSOR_INVALID", "Unexpected ACMOJ upstream continuation")
	}
	b, e := s.get(ctx, secret, path, args)
	if e != nil {
		return domain.CampusPage{}, e
	}
	rows := []contracts.CampusRecord{}
	next := ""
	decode := func(v sourceObject) (contracts.CampusRecord, error) {
		switch id {
		case contracts.AcmojCoursesCapability, contracts.AcmojMyCoursesCapability, contracts.AcmojCourseCapability:
			return decodeCourse(v, q.ResourceRef)
		case contracts.AcmojCourseProblemsetsCapability, contracts.AcmojMyProblemsetsCapability, contracts.AcmojProblemsetCapability:
			return decodeProblemset(v, q.ResourceRef)
		case contracts.AcmojProblemCapability:
			return decodeProblem(v, q.ResourceRef)
		case contracts.AcmojSubmissionsCapability, contracts.AcmojSubmissionCapability, contracts.AcmojSubmissionCodeCapability:
			return decodeSubmission(v, q.ResourceRef, id != contracts.AcmojSubmissionsCapability)
		default:
			p, e := decodeProblemBrief(v)
			available := p.Available
			return contracts.CampusRecord{Ref: p.Ref, ResourceRef: q.ResourceRef, Title: p.Title, Acmoj: &contracts.AcmojRecord{Kind: "problem", Available: &available}}, e
		}
	}
	if id == contracts.AcmojRunnersCapability {
		rows, e = decodeRunners(b, q.ResourceRef)
	} else {
		v, e2 := object(b)
		if e2 != nil {
			return domain.CampusPage{}, withDiagnostic(e2, "api_object", 200)
		}
		if id == contracts.AcmojLanguagesCapability || id == contracts.AcmojJudgeStatusesCapability {
			rows, e = decodeMetadata(v, q.ResourceRef, id)
		} else if key != "" {
			values, e2 := array(v, key, true)
			if e2 != nil {
				return domain.CampusPage{}, withDiagnostic(e2, "api_list", 200)
			}
			for _, o := range values {
				r, e2 := decode(o)
				if e2 != nil {
					return domain.CampusPage{}, withDiagnostic(e2, "api_list_item", 200)
				}
				if id == contracts.AcmojCourseProblemsetsCapability && r.Acmoj.CourseRef != q.ResourceRef {
					return domain.CampusPage{}, changed()
				}
				if id == contracts.AcmojSubmissionsCapability && (q.ItemID != "" && r.Acmoj.ProblemRef != "acmoj:problem:"+q.ItemID || q.Mode != "" && r.Acmoj.Status != q.Mode || q.Language != "" && r.Acmoj.Language != q.Language) {
					return domain.CampusPage{}, changed()
				}
				rows = append(rows, r)
			}
			if upstreamPaging {
				next, e = nextPage(v["next"], path, args, c.Cursor)
			}
		} else {
			r, e2 := decode(v)
			if e2 != nil {
				return domain.CampusPage{}, withDiagnostic(e2, "api_item", 200)
			}
			if r.Ref != q.ResourceRef {
				return domain.CampusPage{}, changed()
			}
			rows = append(rows, r)
			if id == contracts.AcmojSubmissionCodeCapability {
				raw, e2 := stringValue(v, "code_url", true, 256)
				if e2 != nil {
					return domain.CampusPage{}, e2
				}
				dest, e2 := url.Parse(raw)
				if e2 != nil {
					return domain.CampusPage{}, changed()
				}
				dest = (&url.URL{Scheme: "https", Host: Host}).ResolveReference(dest)
				if !Allowed(dest) || dest.Path != path+"/code" {
					return domain.CampusPage{}, changed()
				}
				h := auth(secret)
				h.Set("Accept", "text/plain")
				reply, e2 := s.HTTP.Get(ctx, dest, h)
				if e2 != nil {
					return domain.CampusPage{}, withDiagnostic(e2, "code_request", 0)
				}
				fromObject := reply.Status == http.StatusFound
				if fromObject {
					reply, e2 = s.readCodeObject(ctx, dest, reply, resourceID)
					if e2 != nil {
						return domain.CampusPage{}, e2
					}
				}
				if e2 = status(reply); e2 != nil {
					return domain.CampusPage{}, withDiagnostic(e2, codeResponseStage(dest, reply), reply.Status)
				}
				mt, params, e2 := mime.ParseMediaType(reply.Header.Get("Content-Type"))
				charset := strings.ToLower(params["charset"])
				if e2 != nil || mt != "text/plain" && (!fromObject || mt != "application/octet-stream" && mt != "binary/octet-stream") || charset != "" && charset != "utf-8" && charset != "utf8" || len(reply.Body) > 32768 || !contracts.AcmojText(string(reply.Body), 32768) {
					return domain.CampusPage{}, withDiagnostic(contracts.Fail("UPSTREAM_CHANGED", "ACMOJ source is not bounded UTF-8 plain text"), "code_payload", reply.Status)
				}
				rows[0].Acmoj = &contracts.AcmojRecord{Kind: "code", Code: string(reply.Body), Language: r.Acmoj.Language, ProblemRef: r.Acmoj.ProblemRef}
			}
		}
	}
	if e != nil {
		return domain.CampusPage{}, withDiagnostic(e, "api_decode", 200)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Ref == "" || seen[r.Ref] {
			return domain.CampusPage{}, changed()
		}
		seen[r.Ref] = true
	}
	if e = s.verify(ctx, secret, account); e != nil {
		return domain.CampusPage{}, e
	}
	// A complete source set has no defined row order. Canonicalize only such
	// sets, never reorder a server-cursor page or a problemset's question order.
	if !upstreamPaging {
		sort.Slice(rows, func(i, j int) bool { return rows[i].Ref < rows[j].Ref })
	}
	for i := range rows {
		if rows[i].Acmoj != nil {
			sort.Strings(rows[i].Acmoj.Languages)
		}
	}
	page, t, e := paginate(rows, c, q.Limit, next)
	if e != nil {
		return domain.CampusPage{}, e
	}
	return domain.CampusPage{AccountRef: account, Rows: page, Next: t, Coverage: rules.Coverage}, nil
}

func codeResponseStage(origin *url.URL, reply transport.Reply) string {
	if reply.Status < 300 || reply.Status > 399 {
		return "code_response"
	}
	u, e := url.Parse(reply.Header.Get("Location"))
	if e != nil || u == nil || reply.Header.Get("Location") == "" {
		return "code_redirect_invalid"
	}
	u = origin.ResolveReference(u)
	if u.Scheme != "https" || u.Host != Host || u.User != nil {
		return "code_redirect_external_or_insecure"
	}
	if u.Path == origin.Path+"/" && u.RawQuery == "" && u.Fragment == "" {
		return "code_redirect_exact_trailing_slash"
	}
	if u.Path == origin.Path && u.RawQuery == "" && u.Fragment == "" {
		return "code_redirect_same_endpoint"
	}
	parts := strings.Split(strings.TrimPrefix(origin.Path, base+"/"), "/")
	if len(parts) == 3 && parts[0] == "submission" && parts[2] == "code" && number.MatchString(parts[1]) {
		if u.Path == "/OnlineJudge/oj-submissions/"+parts[1]+".code" {
			return "code_redirect_exact_submission_s3"
		}
		if strings.HasPrefix(u.Path, "/OnlineJudge/oj-submissions/") {
			return "code_redirect_other_submission_s3"
		}
	}
	if strings.HasPrefix(u.Path, "/OnlineJudge/login") || strings.HasPrefix(u.Path, "/OnlineJudge/oauth") {
		return "code_redirect_first_party_sign_in"
	}
	if strings.HasPrefix(u.Path, "/OnlineJudge/static/") {
		return "code_redirect_first_party_static"
	}
	if strings.HasPrefix(u.Path, "/OnlineJudge/submission/") {
		return "code_redirect_first_party_web_submission"
	}
	return "code_redirect_unreviewed_first_party"
}

func decodeMetadata(v sourceObject, resource, id string) ([]contracts.CampusRecord, error) {
	if len(v) > 100 {
		return nil, changed()
	}
	keys := make([]string, 0, len(v))
	for key := range v {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	rows := []contracts.CampusRecord{}
	for _, key := range keys {
		if !word.MatchString(key) {
			return nil, changed()
		}
		o, e := object(v[key])
		if e != nil {
			return nil, e
		}
		name, e := stringValue(o, "name", true, 2048)
		if e != nil {
			return nil, e
		}
		r := &contracts.AcmojRecord{Kind: "language"}
		kind := "language"
		if id == contracts.AcmojLanguagesCapability {
			r.Extension, e = stringValue(o, "extension", false, 32)
		} else {
			r.Kind = "judge_status"
			kind = "status"
			r.ShortName, e = stringValue(o, "name_short", true, 128)
		}
		if e != nil {
			return nil, e
		}
		rows = append(rows, contracts.CampusRecord{Ref: "acmoj:" + kind + ":" + key, ResourceRef: resource, Title: name, Acmoj: r})
	}
	return rows, nil
}
func decodeRunners(b []byte, resource string) ([]contracts.CampusRecord, error) {
	var values []sourceObject
	if json.Unmarshal(b, &values) != nil || values == nil || len(values) > 100 {
		return nil, changed()
	}
	rows := []contracts.CampusRecord{}
	for _, v := range values {
		key, e := stringValue(v, "id", true, 64)
		if e != nil || !word.MatchString(key) {
			return nil, changed()
		}
		name, e := stringValue(v, "name", true, 2048)
		if e != nil {
			return nil, e
		}
		r := &contracts.AcmojRecord{Kind: "runner"}
		for _, f := range []struct {
			key string
			dst *string
		}{{"hardware", &r.Hardware}, {"provider", &r.Provider}, {"message", &r.Message}} {
			*f.dst, e = stringValue(v, f.key, false, 2048)
			if e != nil {
				return nil, e
			}
		}
		o, e := object(v["status"])
		if e != nil {
			return nil, e
		}
		r.Status, e = stringValue(o, "name", true, 2048)
		if e != nil {
			return nil, e
		}
		r.LastSeen, e = sourceTime(v, "last_seen")
		if e != nil {
			return nil, e
		}
		rows = append(rows, contracts.CampusRecord{Ref: "acmoj:runner:" + key, ResourceRef: resource, Title: name, Acmoj: r})
	}
	return rows, nil
}

var _ domain.Campus = (*Service)(nil)
