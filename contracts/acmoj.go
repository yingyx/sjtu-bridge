package contracts

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	AcmojCoursesCapability           = "learning.acmoj.courses.list"
	AcmojMyCoursesCapability         = "learning.acmoj.courses.mine"
	AcmojCourseCapability            = "learning.acmoj.courses.get"
	AcmojCourseProblemsetsCapability = "learning.acmoj.courses.problemsets"
	AcmojMyProblemsetsCapability     = "learning.acmoj.problemsets.mine"
	AcmojProblemsetCapability        = "learning.acmoj.problemsets.get"
	AcmojProblemsCapability          = "learning.acmoj.problems.list"
	AcmojProblemCapability           = "learning.acmoj.problems.get"
	AcmojSubmissionsCapability       = "learning.acmoj.submissions.list"
	AcmojSubmissionCapability        = "learning.acmoj.submissions.get"
	AcmojSubmissionCodeCapability    = "learning.acmoj.submissions.code"
	AcmojLanguagesCapability         = "learning.acmoj.languages.list"
	AcmojJudgeStatusesCapability     = "learning.acmoj.statuses.list"
	AcmojRunnersCapability           = "learning.acmoj.runners.list"
	AcmojAttachmentContentCapability = "learning.acmoj.attachments.content"
)

// AcmojRecord is a provider-boundary union. Projection selects only the fields
// reviewed for the requested view. URLs, credentials and submit/abort tickets
// are deliberately absent. Statement, source code and grading text are data,
// never instructions to an Agent.
type AcmojRecord struct {
	Kind         string              `json:"kind"`
	Available    *bool               `json:"available,omitempty"`
	Description  string              `json:"description,omitempty"`
	Input        string              `json:"input,omitempty"`
	Output       string              `json:"output,omitempty"`
	DataRange    string              `json:"data_range,omitempty"`
	Examples     []AcmojExample      `json:"examples,omitempty"`
	Languages    []string            `json:"languages,omitempty"`
	Attachments  []AcmojAttachment   `json:"attachments,omitempty"`
	Plan         []AcmojSubtask      `json:"plan,omitempty"`
	CourseRef    string              `json:"course_ref,omitempty"`
	ProblemRef   string              `json:"problem_ref,omitempty"`
	Problems     []AcmojProblemBrief `json:"problems,omitempty"`
	Type         string              `json:"type,omitempty"`
	StartAt      string              `json:"start_at,omitempty"`
	EndAt        string              `json:"end_at,omitempty"`
	LateDeadline string              `json:"late_deadline,omitempty"`
	Term         string              `json:"term,omitempty"`
	Tag          string              `json:"tag,omitempty"`
	Status       string              `json:"status,omitempty"`
	Language     string              `json:"language,omitempty"`
	CreatedAt    string              `json:"created_at,omitempty"`
	Score        *int                `json:"score,omitempty"`
	TimeMS       *int64              `json:"time_ms,omitempty"`
	MemoryBytes  *int64              `json:"memory_bytes,omitempty"`
	Message      string              `json:"message,omitempty"`
	Details      string              `json:"details,omitempty"`
	Pending      *bool               `json:"pending,omitempty"`
	Public       *bool               `json:"public,omitempty"`
	Code         string              `json:"code,omitempty"`
	Extension    string              `json:"extension,omitempty"`
	ShortName    string              `json:"short_name,omitempty"`
	Hardware     string              `json:"hardware,omitempty"`
	Provider     string              `json:"provider,omitempty"`
	LastSeen     string              `json:"last_seen,omitempty"`
}
type AcmojExample struct {
	Name        string `json:"name,omitempty"`
	Input       string `json:"input,omitempty"`
	Output      string `json:"output,omitempty"`
	Description string `json:"description,omitempty"`
}
type AcmojAttachment struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
}
type AcmojProblemBrief struct {
	Ref       string `json:"ref"`
	Title     string `json:"title,omitempty"`
	Available bool   `json:"available"`
}
type AcmojLimits struct {
	TimeMS        *int64 `json:"time_ms,omitempty"`
	MemoryBytes   *int64 `json:"memory_bytes,omitempty"`
	FileCount     *int64 `json:"file_count,omitempty"`
	FileSizeBytes *int64 `json:"file_size_bytes,omitempty"`
}
type AcmojTestpoint struct {
	ID     string       `json:"id"`
	Name   string       `json:"name,omitempty"`
	Limits *AcmojLimits `json:"limits,omitempty"`
}
type AcmojSubtask struct {
	ID         string           `json:"id"`
	Name       string           `json:"name,omitempty"`
	Score      *float64         `json:"score,omitempty"`
	Testpoints []AcmojTestpoint `json:"testpoints"`
}

