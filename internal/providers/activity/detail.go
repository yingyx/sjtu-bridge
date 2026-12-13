package activity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"golang.org/x/net/html"
)

func (s *Service) profile(ctx context.Context, h http.Header) (string, error) {
	r, e := get(ctx, s.Portal, api+"/profile", h)
	if e != nil {
		return "", e
	}
	v, e := decode(r)
	if e != nil {
		return "", e
	}
	var p struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(v.Data, &p) != nil {
		return "", activityChanged()
	}
	id, e := scalarID(p.ID)
	if e != nil {
		return "", e
	}
	return "activity:user:" + id, nil
}

func activityBody(raw string) (string, error) {
	if !utf8.ValidString(raw) || len(raw) > 256<<10 {
		return "", contracts.Fail("RESPONSE_TOO_LARGE", "Activity body exceeds its input limit")
	}
	z := html.NewTokenizer(strings.NewReader(raw))
	var b strings.Builder
	skip := 0
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() != io.EOF {
				return "", activityChanged()
			}
			break
		}
		token := z.Token()
		if kind == html.StartTagToken {
			switch token.Data {
			case "script", "style", "iframe", "object":
				skip++
				continue
			}
		}
		if kind == html.EndTagToken {
			switch token.Data {
			case "script", "style", "iframe", "object":
				if skip > 0 {
					skip--
				}
				continue
			}
		}
		if skip > 0 {
			continue
		}
		if kind == html.TextToken {
			b.WriteString(token.Data)
		} else if kind == html.StartTagToken || kind == html.SelfClosingTagToken || kind == html.EndTagToken {
			switch token.Data {
			case "p", "div", "br", "li", "tr", "h1", "h2", "h3", "h4":
				b.WriteByte('\n')
			}
		}
		if b.Len() > 65536 {
			return "", contracts.Fail("RESPONSE_TOO_LARGE", "Activity text exceeds 64 KiB")
		}
	}
	text := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, b.String()))
	return text, nil
}
func (s *Service) readDetail(ctx context.Context, secret []byte, account string, q contracts.CampusQuery, next string) (domain.CampusPage, error) {
	if next != "" || q.AccountRef != account || !strings.HasPrefix(account, "activity:user:") || !contracts.ActivityExpansionQueryValid(contracts.ActivityDetailCapability, q) {
		return domain.CampusPage{}, contracts.Fail("INVALID_ARGUMENT", "Invalid exact activity detail query")
	}
	h, actual, e := s.login(ctx, secret)
	if e != nil {
		return domain.CampusPage{}, e
	}
	if actual != account {
		return domain.CampusPage{}, contracts.Fail("PERMISSION_DENIED", "Activity account changed")
	}
	id := strings.TrimPrefix(q.ResourceRef, "activity:event:")
	// The official SPA passes detail=1 for browsing, and omits that parameter
	// for its preview read. Never call the counter-bearing browsing variant.
	r, e := get(ctx, s.Portal, api+"/activity/"+id, h)
	if e != nil {
		return domain.CampusPage{}, e
	}
	v, e := decode(r)
	if e != nil {
		return domain.CampusPage{}, e
	}
	row, e := detailRecord(v.Data, q.ResourceRef)
	if e != nil {
		return domain.CampusPage{}, e
	}
	if current, e := s.profile(ctx, h); e != nil {
		return domain.CampusPage{}, e
	} else if current != account {
		return domain.CampusPage{}, contracts.Fail("PERMISSION_DENIED", "Activity account changed during detail read")
	}
	rules, _ := contracts.ActivityExpansionRules(contracts.ActivityDetailCapability)
	return domain.CampusPage{AccountRef: account, Rows: []contracts.CampusRecord{row}, Coverage: rules.Coverage}, nil
}
func detailRecord(raw json.RawMessage, resource string) (contracts.CampusRecord, error) {
	var v struct {
		Base struct {
			ID           json.RawMessage `json:"id"`
			Name         string          `json:"name"`
			Sponsor      string          `json:"sponsor"`
			Address      string          `json:"address"`
			TypeID       json.RawMessage `json:"activity_type_id"`
			Times        []string        `json:"activity_time"`
			Public       *int            `json:"public"`
			Published    *bool           `json:"published"`
			Introduction string          `json:"introduction"`
			Content      string          `json:"content_design"`
			Status       string          `json:"status"`
		} `json:"base_info"`
		Signup *struct {
			Time                []string        `json:"registration_time"`
			Method              *int            `json:"method"`
			College             json.RawMessage `json:"college"`
			Education           json.RawMessage `json:"education"`
			Grade               json.RawMessage `json:"grade"`
			Gender              json.RawMessage `json:"gender"`
			CancellationAllowed *bool           `json:"cancel_sign_up"`
			CheckInRequired     *bool           `json:"need_sign_in"`
		} `json:"sign_up_info"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return contracts.CampusRecord{}, activityChanged()
	}
	id, e := scalarID(v.Base.ID)
	if e != nil || "activity:event:"+id != resource || v.Base.Name == "" || !safeText(v.Base.Name) || !safeText(v.Base.Sponsor) || len(v.Base.Times) != 2 || v.Base.Public == nil || *v.Base.Public != 2 && *v.Base.Public != 3 || v.Base.Published == nil || !*v.Base.Published {
		return contracts.CampusRecord{}, activityChanged()
	}
	for _, s := range v.Base.Times {
		if s == "" || !safeText(s) {
			return contracts.CampusRecord{}, activityChanged()
		}
	}
	detail := &contracts.ActivityDetailRecord{Restrictions: []contracts.ActivityRestriction{}}
	detail.Introduction, e = activityBody(v.Base.Introduction)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	detail.Content, e = activityBody(v.Base.Content)
	if e != nil {
		return contracts.CampusRecord{}, e
	}
	if v.Signup != nil {
		for _, condition := range []struct {
			kind string
			raw  json.RawMessage
		}{{"college", v.Signup.College}, {"education", v.Signup.Education}, {"grade", v.Signup.Grade}, {"gender", v.Signup.Gender}} {
			if len(condition.raw) == 0 {
				detail.UnavailableRestrictions = append(detail.UnavailableRestrictions, condition.kind)
				continue
			}
			values, e := restrictionValues(condition.raw)
			if e != nil {
				return contracts.CampusRecord{}, e
			}
			detail.Restrictions = append(detail.Restrictions, contracts.ActivityRestriction{Kind: condition.kind, Values: values, Unlimited: len(values) == 0})
		}
		detail.CancellationAllowed = v.Signup.CancellationAllowed
		detail.CheckInRequired = v.Signup.CheckInRequired
		if len(v.Signup.Time) != 0 {
			if len(v.Signup.Time) != 2 {
				return contracts.CampusRecord{}, activityChanged()
			}
			for _, s := range v.Signup.Time {
				if s == "" || len(s) > 128 || !safeText(s) {
					return contracts.CampusRecord{}, activityChanged()
				}
			}
			detail.RegistrationTime = append([]string{}, v.Signup.Time...)
		}
		if v.Signup.Method != nil {
			if *v.Signup.Method < 1 || *v.Signup.Method > 7 {
				return contracts.CampusRecord{}, activityChanged()
			}
			n := *v.Signup.Method
			detail.RegistrationMethod = &n
		}
	} else {
		detail.UnavailableRestrictions = []string{"college", "education", "grade", "gender"}
	}
	if len(v.Base.Status) > 64 || !safeText(v.Base.Status) {
		return contracts.CampusRecord{}, activityChanged()
	}
	row := contracts.CampusRecord{Ref: resource, ResourceRef: resource, Title: v.Base.Name, Sponsor: v.Base.Sponsor, Status: v.Base.Status, ActivityTime: append([]string{}, v.Base.Times...), ActivityDetail: detail}
	if *v.Base.Public == 2 {
		if !safeText(v.Base.Address) {
			return contracts.CampusRecord{}, activityChanged()
		}
		row.Location = v.Base.Address
	}
	if len(v.Base.TypeID) > 0 && string(v.Base.TypeID) != "null" {
		row.ActivityTypeID, e = scalarID(v.Base.TypeID)
		if e != nil {
			return contracts.CampusRecord{}, e
		}
	}
	return row, nil
}

func restrictionValues(raw json.RawMessage) ([]string, error) {
	if string(raw) == "null" {
		return []string{}, nil
	}
	var items []json.RawMessage
	if len(raw) > 0 && raw[0] == '[' {
		if json.Unmarshal(raw, &items) != nil || len(items) > 200 {
			return nil, activityChanged()
		}
	} else {
		items = []json.RawMessage{raw}
	}
	values := []string{}
	seen := map[string]bool{}
	for _, item := range items {
		var s string
		if json.Unmarshal(item, &s) != nil {
			var n json.Number
			if json.Unmarshal(item, &n) != nil || strings.ContainsAny(n.String(), ".eE+-") {
				return nil, activityChanged()
			}
			s = n.String()
		}
		if s == "" {
			if len(items) == 1 && raw[0] != '[' {
				return []string{}, nil
			}
			return nil, activityChanged()
		}
		if len(s) > 128 || !safeText(s) || seen[s] {
			return nil, activityChanged()
		}
		seen[s] = true
		values = append(values, s)
	}
	return values, nil
}
