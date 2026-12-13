package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/examples/go"
	"github.com/yingyx/sjtu-bridge/internal/broker"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
	"github.com/yingyx/sjtu-bridge/internal/testkit"
)

type sdkTeaching struct{}

const sdkAccount = "teaching:student:SYN0001"
const sdkTerm = "teaching:term:2026:1"

func (sdkTeaching) Identity(context.Context, []byte) (string, error) { return sdkAccount, nil }
func (sdkTeaching) Read(_ context.Context, _ []byte, _ string, q contracts.CampusQuery, _ string) (domain.CampusPage, error) {
	return domain.CampusPage{AccountRef: sdkAccount, Coverage: "regular_courses_only", Rows: []contracts.CampusRecord{{
		ResourceRef: q.ResourceRef, Ref: "teaching:meeting:" + strings.Repeat("a", 64), Title: "合成课程", Weekday: "1", Periods: "1-2", Weeks: "1-16", Location: "合成教室",
	}}}, nil
}

type sdkCanvas struct{ testkit.Canvas }

func (*sdkCanvas) Assignments(_ context.Context, _ []byte, account, course string, _ int, next string) (domain.AssignmentPage, error) {
	page := testkit.Page(account, course, next)
	if next != "" {
		due := "2026-12-31T16:30:00Z"
		page.Rows[0].DueAt = &due
	}
	return page, nil
}

const sdkContentSize = contracts.ContentChunkSize + 7

func (*sdkCanvas) DescribeContent(context.Context, []byte, contracts.ReadScope, string) (domain.ContentObject, error) {
	return domain.ContentObject{Name: "合成课件.bin", MIMEType: "application/octet-stream", Size: sdkContentSize, Version: "sdk-v1"}, nil
}
func (*sdkCanvas) ReadContent(_ context.Context, _ []byte, _ contracts.ReadScope, _, version string, offset int64, length int) (domain.ContentChunk, error) {
	data := make([]byte, length)
	for i := range data {
		data[i] = byte((int(offset) + i) % 251)
	}
	return domain.ContentChunk{Version: version, Offset: offset, Size: sdkContentSize, Data: data}, nil
}

