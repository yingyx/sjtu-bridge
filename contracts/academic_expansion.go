package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
)

const (
	FitnessTermsCapability        = "learning.fitness.terms"
	FitnessResultsCapability      = "learning.fitness.results"
	FitnessSwimmingCapability     = "learning.fitness.swimming"
	TimetableTermsCapability      = "learning.timetable.terms"
	TimetableSupplementCapability = "learning.timetable.supplement"
)

// AcademicRecord carries only the selected academic view. Health measurements,
// names, sex and authentication identifiers are deliberately absent.
type AcademicRecord struct {
	Kind         string `json:"kind"`
	TermID       string `json:"term_id,omitempty"`
	TermName     string `json:"term_name,omitempty"`
	Grade        string `json:"grade,omitempty"`
	Level        string `json:"level,omitempty"`
	Score        string `json:"score,omitempty"`
	RecordedAt   string `json:"recorded_at,omitempty"`
	ItemName     string `json:"item_name,omitempty"`
	ItemKey      string `json:"item_key,omitempty"`
	Result       string `json:"result,omitempty"`
	Unit         string `json:"unit,omitempty"`
	Rating       string `json:"rating,omitempty"`
	ScheduleText string `json:"schedule_text,omitempty"`
}

var fitnessTerm = regexp.MustCompile(`^fitness:term:[A-Za-z0-9_-]{1,64}$`)
var teachingTerm = regexp.MustCompile(`^teaching:term:20[0-9]{2}:[123]$`)