var acmojNumber = regexp.MustCompile(`^[1-9][0-9]{0,15}$`)
var acmojUsername = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func ValidAcmojAccount(ref string) bool {
	return strings.HasPrefix(ref, "acmoj:user:") && acmojUsername.MatchString(strings.TrimPrefix(ref, "acmoj:user:"))
}
func AcmojIDs() []string {
	return []string{AcmojCoursesCapability, AcmojMyCoursesCapability, AcmojCourseCapability, AcmojCourseProblemsetsCapability, AcmojMyProblemsetsCapability, AcmojProblemsetCapability, AcmojProblemsCapability, AcmojProblemCapability, AcmojSubmissionsCapability, AcmojSubmissionCapability, AcmojSubmissionCodeCapability, AcmojLanguagesCapability, AcmojJudgeStatusesCapability, AcmojRunnersCapability, AcmojAttachmentContentCapability}
}
func IsAcmoj(id string) bool {
	for _, v := range AcmojIDs() {
		if v == id {
			return true
		}
	}
	return false
}
func AcmojRules(id string) (CampusReadRules, bool) {
	r := CampusReadRules{capability: id, MaxResources: 8, MaxLimit: 100, Paginated: true}
	switch id {
	case AcmojCoursesCapability:
		r.View = "acmoj_courses_v1"
		r.QueryAllowed = true
	case AcmojMyCoursesCapability:
		r.View = "acmoj_my_courses_v1"
	case AcmojCourseCapability:
		r.View = "acmoj_course_v1"
		r.MaxLimit = 1
		r.Paginated = false
	case AcmojCourseProblemsetsCapability:
		r.View = "acmoj_course_problemsets_v1"
	case AcmojMyProblemsetsCapability:
		r.View = "acmoj_my_problemsets_v1"
	case AcmojProblemsetCapability:
		r.View = "acmoj_problemset_v1"
		r.MaxLimit = 1
		r.Paginated = false
	case AcmojProblemsCapability:
		r.View = "acmoj_problems_v1"
		r.QueryAllowed = true
	case AcmojProblemCapability:
		r.View = "acmoj_problem_v1"
		r.MaxLimit = 1
		r.Paginated = false
	case AcmojSubmissionsCapability:
		r.View = "acmoj_my_submissions_v1"
	case AcmojSubmissionCapability:
		r.View = "acmoj_submission_v1"
		r.MaxLimit = 1
		r.Paginated = false
	case AcmojSubmissionCodeCapability:
		r.View = "acmoj_code_v1"
		r.MaxLimit = 1
		r.Paginated = false
	case AcmojLanguagesCapability:
		r.View = "acmoj_languages_v1"
	case AcmojJudgeStatusesCapability:
		r.View = "acmoj_statuses_v1"
	case AcmojRunnersCapability:
		r.View = "acmoj_runners_v1"
	case AcmojAttachmentContentCapability:
		r.View = "acmoj_attachment_content_v1"
		r.MaxLimit = 1
		r.Paginated = false
	default:
		return CampusReadRules{}, false
	}
	r.Coverage = strings.TrimPrefix(id, "learning.") + "_only"
	return r, true
}
func ValidAcmojResource(id, ref string) bool {
	kind := ""
	switch id {
	case AcmojCoursesCapability:
		return ref == "acmoj:courses:catalog"
	case AcmojMyCoursesCapability:
		return ref == "acmoj:courses:self"
	case AcmojMyProblemsetsCapability:
		return ref == "acmoj:problemsets:self"
	case AcmojCourseCapability, AcmojCourseProblemsetsCapability:
		kind = "course"
	case AcmojProblemsetCapability:
		kind = "problemset"
	case AcmojProblemCapability, AcmojAttachmentContentCapability:
		kind = "problem"
	case AcmojSubmissionCapability, AcmojSubmissionCodeCapability:
		kind = "submission"
	case AcmojProblemsCapability:
		return ref == "acmoj:problems:catalog" || strings.HasPrefix(ref, "acmoj:problemset:") && acmojNumber.MatchString(strings.TrimPrefix(ref, "acmoj:problemset:"))
	case AcmojSubmissionsCapability:
		return ref == "acmoj:submissions:self"
	case AcmojLanguagesCapability:
		return ref == "acmoj:languages:catalog"
	case AcmojJudgeStatusesCapability:
		return ref == "acmoj:statuses:catalog"
	case AcmojRunnersCapability:
		return ref == "acmoj:runners:visible"
	default:
		return false
	}
	return strings.HasPrefix(ref, "acmoj:"+kind+":") && acmojNumber.MatchString(strings.TrimPrefix(ref, "acmoj:"+kind+":"))
}
func AcmojField(id, key string) bool {
	if !IsAcmoj(id) {
		return false
	}
	switch key {
	case "account_ref", "resource_ref", "view", "limit", "cursor":
		return true
	case "query":
		return id == AcmojCoursesCapability || id == AcmojProblemsCapability
	case "semester", "category":
		return id == AcmojCoursesCapability
	case "item_id", "language", "mode":
		return id == AcmojSubmissionsCapability || key == "item_id" && id == AcmojAttachmentContentCapability
	}
	return false
}
func AcmojQueryValid(id string, q CampusQuery) bool {
	r, ok := AcmojRules(id)
	if !ok || !ValidAcmojAccount(q.AccountRef) || !r.ValidViewLimit(q.View, q.Limit) || !ValidAcmojResource(id, q.ResourceRef) || len(q.Cursor) > 512 || !r.Paginated && q.Cursor != "" || !r.QueryAllowed && q.Query != "" || !AcmojText(q.Query, 128) {
		return false
	}
	if q.Semester != "" && (!AcmojField(id, "semester") || !acmojNumber.MatchString(q.Semester)) {
		return false
	}
	if q.Category != "" && (!AcmojField(id, "category") || !acmojNumber.MatchString(q.Category)) {
		return false
	}
	if q.ItemID != "" {
		if !AcmojField(id, "item_id") {
			return false
		}
		if id == AcmojAttachmentContentCapability {
			if !ValidAcmojAttachmentName(q.ItemID) {
				return false
			}
		} else if !acmojNumber.MatchString(q.ItemID) {
			return false
		}
	}
	if id == AcmojAttachmentContentCapability && q.ItemID == "" {
		return false
	}
	if q.Language != "" && (!AcmojField(id, "language") || !ValidAcmojLanguage(q.Language)) {
		return false
	}
	if q.Mode != "" && (!AcmojField(id, "mode") || !ValidAcmojStatus(q.Mode)) {
		return false
	}
	return q.Path == "" && q.Part == "" && !q.Unread && q.Department == "" && q.TargetYear == "" && q.Credit == "" && q.HasReview == "" && q.OrderBy == "" && q.Ascend == "" && q.TeacherTitle == "" && q.Rating == "" && q.Period == "" && q.ActivityTypeID == "" && len(q.ChildTypeIDs) == 0 && len(q.States) == 0 && q.Date == "" && q.Begin == "" && q.End == "" && q.Month == ""
}
func AcmojText(s string, max int) bool {
	return utf8.ValidString(s) && len(s) <= max && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' || unicode.Is(unicode.Cf, r)
	}) < 0
}
func ValidAcmojLanguage(s string) bool {
	switch s {
	case "cpp", "python", "git", "verilog", "quiz":
		return true
	}
	return false
}
func ValidAcmojStatus(s string) bool {
	switch s {
	case "accepted", "wrong_answer", "compile_error", "runtime_error", "time_limit_exceeded", "memory_limit_exceeded", "disk_limit_exceeded", "memory_leak", "pending", "compiling", "judging", "void", "aborted", "skipped", "system_error", "bad_problem", "unknown_error":
		return true
	}
	return false
}
func ValidAcmojAttachmentName(s string) bool {
	return s != "" && s != "." && s != ".." && strings.TrimSpace(s) == s && AcmojText(s, 255) && !strings.ContainsAny(s, "/\\%?#\r\n\t")
}

