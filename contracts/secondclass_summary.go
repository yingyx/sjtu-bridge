package contracts

import (
	"regexp"
	"strings"
)

const SecondClassSummaryCapability = "development.secondclass.summary"

var secondClassDuration = regexp.MustCompile(`^[0-9]{1,12}(?:\.[0-9]{1,9})?$`)

var secondClassSummaryTitles = map[string]string{
	"scholarship": "奖学金", "innovation": "科技创新", "volunteering_award": "志愿公益荣誉", "social_practice_award": "社会实践荣誉", "arts_award": "文体艺术荣誉", "student_leader": "学生干部",
	"volunteering": "志愿公益活动", "social_practice": "实习实践", "labor": "劳动教育", "lecture": "讲坛讲座", "new_lecture": "新时代社会认知实践讲坛讲座", "cultural_activity": "文体活动",
}

func SecondClassSummaryModules() []string {
	return []string{"scholarship", "innovation", "volunteering_award", "social_practice_award", "arts_award", "student_leader", "volunteering", "social_practice", "labor", "lecture", "new_lecture", "cultural_activity"}
}

func SecondClassSummaryRules(id string) (CampusReadRules, bool) {
	if id != SecondClassSummaryCapability {
		return CampusReadRules{}, false
	}
	return CampusReadRules{capability: id, View: "secondclass_summary_v1", MaxResources: 1, MaxLimit: 50, Paginated: true, Coverage: "official_own_secondclass_summary_not_qualification"}, true
}

func ValidSecondClassSummaryResource(id, ref string) bool {
	return id == SecondClassSummaryCapability && ref == "dekt:summary:self"
}

func SecondClassSummaryQueryValid(id string, q CampusQuery) bool {
	r, ok := SecondClassSummaryRules(id)
	return ok && q.AccountRef != "" && r.ValidViewLimit(q.View, q.Limit) && ValidSecondClassSummaryResource(id, q.ResourceRef) && q.Query == "" && q.Path == "" && q.ItemID == "" && q.Part == "" && q.Mode == "" && !q.Unread && q.Department == "" && q.Language == "" && q.Category == "" && q.TargetYear == "" && q.Credit == "" && q.HasReview == "" && q.OrderBy == "" && q.Ascend == "" && q.TeacherTitle == "" && q.Semester == "" && q.Rating == "" && q.Period == "" && q.ActivityTypeID == "" && len(q.ChildTypeIDs) == 0 && len(q.States) == 0 && q.Date == "" && q.Begin == "" && q.End == "" && q.Month == ""
}

func SecondClassSummaryMetadata() []Capability {
	return []Capability{{ID: SecondClassSummaryCapability, ContractVersion: "1", Title: "查询第二课堂统计汇总", Category: "development", CategoryLabel: "发展与校园参与", TaskGroup: "activities", TaskGroupLabel: "第二课堂活动与学生组织", CrossListings: []TaskPath{{"learning", "practice"}}, Service: "第二课堂成绩单", Provider: "dekt", Aliases: []string{"第二课堂时长", "成长记录汇总", "劳动教育汇总"}, Description: "读取本人官网明确提供的荣誉次数、志愿公益/实习实践/劳动教育次数与时长、讲座及文体活动次数。缺失字段不作为零；汇总不等于达标或打印资格，不更改展示设置或生成打印件。", DataClass: PersonalData, ExecutionRule: GrantExecution, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Operation: Read, Delivery: QueryDelivery, Credentials: []string{"JAAuthCookie"}}}
}

func ProjectSecondClassSummary(q CampusQuery, row CampusRecord) (CampusRecord, error) {
	title, ok := secondClassSummaryTitles[row.Module]
	if !SecondClassSummaryQueryValid(SecondClassSummaryCapability, q) || !ok || row.Title != title || row.ResourceRef != q.ResourceRef || row.Ref != "dekt:summary:"+row.Module || row.Count == nil && row.Duration == "" || row.Count != nil && (*row.Count < 0 || *row.Count > 1000000000) || row.Duration != "" && !secondClassDuration.MatchString(row.Duration) || len(row.DurationUnit) > 16 || !activityExpansionText(row.DurationUnit, 16) || row.Duration == "" && row.DurationUnit != "" || strings.TrimSpace(row.Duration) != row.Duration {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Invalid second-classroom summary projection")
	}
	out := CampusRecord{Ref: row.Ref, ResourceRef: q.ResourceRef, Module: row.Module, Title: title, Duration: row.Duration, DurationUnit: row.DurationUnit}
	if row.Count != nil {
		count := *row.Count
		out.Count = &count
	}
	return out, nil
}