func AcademicCapabilityIDs() []string {
	return []string{FitnessTermsCapability, FitnessResultsCapability, FitnessSwimmingCapability, TimetableTermsCapability, TimetableSupplementCapability}
}
func IsAcademicCapability(id string) bool {
	for _, candidate := range AcademicCapabilityIDs() {
		if candidate == id {
			return true
		}
	}
	return false
}
func AcademicRules(id string) (CampusReadRules, bool) {
	r := CampusReadRules{capability: id, MaxLimit: 100, MaxResources: 8, Paginated: true}
	switch id {
	case FitnessTermsCapability:
		r.View, r.Coverage, r.MaxResources = "fitness_terms_v1", "own_fitness_published_terms_only", 1
	case FitnessResultsCapability:
		r.View, r.Coverage = "fitness_results_v1", "own_fitness_reported_results_only"
	case FitnessSwimmingCapability:
		r.View, r.Coverage, r.MaxResources = "fitness_swimming_v1", "own_reported_swimming_results_only", 1
	case TimetableTermsCapability:
		r.View, r.Coverage, r.MaxResources = "teaching_terms_v1", "own_portal_offered_term_selectors_only", 1
	case TimetableSupplementCapability:
		r.View, r.Coverage = "teaching_supplement_v1", "own_reported_practice_other_and_teaching_activity_text_only"
	default:
		return CampusReadRules{}, false
	}
	return r, true
}
func ValidAcademicResource(id, ref string) bool {
	switch id {
	case FitnessTermsCapability, FitnessSwimmingCapability:
		return ref == "fitness:self"
	case FitnessResultsCapability:
		return fitnessTerm.MatchString(ref)
	case TimetableTermsCapability:
		return ref == "teaching:self"
	case TimetableSupplementCapability:
		return teachingTerm.MatchString(ref)
	}
	return false
}
func AcademicQueryValid(id string, q CampusQuery) bool {
	r, ok := AcademicRules(id)
	if !ok || !r.ValidViewLimit(q.View, q.Limit) || !ValidAcademicResource(id, q.ResourceRef) {
		return false
	}
	canonical := CampusQuery{AccountRef: q.AccountRef, ResourceRef: q.ResourceRef, View: q.View, Limit: q.Limit, Cursor: q.Cursor}
	a, _ := json.Marshal(q)
	b, _ := json.Marshal(canonical)
	return bytes.Equal(a, b)
}
func AcademicFields(id string) []string {
	switch id {
	case FitnessTermsCapability, TimetableTermsCapability:
		return []string{"kind", "term_id", "term_name"}
	case FitnessResultsCapability:
		return []string{"kind", "term_id", "term_name", "grade", "level", "score", "recorded_at", "item_name", "item_key", "result", "unit", "rating"}
	case FitnessSwimmingCapability:
		return []string{"kind", "term_name", "result", "recorded_at"}
	case TimetableSupplementCapability:
		return []string{"kind", "term_id", "term_name", "schedule_text"}
	}
	return nil
}
func AcademicSchema(id string) map[string]any {
	props := map[string]any{}
	for _, field := range AcademicFields(id) {
		props[field] = map[string]any{"type": "string", "minLength": 1, "maxLength": 2048}
	}
	kinds, required := []string{"term"}, []string{"kind", "term_id", "term_name"}
	if id == FitnessResultsCapability {
		kinds = []string{"summary", "item"}
	}
	if id == FitnessSwimmingCapability {
		kinds, required = []string{"swimming"}, []string{"kind", "term_name"}
		props["result"] = map[string]any{"type": "string", "enum": []string{"0", "1"}}
	}
	if id == TimetableSupplementCapability {
		kinds = []string{"practice", "other", "teaching_activity"}
		required = append(required, "schedule_text")
	}
	props["kind"] = map[string]any{"type": "string", "enum": kinds}
	return map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": required}
}
func AcademicMetadata() []Capability {
	titles := []string{"本人体测可查学期", "本人体测正式成绩", "本人游泳达标成绩"}
	descriptions := []string{"读取运动健康门户为本人提供的体测学期和源ID，成绩按所选学期另行授权。", "读取指定获准体测学期的总评、等级、得分和项目结果，保持官方原值，不输出体征测量或推断整体修业/毕业资格。", "读取运动健康门户提供的本人游泳测试结果与学期；0/1保持源值，不推断整体体育修业达标。"}
	out := []Capability{}
	for i, id := range []string{FitnessTermsCapability, FitnessResultsCapability, FitnessSwimmingCapability} {
		out = append(out, Capability{ID: id, ContractVersion: "1", Title: titles[i], Category: "learning", CategoryLabel: "学习与教学", TaskGroup: "requirements", TaskGroupLabel: "培养与修业", Service: "交大运动", Aliases: []string{titles[i]}, Keywords: []string{"体测", "体育", "游泳", "运动健康"}, Description: descriptions[i], DataClass: PersonalData, ExecutionRule: GrantExecution, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Operation: Read, Delivery: QueryDelivery, Credentials: []string{"JAAuthCookie"}, Provider: "fitness"})
	}
	out = append(out, Capability{ID: TimetableTermsCapability, ContractVersion: "1", Title: "本人教务可选学期", Category: "learning", CategoryLabel: "学习与教学", TaskGroup: "schedule", TaskGroupLabel: "教学安排", Service: "教学信息服务网", Aliases: []string{"可查学期"}, Keywords: []string{"课表", "学期", "教务"}, Description: "读取已认证课表页面提供的学年与学期选择组合，保留源标签；可选组合不证明该学期已有排课。夏季学期资源以3标识，实际数据能力的支持范围另行核对。", DataClass: PersonalData, ExecutionRule: GrantExecution, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Operation: Read, Delivery: QueryDelivery, Credentials: []string{"JAAuthCookie"}, Provider: "teaching"})
	out = append(out, Capability{ID: TimetableSupplementCapability, ContractVersion: "1", Title: "本人实践与其他教学安排", Category: "learning", CategoryLabel: "学习与教学", TaskGroup: "schedule", TaskGroupLabel: "教学安排", Service: "教学信息服务网", Aliases: []string{"实践课表", "教学环节"}, Keywords: []string{"课表", "实践课", "教学环节", "教务"}, Description: "读取指定本人教务学期的实践、其他课程及教学环节安排，按官网显示格式转为纯文本；不推算日期、假期或调休，不扩展常规课表授权。", DataClass: PersonalData, ExecutionRule: GrantExecution, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Operation: Read, Delivery: QueryDelivery, Credentials: []string{"JAAuthCookie"}, Provider: "teaching"})
	return out
}
func AcademicTermID(ref string) string {
	if fitnessTerm.MatchString(ref) {
		return strings.TrimPrefix(ref, "fitness:term:")
	}
	return ""
}