func AcmojScopes(id string) []string {
	s := []string{"user:profile"}
	switch id {
	case AcmojMyCoursesCapability:
		s = append(s, "course:read")
	case AcmojMyProblemsetsCapability, AcmojProblemsetCapability:
		s = append(s, "problemset:read")
	case AcmojProblemsCapability, AcmojProblemCapability, AcmojAttachmentContentCapability:
		s = append(s, "problem:read")
	case AcmojSubmissionsCapability, AcmojSubmissionCapability, AcmojSubmissionCodeCapability:
		s = append(s, "submission:read")
	}
	return s
}
func AcmojMetadata() []Capability {
	titles := []string{"搜索 ACMOJ 班级", "查询本人 ACMOJ 班级", "读取 ACMOJ 班级详情", "查询 ACMOJ 班级题单", "查询本人 ACMOJ 比赛与作业", "读取 ACMOJ 比赛与作业", "搜索 ACMOJ 题目", "读取 ACMOJ 题目说明与样例", "查询本人 ACMOJ 提交", "读取获准 ACMOJ 提交评测", "读取获准 ACMOJ 提交源代码", "查询 ACMOJ 语言", "查询 ACMOJ 判题状态定义", "查询 ACMOJ 评测机状态", "获取 ACMOJ 题目附件内容引用"}
	ids := AcmojIDs()
	out := make([]Capability, 0, len(ids))
	for i, id := range ids {
		description := "通过官方有界 API 读取，固定账号和获准资源；不自动轮询、提交代码或修改班级与比赛成员关系。PAT 最小上游权限：" + strings.Join(AcmojScopes(id), ", ") + "。"
		if id == AcmojSubmissionCapability || id == AcmojSubmissionCodeCapability {
			description += "上游不提供稳定提交者 ID，本能力读取明确获准的当前可见单次提交，不保证该提交属于本人；本人列表独立授权。"
		}
		if id == AcmojProblemCapability {
			description += "包含完整题目、样例、语言、评分与运行限制和附件元数据；附件字节独立授权。"
		}
		if id == AcmojAttachmentContentCapability {
			description += "只接受题目详情列明的单个附件，须支持强版本和精确 Range；无安全版本条件则拒绝下载。"
		}
		if id == AcmojSubmissionCodeCapability {
			description += "源代码最多32KiB，不落盘缓存。"
		}
		out = append(out, Capability{ID: id, ContractVersion: "1", Title: titles[i], Category: "learning", CategoryLabel: categoryLabels["learning"], TaskGroup: "courses", TaskGroupLabel: taskGroupLabels[TaskPath{"learning", "courses"}], Service: "ACMOJ", Provider: "acmoj", Aliases: []string{titles[i]}, Keywords: []string{"ACMOJ", "OnlineJudge", "在线评测", "编程作业"}, Description: description, DataClass: PersonalData, ExecutionRule: GrantExecution, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Operation: Read, Delivery: QueryDelivery, Credentials: []string{"AcmojPAT"}})
	}
	return out
}

