//go:build windows

package client_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	study "github.com/yingyx/sjtu-bridge/examples/go"
	"github.com/yingyx/sjtu-bridge/internal/adapters/cli"
	"github.com/yingyx/sjtu-bridge/internal/broker"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/storage"
	"github.com/yingyx/sjtu-bridge/internal/testkit"
)

type integrationCanvas struct {
	testkit.Canvas
	integrationContent
}

func (*integrationCanvas) ReadCanvas(context.Context, []byte, string, string, contracts.CanvasQuery, []string, string) (domain.CanvasPage, error) {
	return domain.CanvasPage{}, contracts.Fail("UNSUPPORTED", "Synthetic file source only")
}

type integrationContent struct{}

var integrationBytes = bytes.Repeat([]byte{0, 255, 3, 7}, contracts.ContentChunkSize/4+1)

func (integrationContent) DescribeContent(context.Context, []byte, contracts.ReadScope, string) (domain.ContentObject, error) {
	return domain.ContentObject{Name: "synthetic.bin", MIMEType: "application/octet-stream", Size: int64(len(integrationBytes)), Version: "synthetic-v1"}, nil
}
func (integrationContent) ReadContent(_ context.Context, _ []byte, _ contracts.ReadScope, _, version string, offset int64, length int) (domain.ContentChunk, error) {
	return domain.ContentChunk{Version: version, Offset: offset, Size: int64(len(integrationBytes)), Data: bytes.Clone(integrationBytes[offset : offset+int64(length)])}, nil
}

func testConnectedContent(t *testing.T, ctx context.Context, b *broker.Broker, c *client.Client, path string, session *sdk.ClientSession, q contracts.AssignmentQuery, credentialID string) {
	t.Helper()
	grant, err := b.Manage(ctx, broker.AdminRequest{Action: "grant", ClientID: "b", CredentialID: credentialID, Capability: contracts.CanvasFileContent, AccountRef: q.AccountRef, Courses: []string{q.CourseRef}, View: "content_v1", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(contracts.CanvasContentQuery{AccountRef: q.AccountRef, CourseRef: q.CourseRef, View: "content_v1", Limit: 1, ItemID: "7"})
	d, err := c.RequestContent(ctx, contracts.Invocation{Capability: contracts.CanvasFileContent, Input: input})
	if err != nil {
		t.Fatal(err)
	}
	var sdkBytes bytes.Buffer
	if _, err = c.DownloadContent(ctx, d.Ref, &sdkBytes, nil); err != nil || !bytes.Equal(sdkBytes.Bytes(), integrationBytes) {
		t.Fatal("SDK content differs", err)
	}
	outPath := filepath.Join(filepath.Dir(path), "synthetic-download.bin")
	var out, diag bytes.Buffer
	if cli.Execute(ctx, []string{"content", "download", d.Ref, "--connection", path, "--output", outPath, "--progress", "--json"}, &out, &diag, strings.NewReader("")) != 0 {
		t.Fatal("CLI content", diag.String())
	}
	var result struct {
		Status string `json:"status"`
		Bytes  int    `json:"bytes"`
	}
	if json.Unmarshal(out.Bytes(), &result) != nil || result.Status != "complete" || result.Bytes != len(integrationBytes) || diag.Len() == 0 {
		t.Fatal("CLI content result/progress")
	}
	data, err := os.ReadFile(outPath)
	if err != nil || !bytes.Equal(data, integrationBytes) {
		t.Fatal("CLI bytes differ", err)
	}
	mcpResult, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "content_describe", Arguments: map[string]any{"ref": d.Ref}})
	if err != nil || mcpResult.IsError || len(mcpResult.Content) != 2 {
		t.Fatal("MCP content descriptor", err)
	}
	_, err = session.ReadResource(ctx, &sdk.ReadResourceParams{URI: "sjtu-content://" + d.Ref})
	if err == nil || !strings.Contains(err.Error(), "CONTENT_TOO_LARGE") {
		t.Fatal("large resource was inlined", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), "course-file")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var cp client.DownloadCheckpoint
	paused, err := study.DownloadCourseFile(ctx, c, q.AccountRef, q.CourseRef, "7", file, &cp, func(done, total int64) error {
		if done > 0 {
			return errors.New("pause")
		}
		return nil
	})
	if err == nil || cp.Offset != contracts.ContentChunkSize {
		t.Fatal("missing checkpoint")
	}
	resumed, err := study.DownloadCourseFile(ctx, c, q.AccountRef, q.CourseRef, "7", file, &cp, nil)
	if err != nil || paused.Ref == resumed.Ref || cp.Offset != resumed.Size {
		t.Fatal("resume with renewed reference", err)
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(file)
	if err != nil || !bytes.Equal(data, integrationBytes) {
		t.Fatal("resumed bytes differ", err)
	}
	if _, err = b.Manage(ctx, broker.AdminRequest{Action: "grant_revoke", ClientID: "b", GrantID: grant.(storage.Grant).ID}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.DescribeContent(ctx, resumed.Ref); err == nil {
		t.Fatal("revoked content reference remains usable")
	}
}