// ProjectAcademic rebuilds a fixed view at the Engine boundary. Upstream health
// measurements and another view's fields are never copied into the result.
func ProjectAcademic(id string, q CampusQuery, row CampusRecord) (CampusRecord, error) {
	fail := func() (CampusRecord, error) {
		return CampusRecord{}, Fail("UPSTREAM_CHANGED", "Academic record violates the selected view")
	}
	if !AcademicQueryValid(id, q) || row.ResourceRef != q.ResourceRef || row.Title == "" || !ValidStudentRecordText(row.Title) || row.Academic == nil {
		return fail()
	}
	in := row.Academic
	out := &AcademicRecord{Kind: in.Kind, TermName: in.TermName}
	if in.TermName == "" || !ValidStudentRecordText(in.TermName) {
		return fail()
	}
	switch id {
	case FitnessTermsCapability, TimetableTermsCapability:
		validTerm := AcademicTermID("fitness:term:"+in.TermID) != ""
		if id == TimetableTermsCapability {
			validTerm = teachingTerm.MatchString(in.TermID)
		}
		if in.Kind != "term" || !validTerm {
			return fail()
		}
		out.TermID = in.TermID
	case FitnessResultsCapability:
		if in.Kind != "summary" && in.Kind != "item" {
			return fail()
		}
		if in.TermID != AcademicTermID(q.ResourceRef) || in.TermID == "" {
			return fail()
		}
		out.TermID = in.TermID
		out.Score = in.Score
		out.RecordedAt = in.RecordedAt
		if in.Kind == "summary" {
			if in.Grade == "" && in.Level == "" && in.Score == "" && in.RecordedAt == "" {
				return fail()
			}
			out.Grade, out.Level = in.Grade, in.Level
		} else {
			if in.ItemName == "" || in.ItemKey == "" || FitnessMeasurement(in.ItemKey, in.ItemName) {
				return fail()
			}
			out.ItemName, out.ItemKey, out.Rating = in.ItemName, in.ItemKey, in.Rating
			if FitnessPerformanceResult(in.ItemKey) {
				out.Result, out.Unit = in.Result, in.Unit
			}
		}
	case FitnessSwimmingCapability:
		if in.Kind != "swimming" || (in.Result != "" && in.Result != "0" && in.Result != "1") {
			return fail()
		}
		out.Result, out.RecordedAt = in.Result, in.RecordedAt
	case TimetableSupplementCapability:
		if (in.Kind != "practice" && in.Kind != "other" && in.Kind != "teaching_activity") || in.TermID != q.ResourceRef || in.ScheduleText == "" {
			return fail()
		}
		out.TermID, out.ScheduleText = in.TermID, in.ScheduleText
	default:
		return fail()
	}
	for _, text := range []string{out.Grade, out.Level, out.Score, out.RecordedAt, out.ItemName, out.ItemKey, out.Result, out.Unit, out.Rating, out.ScheduleText} {
		if !ValidStudentRecordText(text) {
			return fail()
		}
	}
	projected := CampusRecord{ResourceRef: q.ResourceRef, Title: row.Title, Academic: out}
	b, _ := json.Marshal(projected)
	sum := sha256.Sum256(b)
	prefix := "fitness:record:"
	if id == TimetableTermsCapability {
		prefix = "teaching:term-option:"
	}
	if id == TimetableSupplementCapability {
		prefix = "teaching:supplement:"
	}
	expected := prefix + hex.EncodeToString(sum[:])
	if row.Ref != expected {
		return fail()
	}
	projected.Ref = expected
	return projected, nil
}

// The current first-party score component explicitly identifies these exercise
// results. Unknown new keys expose their score/rating only, never raw measures.
func FitnessPerformanceResult(key string) bool {
	switch key {
	case "RangeOfMotion", "PushUp", "grip", "SitUp":
		return true
	}
	return false
}
func FitnessMeasurement(key, name string) bool {
	for _, value := range []string{key, name} {
		fold := strings.ToLower(value)
		for _, part := range []string{"height", "weight", "bmi", "bodyfat", "身高", "体重", "体脂"} {
			if strings.Contains(fold, part) {
				return true
			}
		}
	}
	return false
}