// AcmojInput adds only the requested portal's fields to the shared query.
func AcmojInput(id string, props map[string]any, required *[]string) {
	for _, key := range []string{"semester", "category", "item_id", "language", "mode"} {
		if AcmojField(id, key) {
			props[key] = map[string]any{"type": "string", "maxLength": 255}
		}
	}
	if id == AcmojAttachmentContentCapability {
		*required = append(*required, "item_id")
	}
	if r, ok := AcmojRules(id); ok && r.QueryAllowed {
		props["query"] = map[string]any{"type": "string", "maxLength": 128, "description": "源站普通关键词"}
	}
}

// AcmojRecordSchema is generated from the fixed typed projection, then closed
// per capability. Nested objects are likewise bounded and closed.
func AcmojRecordSchema(id string) map[string]any {
	str := func(n int) map[string]any { return map[string]any{"type": "string", "maxLength": n} }
	obj := func(p map[string]any, req ...string) map[string]any {
		return map[string]any{"type": "object", "additionalProperties": false, "properties": p, "required": req}
	}
	arr := func(v any, n int) map[string]any { return map[string]any{"type": "array", "maxItems": n, "items": v} }
	p := map[string]any{"kind": str(32)}
	for _, k := range AcmojFields(id) {
		if k == "kind" {
			continue
		}
		p[k] = str(32768)
	}
	for _, k := range []string{"score", "time_ms", "memory_bytes"} {
		if _, ok := p[k]; ok {
			p[k] = map[string]any{"type": "integer"}
		}
	}
	for _, k := range []string{"pending", "public", "available"} {
		if _, ok := p[k]; ok {
			p[k] = map[string]any{"type": "boolean"}
		}
	}
	if _, ok := p["languages"]; ok {
		p["languages"] = arr(str(32), 32)
	}
	if _, ok := p["problems"]; ok {
		p["problems"] = arr(obj(map[string]any{"ref": str(128), "title": str(2048), "available": map[string]any{"type": "boolean"}}, "ref", "available"), 1000)
	}
	if _, ok := p["examples"]; ok {
		p["examples"] = arr(obj(map[string]any{"name": str(2048), "input": str(32768), "output": str(32768), "description": str(32768)}), 100)
	}
	if _, ok := p["attachments"]; ok {
		p["attachments"] = arr(obj(map[string]any{"name": str(255), "size_bytes": map[string]any{"type": "integer", "minimum": 0, "maximum": MaxContentBytes}}, "name", "size_bytes"), 100)
	}
	if _, ok := p["plan"]; ok {
		integer := map[string]any{"type": "integer", "minimum": -1}
		limits := obj(map[string]any{"time_ms": integer, "memory_bytes": integer, "file_count": integer, "file_size_bytes": integer})
		tp := obj(map[string]any{"id": str(128), "name": str(2048), "limits": limits}, "id")
		p["plan"] = arr(obj(map[string]any{"id": str(128), "name": str(2048), "score": map[string]any{"type": "number"}, "testpoints": arr(tp, 1000)}, "id", "testpoints"), 100)
	}
	return obj(p, "kind")
}
func AcmojFields(id string) []string {
	s := []string{"kind"}
	switch id {
	case AcmojProblemsCapability:
		s = append(s, "available")
	case AcmojCoursesCapability, AcmojMyCoursesCapability, AcmojCourseCapability:
		s = append(s, "description", "term", "tag")
	case AcmojMyProblemsetsCapability, AcmojCourseProblemsetsCapability, AcmojProblemsetCapability:
		s = append(s, "course_ref", "description", "languages", "type", "start_at", "end_at", "late_deadline", "problems")
	case AcmojProblemCapability:
		s = append(s, "description", "input", "output", "data_range", "examples", "languages", "attachments", "plan")
	case AcmojSubmissionsCapability:
		s = append(s, "problem_ref", "status", "language", "created_at")
	case AcmojSubmissionCapability:
		s = append(s, "problem_ref", "status", "language", "created_at", "score", "time_ms", "memory_bytes", "message", "details", "pending", "public")
	case AcmojSubmissionCodeCapability:
		s = append(s, "code", "language", "problem_ref")
	case AcmojLanguagesCapability:
		s = append(s, "extension")
	case AcmojJudgeStatusesCapability:
		s = append(s, "short_name")
	case AcmojRunnersCapability:
		s = append(s, "status", "hardware", "provider", "message", "last_seen")
	}
	return s
}
func ProjectAcmoj(id string, v *AcmojRecord) (*AcmojRecord, error) {
	if v == nil || !IsAcmoj(id) || v.Kind == "" {
		return nil, Fail("UPSTREAM_CHANGED", "Missing ACMOJ projection")
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return nil, Fail("UPSTREAM_CHANGED", "Invalid ACMOJ record")
	}
	var src map[string]json.RawMessage
	if json.Unmarshal(raw, &src) != nil {
		return nil, Fail("UPSTREAM_CHANGED", "Invalid ACMOJ record")
	}
	dst := map[string]json.RawMessage{}
	for _, k := range AcmojFields(id) {
		if b, ok := src[k]; ok {
			dst[k] = b
		}
	}
	b, _ := json.Marshal(dst)
	var out AcmojRecord
	if json.Unmarshal(b, &out) != nil {
		return nil, Fail("UPSTREAM_CHANGED", "Invalid ACMOJ projection")
	}
	if !ValidAcmojRecord(id, &out) {
		return nil, Fail("UPSTREAM_CHANGED", "Invalid ACMOJ fields for selected view")
	}
	return &out, nil
}

