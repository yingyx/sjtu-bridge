package mcp

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yingyx/sjtu-bridge/contracts"
)

// Prompt arguments describe the user's task. No business requests, account
// selection or discovery are performed while listing or rendering prompts.
func addTaskPrompts(server *sdk.Server, focus string) {
	course := &sdk.PromptArgument{Name: "course", Title: "课程", Description: "课程名称、代码或其他可用于区分同名课的线索"}
	if focus != "study" {
		registerTask(server, &sdk.Prompt{Name: "weekly_agenda", Title: "整理一周课表与作业截止时间",
			Description: "按上海时间整理指定周。可限定作业所属课程，默认本周。",
			Arguments: []*sdk.PromptArgument{
				{Name: "date", Title: "目标日期", Description: "目标周内任意一天，格式 YYYY-MM-DD，默认上海时间今天"},
				{Name: "term_week", Title: "学期与教学周", Description: "已知的学期和教学周，仍需核对适用范围"},
				course,
			},
		}, "列出常规课表和作业截止时间。先核对教学周、学期和授权课程。IDS 原始周次只作线索，依据不足时保留原节次并说明。逐页读取课表，按星期、节次和适用周筛选。仅在需要钟点时查询节次时间。指定课程时只读取该课程的作业，否则逐门核对获准课程。按上海时间筛选截止日期，没有截止时间的作业单列，标题不可见时保留作业引用。注明各来源的覆盖范围和遗漏，不修改日历或待办。")
	}
	if focus != "agenda" {
		registerTask(server, &sdk.Prompt{Name: "study_quiz", Title: "根据课程资料准备模拟小测",
			Description: "按公告、课件与课堂录播交叉核对考核范围，准备附出处的原创练习。",
			Arguments: []*sdk.PromptArgument{
				course,
				{Name: "assessment", Title: "考核范围", Description: "考核名称、章节或范围说明"},
				{Name: "lectures", Title: "相关讲次", Description: "讲次、上课日期或复习课线索"},
			},
		}, "根据指定课程的最新正式公告、课件和课堂录播准备原创模拟小测。课程不明确时先核对。公告看正文，按目录定位相关课件，按讲次逐页读字幕和投影片文字，核对末页提示。每题给出参考答案、解析与课件页码或讲次时间。标明资料缺失、文字识别歧义和出题推断，不能凭空补全。")
	}
}

func registerTask(server *sdk.Server, p *sdk.Prompt, body string) {
	server.AddPrompt(p, func(_ context.Context, req *sdk.GetPromptRequest) (*sdk.GetPromptResult, error) {
		args := req.Params.Arguments
		var lines []string
		used := 0
		for _, field := range p.Arguments {
			v, ok := args[field.Name]
			if ok {
				used++
			}
			v = strings.TrimSpace(v)
			if utf8.RuneCountInString(v) > 256 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				return nil, contracts.Fail("INVALID_ARGUMENT", "Use a short single-line task description")
			}
			if field.Name == "date" {
				date := time.Now().In(time.FixedZone("Asia/Shanghai", 8*60*60))
				if v != "" {
					var err error
					date, err = time.Parse(time.DateOnly, v)
					if err != nil {
						return nil, contracts.Fail("INVALID_ARGUMENT", "Expected a date in YYYY-MM-DD format")
					}
				}
				monday := date.AddDate(0, 0, -(int(date.Weekday())+6)%7)
				lines = append(lines, "上海时间从 "+monday.Format(time.DateOnly)+" 零点起，到 "+monday.AddDate(0, 0, 7).Format(time.DateOnly)+" 零点前。")
			} else if v != "" {
				lines = append(lines, field.Title+"为 "+strconv.Quote(v)+"。")
			}
		}
		if used != len(args) {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Unexpected prompt argument")
		}
		lines = append(lines, body)
		return &sdk.GetPromptResult{Messages: []*sdk.PromptMessage{{Role: "user", Content: &sdk.TextContent{Text: strings.Join(lines, "\n")}}}}, nil
	})
}
