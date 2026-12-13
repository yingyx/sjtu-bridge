package client_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
)

func connectMCP(t *testing.T, ctx context.Context, exe, path, focus string) *sdk.ClientSession {
	t.Helper()
	args := []string{"mcp", "serve", "--connection", path}
	if relay := os.Getenv("SJTU_BRIDGE_TEST_MCP"); relay != "" {
		exe = relay
		args = args[2:]
	}
	if focus != "" {
		args = append(args, "--focus", focus)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	api := sdk.NewClient(&sdk.Implementation{Name: "synthetic-agenda", Version: "1"}, nil)
	s, err := api.Connect(ctx, &sdk.CommandTransport{Command: cmd, TerminateDuration: 2 * time.Second}, nil)
	if err != nil {
		t.Fatal("MCP connect", err)
	}
	return s
}

// Exercise the actual child transport, including the catalog an Agent sees.
// Size is an observation rather than a permanent threshold or token estimate.
func testFocusedMCP(t *testing.T, ctx context.Context, exe, path string, q1, q2 contracts.Invocation, revoke func()) {
	t.Helper()
	connect := func(focus string) *sdk.ClientSession { return connectMCP(t, ctx, exe, path, focus) }
	list := func(s *sdk.ClientSession, label string) map[string]bool {
		tools := []*sdk.Tool{}
		names := map[string]bool{}
		p := &sdk.ListToolsParams{}
		for i := 0; i < 8; i++ {
			r, err := s.ListTools(ctx, p)
			if err != nil {
				t.Fatal("MCP list", err)
			}
			for _, tool := range r.Tools {
				if names[tool.Name] {
					t.Fatal("repeated MCP tool")
				}
				names[tool.Name] = true
				tools = append(tools, tool)
			}
			p.Cursor = r.NextCursor
			if p.Cursor == "" {
				break
			}
		}
		b, err := json.Marshal(tools)
		if err != nil || p.Cursor != "" {
			t.Fatal("incomplete MCP catalog", err)
		}
		t.Logf("MCP %s: %d tools, %d JSON bytes", label, len(tools), len(b))
		return names
	}
	full := connect("")
	list(full, "default")
	full.Close()
	study := connect("study")
	defer study.Close()
	studyTools := list(study, "study")
	files := contracts.MCPToolName(contracts.CanvasFileContent)
	timetable := contracts.MCPToolName(q1.Capability)
	assignments := contracts.MCPToolName(q2.Capability)
	if !studyTools[files] || studyTools[timetable] {
		t.Fatal("unexpected study catalog")
	}
	file, err := study.CallTool(ctx, &sdk.CallToolParams{Name: files, Arguments: map[string]any{"account_ref": "canvas:user:7", "course_ref": "canvas:course:1", "item_id": "7", "view": "content_v1", "limit": 1}})
	if err != nil || file.IsError || len(file.Content) != 2 {
		t.Fatal("file link", err)
	}
	if _, ok := file.Content[1].(*sdk.ResourceLink); !ok {
		t.Fatal("missing MCP resource link")
	}
	agenda := connect("agenda")
	defer agenda.Close()
	agendaTools := list(agenda, "agenda")
	if !agendaTools[timetable] || !agendaTools[assignments] || agendaTools[files] || agendaTools["content_describe"] {
		t.Fatal("unexpected agenda catalog")
	}
	prompt, err := agenda.GetPrompt(ctx, &sdk.GetPromptParams{Name: "weekly_agenda", Arguments: map[string]string{"date": "2027-01-01", "term_week": "第十六周", "course": "合成课程"}})
	if err != nil || len(prompt.Messages) != 1 {
		t.Fatal("agenda prompt", err)
	}
	week, ok := prompt.Messages[0].Content.(*sdk.TextContent)
	if !ok || !strings.Contains(week.Text, "2026-12-28") || !strings.Contains(week.Text, "2027-01-04") || !strings.Contains(week.Text, "合成课程") {
		t.Fatal("incorrect cross-year week or scope")
	}
	if _, err := agenda.GetPrompt(ctx, &sdk.GetPromptParams{Name: "weekly_agenda", Arguments: map[string]string{"date": "2027-02-29"}}); err == nil {
		t.Fatal("invalid date accepted")
	}
	call := func(q contracts.Invocation) json.RawMessage {
		result, e := agenda.CallTool(ctx, &sdk.CallToolParams{Name: contracts.MCPToolName(q.Capability), Arguments: q.Input})
		if e != nil || result.IsError {
			t.Fatal("focused MCP query", e)
		}
		raw, _ := json.Marshal(result.StructuredContent)
		return raw
	}
	var schedule contracts.CampusResponse
	if json.Unmarshal(call(q1), &schedule) != nil || len(schedule.Data.Items) != 1 || schedule.Data.Items[0].Title != "合成课程" {
		t.Fatal("lost timetable")
	}
	var first, second contracts.AssignmentResponse
	if json.Unmarshal(call(q2), &first) != nil || first.Meta.NextCursor == nil {
		t.Fatal("no assignment cursor")
	}
	var args contracts.AssignmentQuery
	if json.Unmarshal(q2.Input, &args) != nil {
		t.Fatal("invalid test input")
	}
	args.Cursor = *first.Meta.NextCursor
	next, _ := client.Query(q2.Capability, args)
	if json.Unmarshal(call(next), &second) != nil || second.Meta.HasMore || len(second.Data.Items) != 1 || second.Data.Items[0].AssignmentRef != "canvas:assignment:11" {
		t.Fatal("lost last page")
	}
	revoke()
	result, e := agenda.CallTool(ctx, &sdk.CallToolParams{Name: assignments, Arguments: q2.Input})
	if e == nil && !result.IsError {
		t.Fatal("stale tool still published after grant revocation")
	}
	after := list(agenda, "after one grant revoked")
	if after[assignments] || !after[timetable] {
		t.Fatal("wrong grant removed during refresh")
	}
}
