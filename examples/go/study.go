// Package study shows how a campus app can use an application connection
// without starting a CLI process, importing credentials or reading the vault.
package study

import (
	"context"
	"encoding/json"
	"io"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
)

// Deadlines is a single screen of a calendar app. Keep the returned metadata.
// For another page reuse the same query with Meta.NextCursor. A nil DueAt is
// not a reason to discard the assignment. The deadlines view omits titles.
func Deadlines(ctx context.Context, c *client.Client, account, course, cursor string, limit int) (contracts.AssignmentResponse, error) {
	return c.Assignments(ctx, contracts.AssignmentQuery{
		AccountRef: account, CourseRef: course, View: "deadlines_v1", Limit: limit, Cursor: cursor,
	})
}

// DownloadCourseFile is an explicit start or resume action in a study app.
// Obtain account and course from c.Capabilities(ctx) and fileID from the
// course's authorized file listing. Use a private, seekable, non-append
// destination and a zero checkpoint for a new download. The caller owns both.
//
// On interruption retain the partial output and checkpoint together. The
// next explicit call obtains a fresh authorized reference. On CONTENT_CHANGED
// start with a different empty file and zero checkpoint. On denial stop.
// Never treat a progress callback alone as proof of completion.
func DownloadCourseFile(ctx context.Context, c *client.Client, account, course, fileID string, dst io.ReadWriteSeeker, state *client.DownloadCheckpoint, progress func(int64, int64) error) (contracts.ContentDescriptor, error) {
	input, err := json.Marshal(contracts.CanvasContentQuery{
		AccountRef: account, CourseRef: course, ItemID: fileID, View: "content_v1", Limit: 1,
	})
	if err != nil {
		return contracts.ContentDescriptor{}, err
	}
	d, err := c.RequestContent(ctx, contracts.Invocation{Capability: contracts.CanvasFileContent, Input: input})
	if err != nil {
		return contracts.ContentDescriptor{}, err
	}
	return c.DownloadResumable(ctx, d.Ref, dst, state, progress)
}
