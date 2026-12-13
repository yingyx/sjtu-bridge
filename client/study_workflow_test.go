package client_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
)

// The last lecture page contains a correction. An Agent that stops early
// would report the wrong scope. All identifiers and text are synthetic.
func (*sdkCanvas) ReadCanvas(_ context.Context, _ []byte, _, id string, q contracts.CanvasQuery, _ []string, next string) (domain.CanvasPage, error) {
	row := contracts.CanvasRecord{CourseRef: q.CourseRef, Title: "合成讲次", URL: "https://oc.sjtu.edu.cn/courses/1"}
	page := domain.CanvasPage{}
	partial := false
	count := 2
	switch id {
	case "canvas.announcements.list", "canvas.announcements.get":
		row.Ref = "canvas:announcement:42"
		row.Title = "合成考核范围"
		if id == "canvas.announcements.get" && q.ItemID == "42" {
			body := "考核以第二讲为准"
			row.Body, row.Truncated = &body, &partial
		}
	case "canvas.recordings.list":
		row.Ref = "canvas:recording:13"
	case "canvas.recordings.transcript":
		if q.ItemID != "13" {
			return page, contracts.Fail("INVALID_ARGUMENT", "Wrong recording")
		}
		row.Ref = "canvas:recording:13"
		body := "1000 ms 第一讲也考。"
		if next == "" {
			page.Next = "last"
		} else {
			body = "2000 ms 更正，第一讲不考。"
		}
		row.Body, row.Truncated, row.Count = &body, &partial, &count
	default:
		return page, contracts.Fail("UNSUPPORTED", "Synthetic course only")
	}
	page.Rows = []contracts.CanvasRecord{row}
	return page, nil
}

// Follow actual input source metadata for a second, independent app.
func testStudySources(t *testing.T, ctx context.Context, exe, path string) {
	t.Helper()
	c, err := client.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	caps, err := c.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]contracts.Capability{}
	for _, cap := range caps {
		byID[cap.ID] = cap
	}
	if _, ok := byID[contracts.CanvasFileContent]; ok {
		t.Fatal("inherited another client's content permission")
	}
	s := connectMCP(t, ctx, exe, path, "study")
	defer s.Close()
	arguments := map[string]string{"course": "合成课程", "assessment": "期中复习", "lectures": "第二讲"}
	prompt, err := s.GetPrompt(ctx, &sdk.GetPromptParams{Name: "study_quiz", Arguments: arguments})
	if err != nil || len(prompt.Messages) != 1 {
		t.Fatal("study prompt", err)
	}
	text, ok := prompt.Messages[0].Content.(*sdk.TextContent)
	if !ok || !strings.Contains(text.Text, "第二讲") {
		t.Fatal("lost lecture selection")
	}
	read := func(id string, input map[string]string) contracts.CanvasResponse {
		inv, err := client.Query(id, input)
		if err != nil {
			t.Fatal(err)
		}
		queries, err := client.BindReads(caps, []contracts.Invocation{inv})
		if err != nil {
			t.Fatal("prepare study query", err)
		}
		result, err := s.CallTool(ctx, &sdk.CallToolParams{Name: byID[id].MCPTool, Arguments: queries[0].Input})
		if err != nil || result.IsError {
			t.Fatal("MCP study read", id, err)
		}
		raw, err := json.Marshal(result.StructuredContent)
		var page contracts.CanvasResponse
		if err != nil || json.Unmarshal(raw, &page) != nil || len(page.Data.Items) != 1 {
			t.Fatal("malformed study page")
		}
		return page
	}
	lookup := func(id string) map[string]string {
		for _, in := range byID[id].InputSources {
			if in.Parameter != "item_id" {
				continue
			}
			list := read(in.Capability, map[string]string{})
			row := list.Data.Items[0]
			value, ok := strings.CutPrefix(row.Ref, in.StripPrefix)
			if in.Field != "ref" || !ok || !contracts.CanvasObjectID.MatchString(value) {
				t.Fatal("unusable study input source")
			}
			return map[string]string{"item_id": value, "course_ref": row.CourseRef}
		}
		t.Fatal("missing identifier source")
		return nil
	}
	const notice = "canvas.announcements.get"
	announcement := read(notice, lookup(notice)).Data.Items[0]
	if announcement.Body == nil || !strings.Contains(*announcement.Body, "第二讲") {
		t.Fatal("lost announcement body")
	}
	const transcript = "canvas.recordings.transcript"
	args := lookup(transcript)
	first := read(transcript, args)
	if first.Meta.NextCursor == nil || !first.Meta.HasMore {
		t.Fatal("missing transcript continuation")
	}
	args["cursor"] = *first.Meta.NextCursor
	last := read(transcript, args)
	body := last.Data.Items[0].Body
	if last.Meta.HasMore || body == nil || !strings.Contains(*body, "2000 ms 更正") {
		t.Fatal("lost final correction")
	}
}