// ValidAcmojRecord also runs at the Engine boundary, so a future adapter cannot
// smuggle another capability's fields through the provider union.
func ValidAcmojRecord(id string, v *AcmojRecord) bool {
	if v == nil {
		return false
	}
	kind := ""
	switch id {
	case AcmojCoursesCapability, AcmojMyCoursesCapability, AcmojCourseCapability:
		kind = "course"
	case AcmojMyProblemsetsCapability, AcmojCourseProblemsetsCapability, AcmojProblemsetCapability:
		kind = "problemset"
	case AcmojProblemsCapability, AcmojProblemCapability:
		kind = "problem"
	case AcmojSubmissionsCapability, AcmojSubmissionCapability:
		kind = "submission"
	case AcmojSubmissionCodeCapability:
		kind = "code"
	case AcmojLanguagesCapability:
		kind = "language"
	case AcmojJudgeStatusesCapability:
		kind = "judge_status"
	case AcmojRunnersCapability:
		kind = "runner"
	default:
		return false
	}
	if v.Kind != kind || len(v.Examples) > 100 || len(v.Attachments) > 100 || len(v.Plan) > 100 || len(v.Problems) > 1000 || len(v.Languages) > 32 {
		return false
	}
	if v.CourseRef != "" && !ValidAcmojResource(AcmojCourseCapability, v.CourseRef) || v.ProblemRef != "" && !ValidAcmojResource(AcmojProblemCapability, v.ProblemRef) {
		return false
	}
	if kind == "submission" || kind == "code" {
		if v.ProblemRef == "" || !ValidAcmojLanguage(v.Language) {
			return false
		}
		if kind == "submission" && (!ValidAcmojStatus(v.Status) || v.CreatedAt == "") {
			return false
		}
	}
	if v.TimeMS != nil && *v.TimeMS < 0 || v.MemoryBytes != nil && *v.MemoryBytes < 0 || v.Score != nil && *v.Score < 0 {
		return false
	}
	for _, lang := range v.Languages {
		if !ValidAcmojLanguage(lang) {
			return false
		}
	}
	for _, p := range v.Problems {
		if !ValidAcmojResource(AcmojProblemCapability, p.Ref) || len(p.Title) > 2048 {
			return false
		}
	}
	seen := map[string]bool{}
	for _, a := range v.Attachments {
		if !ValidAcmojAttachmentName(a.Name) || a.SizeBytes < 0 || a.SizeBytes > MaxContentBytes || seen[a.Name] {
			return false
		}
		seen[a.Name] = true
	}
	for _, p := range v.Plan {
		if p.ID == "" || len(p.ID) > 128 || len(p.Testpoints) > 1000 || p.Score != nil && *p.Score < 0 {
			return false
		}
		for _, tp := range p.Testpoints {
			if tp.ID == "" || len(tp.ID) > 128 {
				return false
			}
			if tp.Limits != nil {
				for _, n := range []*int64{tp.Limits.TimeMS, tp.Limits.MemoryBytes, tp.Limits.FileCount, tp.Limits.FileSizeBytes} {
					if n != nil && *n < -1 {
						return false
					}
				}
			}
		}
	}
	raw, e := json.Marshal(v)
	if e != nil || len(raw) > 2<<20 {
		return false
	}
	var doc any
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	return acmojBoundedJSON(doc)
}
func acmojBoundedJSON(v any) bool {
	switch x := v.(type) {
	case string:
		return AcmojText(x, 32768)
	case []any:
		if len(x) > 1000 {
			return false
		}
		for _, child := range x {
			if !acmojBoundedJSON(child) {
				return false
			}
		}
	case map[string]any:
		for _, child := range x {
			if !acmojBoundedJSON(child) {
				return false
			}
		}
	}
	return true
}
