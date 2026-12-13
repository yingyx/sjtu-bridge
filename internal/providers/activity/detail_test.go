package activity

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

const detailFixture = `{"base_info":{"id":7,"name":"合成活动","published":true,"public":2,"sponsor":"合成主办","address":"合成地点","activity_time":["2026-10-28 10:00:00","2026-10-28 11:00:00"],"activity_type_id":1,"introduction":"<p>介绍<script>EVIL_SCRIPT</script></p>","content_design":"<p>正文<strong>重点</strong><img src='https://private.example/PAT' /></p>","contact_person_mobile":"MUST_NOT_RETURN","custom_properties":"MUST_NOT_RETURN"},"sign_up_info":{"registration_time":["2026-10-27 10:00:00","2026-10-28 09:00:00"],"method":1,"person_num":999,"custom_form_value":"MUST_NOT_RETURN"},"signed_up_num":1,"in_signed_up":true}`

func TestActivityDetailUsesPreviewReadAndFixedProjection(t *testing.T) {
	s, f, q := service(t)
	q.ResourceRef = "activity:event:7"
	q.View = "activity_detail_v1"
	q.Limit = 1
	f.alter = func(u *url.URL, r transport.Reply) transport.Reply {
		if u.Path == "/api/v1/activity/7" {
			if u.RawQuery != "" {
				t.Fatal("detail counter variant requested")
			}
			r.Body = []byte(`{"code":200,"data":` + detailFixture + `}`)
		}
		return r
	}
	p, e := s.Read(context.Background(), []byte("SYNTHETIC_ROOT"), q.AccountRef, q, "")
	if e != nil || len(p.Rows) != 1 || p.Rows[0].ActivityDetail == nil {
		t.Fatal("detail", e)
	}
	d := p.Rows[0].ActivityDetail
	if d.Introduction != "介绍" || d.Content != "正文重点" || len(d.RegistrationTime) != 2 || d.RegistrationMethod == nil {
		t.Fatalf("body %+v", d)
	}
	projected, e := contracts.ProjectActivityDetail(q, p.Rows[0])
	if e != nil || len(projected.ActivityDetail.UnavailableRestrictions) != 4 {
		t.Fatal("fixed projection", e)
	}
	projected.ActivityDetail.RegistrationTime[0] = "changed"
	if d.RegistrationTime[0] == "changed" {
		t.Fatal("projection retained provider slice")
	}
	b, _ := json.Marshal(p)
	for _, bad := range []string{"MUST_NOT_RETURN", "EVIL_SCRIPT", "https://private.example", "person_num", "signed_up_num", "in_signed_up"} {
		if strings.Contains(string(b), bad) {
			t.Fatal("unreviewed field escaped")
		}
	}
}

func TestActivityConfiguredRestrictionsAreSeparateFromUserEligibility(t *testing.T) {
	body := strings.Replace(detailFixture, `"method":1`, `"method":1,"college":[1,"2"],"education":["本科生"],"grade":[],"gender":null,"cancel_sign_up":false,"need_sign_in":true`, 1)
	body = strings.Replace(body, `"published":true`, `"published":true,"status":"ongoing"`, 1)
	r, e := detailRecord([]byte(body), "activity:event:7")
	if e != nil || len(r.ActivityDetail.Restrictions) != 4 || len(r.ActivityDetail.UnavailableRestrictions) != 0 || !r.ActivityDetail.Restrictions[2].Unlimited || r.Status != "ongoing" {
		t.Fatal("configured restrictions", e)
	}
	if got := r.ActivityDetail.Restrictions[0].Values; len(got) != 2 || got[0] != "1" || got[1] != "2" {
		t.Fatal("source condition IDs were reinterpreted")
	}
	for _, bad := range []string{`{"private":"profile"}`, `[1,1]`, `[true]`, `[""]`, `1.5`} {
		if _, e = restrictionValues([]byte(bad)); e == nil {
			t.Fatalf("invalid condition accepted: %s", bad)
		}
	}
}
func TestActivityDetailRejectsWrongIDUnpublishedAndHidesLocation(t *testing.T) {
	for _, body := range []string{strings.Replace(detailFixture, `"id":7`, `"id":8`, 1), strings.Replace(detailFixture, `"published":true`, `"published":false`, 1), strings.Replace(detailFixture, `"public":2`, `"public":1`, 1)} {
		if _, e := detailRecord([]byte(body), "activity:event:7"); e == nil {
			t.Fatal("unsafe detail accepted")
		}
	}
	body := strings.Replace(detailFixture, `"public":2`, `"public":3`, 1)
	r, e := detailRecord([]byte(body), "activity:event:7")
	if e != nil || r.Location != "" {
		t.Fatal("hidden location escaped", e)
	}
	u, _ := url.Parse("https://activity.sjtu.edu.cn/api/v1/activity/7?detail=1")
	if Allowed(u) {
		t.Fatal("counter variant allowed")
	}
	u, _ = url.Parse("https://activity.sjtu.edu.cn/api/v1/activity/7")
	if !Allowed(u) {
		t.Fatal("official preview read rejected")
	}
}