// TestPolyglotSDK is opt-in so ordinary Go builds require no other languages.
// scripts/check-sdks.py builds the executable and SDKs before starting this
// private fixture. No account, production keyring, external API or write.
func TestPolyglotSDK(t *testing.T) {
	exe := os.Getenv("SJTU_BRIDGE_TEST_EXE")
	if exe == "" {
		t.Skip("run scripts/check-sdks.py for language SDK integration")
	}
	if !filepath.IsAbs(exe) {
		t.Fatal("need absolute path to test binary")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// Unix sockets have a short platform-dependent path limit. Use a private,
	// short temporary root even when the test runner has a long TMPDIR.
	if runtime.GOOS != "windows" {
		dir, err = os.MkdirTemp("/tmp", "sjtu-sdk-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(dir); err != nil {
				t.Error(err)
			}
		})
	}
	if err = local.Protect(dir); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if runtime.GOOS == "darwin" {
			home, err := os.UserHomeDir()
			if err != nil {
				t.Fatal(err)
			}
			for key, name := range map[string]string{"RUSTUP_HOME": ".rustup", "CARGO_HOME": ".cargo"} {
				if os.Getenv(key) == "" {
					t.Setenv(key, filepath.Join(home, name))
				}
			}
			t.Setenv("HOME", dir)
		}
		t.Setenv("XDG_CONFIG_HOME", dir)
		parent, err := local.DataDir()
		if err != nil {
			t.Fatal(err)
		}
		if err = local.SecureDir(parent); err != nil {
			t.Fatal(err)
		}
	}
	endpoint, err := local.Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := local.Listen(endpoint)
	if err != nil {
		t.Fatal("test endpoint unavailable; never replace an active Broker")
	}
	defer listener.Close()
	k := &testkit.Keyring{}
	if err = storage.Init(dir, k); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(dir, k)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	b := broker.New(store, &sdkCanvas{}, &storage.Audit{Path: filepath.Join(dir, "audit.jsonl")}, local.Random(), endpoint)
	b.Engine.CampusProviders = map[string]domain.Campus{"teaching": sdkTeaching{}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	manage := func(q broker.AdminRequest) any {
		v, e := b.Manage(ctx, q)
		if e != nil {
			t.Fatalf("%s: %v", q.Action, e)
		}
		return v
	}
	path := filepath.Join(dir, "合成应用 1.connection")
	manage(broker.AdminRequest{Action: "app_create", ClientID: "sdk-tests", Path: path})
	cred := func(provider, account string) string {
		v := manage(broker.AdminRequest{Action: "import", Provider: provider, ExpectedAccount: account, Label: "test", Secret: []byte("SYNTHETIC_FIXTURE")})
		return v.(storage.Credential).ID
	}
	canvasID := cred("canvas", "canvas:user:7")
	teachingID := cred("teaching", sdkAccount)
	for id, view := range map[string]string{contracts.AssignmentsCapability: "summary_v1", contracts.CanvasFileContent: "content_v1"} {
		manage(broker.AdminRequest{Action: "grant", ClientID: "sdk-tests", Capability: id, CredentialID: canvasID, AccountRef: "canvas:user:7", View: view, Limit: 1, Courses: []string{"canvas:course:1"}})
	}
	manage(broker.AdminRequest{Action: "grant", ClientID: "sdk-tests", Capability: contracts.TimetableCapability, CredentialID: teachingID, AccountRef: sdkAccount, View: contracts.TimetableView, Limit: 1, Resources: []string{sdkTerm}})
	done := make(chan error, 1)
	go func() { done <- b.Serve(ctx, listener) }()
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	c, err := client.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	schedule := contracts.CampusQuery{AccountRef: sdkAccount, ResourceRef: sdkTerm, View: contracts.TimetableView, Limit: 1}
	page, err := c.LearningTimetableList(ctx, client.LearningTimetableListQuery{
		AccountRef: schedule.AccountRef, ResourceRef: schedule.ResourceRef, View: schedule.View, Limit: schedule.Limit,
	})
	if err != nil || len(page.Data.Items) != 1 || page.Data.Items[0].Title != "合成课程" {
		t.Fatal("typed timetable", err)
	}
	// A generated method describes a shape, not permission to read a second course.
	_, err = c.CanvasAssignmentsList(ctx, client.CanvasAssignmentsListQuery{AccountRef: "canvas:user:7", CourseRef: "canvas:course:2", View: "summary_v1", Limit: 1})
	var denied *contracts.Error
	if !errors.As(err, &denied) || denied.Code != "PERMISSION_DENIED" {
		t.Fatal("generated read bypassed course scope", err)
	}
	q1, _ := client.Query(contracts.TimetableCapability, schedule)
	q2, _ := client.Query(contracts.AssignmentsCapability, contracts.AssignmentQuery{AccountRef: "canvas:user:7", CourseRef: "canvas:course:1", View: "summary_v1", Limit: 1})
	sources, err := c.PrepareReads(ctx, []contracts.Invocation{
		{Capability: q1.Capability, Input: json.RawMessage("{}")},
		{Capability: q2.Capability, Input: json.RawMessage("{}")},
	})
	if err != nil || len(sources) != 2 {
		t.Fatal("Go prepare agenda", err)
	}
	series, err := c.Agenda(ctx, sources, 3)
	if err != nil || len(series) != 2 || len(series[1].Pages) != 2 {
		t.Fatal("Go full agenda", err)
	}
	var tail contracts.AssignmentResponse
	if json.Unmarshal(series[1].Pages[1], &tail) != nil || len(tail.Data.Items) != 1 || tail.Data.Items[0].AssignmentRef != "canvas:assignment:11" {
		t.Fatal("missing last assignment")
	}
	preview, err := study.ReadAgenda(ctx, c, sdkTerm, []string{"canvas:course:1"}, 3)
	if err != nil || len(preview.Classes) != 1 || len(preview.Courses) != 1 || len(preview.Courses[0].Pages) != 2 {
		t.Fatal("Go preview", err)
	}
	if preview.Classes[0].Meta.Coverage != "regular_courses_only" || preview.Courses[0].Pages[0].Data.Items[0].DueAt != nil || preview.Courses[0].Pages[1].Data.Items[0].DueAt == nil {
		t.Fatal("preview lost coverage or undated assignments")
	}
	if partial, err := study.ReadAgenda(ctx, c, "", nil, 2); err == nil || partial != nil {
		t.Fatal("preview replaced a complete snapshot with partial data")
	}
	python := os.Getenv("SJTU_BRIDGE_TEST_PYTHON")
	if python == "" {
		python = "python"
	}
	tests := []struct {
		name, dir string
		args      []string
	}{
		{"python", "sdk/python", []string{python, "-X", "utf8", "-B", "-m", "unittest", "discover", "-s", "tests", "-v"}},
		{"typescript", "sdk/typescript", []string{"node", "--test", "test/client.test.mjs"}},
		{"rust", "sdk/rust", []string{"cargo", "test", "--locked", "--offline", "--test", "client", "--", "--include-ignored"}},
		{"python-example", "sdk/python", []string{python, "-X", "utf8", "-B", "-m", "examples.agenda", exe, path}},
		{"typescript-example", "sdk/typescript", []string{"node", "examples/agenda.mjs", exe, path}},
		{"rust-example", "sdk/rust", []string{"cargo", "run", "--quiet", "--locked", "--offline", "--example", "agenda", "--", exe, path}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(ctx, tt.args[0], tt.args[1:]...)
			cmd.Dir = filepath.Join(root, tt.dir)
			cmd.Env = append(os.Environ(), "SJTU_BRIDGE_TEST_CONNECTION="+path)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s SDK: %v\n%s", tt.name, err, output)
			} else if strings.HasSuffix(tt.name, "-example") && strings.TrimSpace(string(output)) != "classes=1 assignments=2 undated=1" {
				t.Fatal("example lost a schedule item or a deadline")
			} else {
				t.Logf("%s", output)
			}
		})
	}
	t.Run("study-sources", func(t *testing.T) {
		studyPath := filepath.Join(dir, "合成应用 2.connection")
		manage(broker.AdminRequest{Action: "app_create", ClientID: "study-test", Path: studyPath})
		for _, id := range []string{"canvas.announcements.list", "canvas.announcements.get", "canvas.recordings.list", "canvas.recordings.transcript"} {
			rule, ok := contracts.CanvasRules(id)
			if !ok {
				t.Fatal("missing study capability", id)
			}
			manage(broker.AdminRequest{Action: "grant", ClientID: "study-test", Capability: id, CredentialID: canvasID, AccountRef: "canvas:user:7", View: rule.View, Limit: 1, Courses: []string{"canvas:course:1"}})
		}
		testStudySources(t, ctx, exe, studyPath)
	})
	t.Run("mcp", func(t *testing.T) {
		testFocusedMCP(t, ctx, exe, path, q1, q2, func() {
			g, ok := store.Snapshot().GrantFor("sdk-tests", contracts.AssignmentsCapability)
			if !ok {
				t.Fatal("missing test grant")
			}
			_, e := b.Manage(ctx, broker.AdminRequest{Action: "grant_revoke", GrantID: g.ID})
			if e != nil {
				t.Fatal(e)
			}
		})
	})
}
