package dekt

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// These are the exact counters consumed by the official manage view's
// formatter-ee9c370f.js. They are display statistics, never qualification rules.
type summaryItem struct{ module, title, count, duration string }
type summarySource struct {
	path  string
	items []summaryItem
}

var summarySources = []summarySource{
	{"/personalHonor/getHonor", []summaryItem{
		{"scholarship", "奖学金", "totalScholarshipNo", ""}, {"innovation", "科技创新", "totalKechuangAwardNo", ""}, {"volunteering_award", "志愿公益荣誉", "totalVolunteeringNo", ""}, {"social_practice_award", "社会实践荣誉", "totalSocialPracticeNo", ""}, {"arts_award", "文体艺术荣誉", "totalStylisticArtsNo", ""}, {"student_leader", "学生干部", "totalStudentLeaderNo", ""},
	}},
	{"/voluntaryPracticeInfo/getInfo", []summaryItem{{"volunteering", "志愿公益活动", "totalVoluntaryCount", "totalVoluntaryTime"}, {"social_practice", "实习实践", "totalSocialPracticeCount", "totalSocialPracticeTime"}}},
	{"/student/education/labor", []summaryItem{{"labor", "劳动教育", "totalLaborEducationCount", "totalLaborEducationTime"}}},
	{"/student/education/noLabor", []summaryItem{{"lecture", "讲坛讲座", "totalLectureCount", ""}, {"new_lecture", "新时代社会认知实践讲坛讲座", "totalNewLectureCount", ""}, {"cultural_activity", "文体活动", "totalCulturalActivityCount", ""}}},
}

func (x *session) summary(ctx context.Context, resource string) ([]contracts.CampusRecord, []string, error) {
	rows := []contracts.CampusRecord{}
	unavailable := []string{}
	used := 0
	for _, source := range summarySources {
		r, err := x.get(ctx, source.path)
		if err != nil {
			return nil, nil, err
		}
		used += len(r.Body)
		if used > 2<<20 {
			return nil, nil, contracts.Fail("RESPONSE_TOO_LARGE", "Second-classroom summary exceeds response budget")
		}
		raw, err := decode(r)
		if err != nil {
			return nil, nil, err
		}
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &values) != nil || values == nil {
			return nil, nil, changed()
		}
		for _, item := range source.items {
			row := contracts.CampusRecord{Ref: "dekt:summary:" + item.module, ResourceRef: resource, Module: item.module, Title: item.title}
			if v, exists := values[item.count]; exists && string(v) != "null" {
				text := scalar(v)
				count, err := strconv.Atoi(text)
				if err != nil || count < 0 || count > 1000000000 || strconv.Itoa(count) != text {
					return nil, nil, changed()
				}
				row.Count = &count
			}
			if item.duration != "" {
				value, err := memberText(values, item.duration)
				if err != nil {
					return nil, nil, err
				}
				if value != "" {
					match := durationValue.FindStringSubmatch(strings.TrimSpace(value))
					if match == nil {
						return nil, nil, changed()
					}
					row.Duration, row.DurationUnit = match[1], match[2]
				}
			}
			if row.Count == nil && row.Duration == "" {
				unavailable = append(unavailable, item.module)
				continue
			}
			rows = append(rows, row)
		}
	}
	return rows, unavailable, nil
}
