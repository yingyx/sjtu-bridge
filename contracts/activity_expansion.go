package contracts

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const ActivityDetailCapability = "development.activities.get"

func activityExpansionText(s string, max int) bool {
	return utf8.ValidString(s) && len(s) <= max && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' || unicode.Is(unicode.Cf, r)
	}) < 0
}

type ActivityDetailRecord struct {
	Introduction            string                `json:"introduction,omitempty"`
	Content                 string                `json:"content,omitempty"`
	RegistrationTime        []string              `json:"registration_time,omitempty"`
	RegistrationMethod      *int                  `json:"registration_method,omitempty"`
	Restrictions            []ActivityRestriction `json:"restrictions"`
	UnavailableRestrictions []string              `json:"unavailable_restrictions,omitempty"`
	CancellationAllowed     *bool                 `json:"cancellation_allowed,omitempty"`
	CheckInRequired         *bool                 `json:"check_in_required,omitempty"`
}

// Values are the activity's configured condition labels/IDs, never profile
// fields or a computed eligibility claim about the caller.
type ActivityRestriction struct {
	Kind      string   `json:"kind"`
	Values    []string `json:"values"`
	Unlimited bool     `json:"unlimited"`
}

func ActivityExpansionRules(id string) (CampusReadRules, bool) {
	if id != ActivityDetailCapability {
		return CampusReadRules{}, false
	}
	return CampusReadRules{capability: id, View: "activity_detail_v1", MaxResources: 8, MaxLimit: 1, Paginated: false, Coverage: "published_visible_activity_detail_without_view_counter"}, true
}
func ValidActivityExpansionResource(id, ref string) bool {
	return id == ActivityDetailCapability && strings.HasPrefix(ref, "activity:event:") && ValidActivityTypeID(strings.TrimPrefix(ref, "activity:event:"))
}
func ActivityExpansionQueryValid(id string, q CampusQuery) bool {
	r, ok := ActivityExpansionRules(id)
	return ok && q.AccountRef != "" && r.ValidViewLimit(q.View, q.Limit) && ValidActivityExpansionResource(id, q.ResourceRef) && q.Cursor == "" && q.Query == "" && q.Path == "" && q.ItemID == "" && q.Part == "" && q.Mode == "" && !q.Unread && q.Department == "" && q.Language == "" && q.Category == "" && q.TargetYear == "" && q.Credit == "" && q.HasReview == "" && q.OrderBy == "" && q.Ascend == "" && q.TeacherTitle == "" && q.Semester == "" && q.Rating == "" && q.Period == "" && q.ActivityTypeID == "" && len(q.ChildTypeIDs) == 0 && len(q.States) == 0 && q.Date == "" && q.Begin == "" && q.End == "" && q.Month == ""
}
func ActivityExpansionMetadata() []Capability {
	return []Capability{{ID: ActivityDetailCapability, ContractVersion: "1", Title: "读取校园活动详情", Category: "development", CategoryLabel: "发展与校园参与", TaskGroup: "activities", TaskGroupLabel: "第二课堂活动与学生组织", CrossListings: []TaskPath{{"learning", "practice"}}, Service: "校园活动平台", Provider: "activity", Aliases: []string{"活动说明", "活动内容", "讲座详情"}, Description: "读取明确获准、已发布且公开可见活动的介绍、内容、状态、时间、主办方、报名起止/方式和院系/身份/年级/性别条件原值；这些是活动配置，非本人资料或报名资格保证。使用官网预览的不带detail参数接口。源站隐藏地点不返回；不含手机号、人员、自定义报名表、报名人数、名额或附件下载，不报名、收藏或签到。", DataClass: PersonalData, ExecutionRule: GrantExecution, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Operation: Read, Delivery: QueryDelivery, Credentials: []string{"JAAuthCookie"}}}
}
func ActivityExpansionSchema() map[string]any {
	condition := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"college", "education", "grade", "gender"}}, "values": map[string]any{"type": "array", "maxItems": 200, "items": map[string]any{"type": "string", "maxLength": 128}}, "unlimited": map[string]any{"type": "boolean"}}, "required": []string{"kind", "values", "unlimited"}}
	return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"introduction": map[string]any{"type": "string", "maxLength": 65536}, "content": map[string]any{"type": "string", "maxLength": 65536}, "registration_time": map[string]any{"type": "array", "minItems": 2, "maxItems": 2, "items": map[string]any{"type": "string", "maxLength": 128}}, "registration_method": map[string]any{"type": "integer", "minimum": 1, "maximum": 7}, "restrictions": map[string]any{"type": "array", "maxItems": 4, "items": condition}, "unavailable_restrictions": map[string]any{"type": "array", "maxItems": 4, "items": map[string]any{"type": "string", "enum": []string{"college", "education", "grade", "gender"}}}, "cancellation_allowed": map[string]any{"type": "boolean"}, "check_in_required": map[string]any{"type": "boolean"}}, "required": []string{"restrictions"}}
}

func ProjectActivityDetail(q CampusQuery, row CampusRecord) (CampusRecord, error) {
	if !ActivityExpansionQueryValid(ActivityDetailCapability, q) || row.Ref != q.ResourceRef || row.ResourceRef != q.ResourceRef || row.Title == "" || !activityExpansionText(row.Title, 2048) || !activityExpansionText(row.Sponsor, 2048) || !activityExpansionText(row.Location, 2048) || !activityExpansionText(row.Status, 64) || len(row.ActivityTime) != 2 || row.ActivityDetail == nil {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity detail projection")
	}
	for _, s := range row.ActivityTime {
		if s == "" || !activityExpansionText(s, 2048) {
			return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity time")
		}
	}
	v := row.ActivityDetail
	if !activityExpansionText(v.Introduction, 65536) || !activityExpansionText(v.Content, 65536) || len(v.RegistrationTime) != 0 && len(v.RegistrationTime) != 2 || v.RegistrationMethod != nil && (*v.RegistrationMethod < 1 || *v.RegistrationMethod > 7) || len(v.Restrictions) > 4 || len(v.UnavailableRestrictions) > 4 {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity detail fields")
	}
	for _, s := range v.RegistrationTime {
		if s == "" || !activityExpansionText(s, 128) {
			return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity registration time")
		}
	}
	allowed := map[string]bool{"college": true, "education": true, "grade": true, "gender": true}
	seen := map[string]bool{}
	for _, r := range v.Restrictions {
		if !allowed[r.Kind] || seen[r.Kind] || len(r.Values) > 200 || r.Unlimited != (len(r.Values) == 0) {
			return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity restrictions")
		}
		seen[r.Kind] = true
		for _, s := range r.Values {
			if s == "" || !activityExpansionText(s, 128) {
				return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity restriction value")
			}
		}
	}
	for _, kind := range v.UnavailableRestrictions {
		if !allowed[kind] || seen[kind] {
			return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid unavailable activity condition")
		}
		seen[kind] = true
	}
	if len(seen) != 4 {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Missing activity condition coverage")
	}
	if row.ActivityTypeID != "" && !ValidActivityTypeID(row.ActivityTypeID) {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity classification")
	}
	b, e := json.Marshal(v)
	if e != nil {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity detail")
	}
	var detail ActivityDetailRecord
	if json.Unmarshal(b, &detail) != nil {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid activity detail")
	}
	return CampusRecord{Ref: row.Ref, ResourceRef: row.ResourceRef, Title: row.Title, Sponsor: row.Sponsor, Location: row.Location, Status: row.Status, ActivityTypeID: row.ActivityTypeID, ActivityTime: append([]string{}, row.ActivityTime...), ActivityDetail: &detail}, nil
}
