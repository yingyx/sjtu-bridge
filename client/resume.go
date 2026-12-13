package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// RequestContent invokes only a content-producing read capability. To renew
// an expired reference, explicitly repeat the original authorized invocation.
func (c *Client) RequestContent(ctx context.Context, inv contracts.Invocation) (contracts.ContentDescriptor, error) {
	return RequestContent(ctx, c, inv)
}

// RequestContent validates the producing capability and returned descriptor.
func RequestContent(ctx context.Context, c Invoker, inv contracts.Invocation) (contracts.ContentDescriptor, error) {
	var d contracts.ContentDescriptor
	if !contracts.DeliversContent(inv.Capability) {
		return d, contracts.Fail("INVALID_ARGUMENT", "Expected a content-producing capability")
	}
	raw, err := c.Invoke(ctx, inv)
	if err != nil {
		return d, err
	}
	if json.Unmarshal(raw, &d) != nil || !d.Valid() {
		return contracts.ContentDescriptor{}, contracts.Fail("RESPONSE_INCOMPLETE", "Invalid content descriptor")
	}
	return d, nil
}

// DownloadCheckpoint belongs to the application. Keep it private alongside
// the output. It carries no permission and cannot substitute for a live ref.
type DownloadCheckpoint struct {
	ResumeID     string `json:"resume_id"`
	Offset       int64  `json:"offset"`
	PrefixSHA256 string `json:"prefix_sha256"`
}

// DownloadResumable starts with a zero checkpoint and empty destination, or
// verifies an existing prefix before appending. The caller exclusively owns
// dst, its durability and cleanup. State advances only after a full write.
// An interruption is never success. Reuse the checkpoint with a fresh ref
// from RequestContent if necessary. A Broker restart needs a fresh download.
func (c *Client) DownloadResumable(ctx context.Context, ref string, dst io.ReadWriteSeeker, state *DownloadCheckpoint, progress func(int64, int64) error) (contracts.ContentDescriptor, error) {
	if dst == nil || state == nil {
		return contracts.ContentDescriptor{}, contracts.Fail("INVALID_ARGUMENT", "Destination and checkpoint required")
	}
	d, err := c.DescribeContent(ctx, ref)
	if err != nil {
		return d, err
	}
	fresh := *state == (DownloadCheckpoint{})
	if !fresh && state.ResumeID != d.ResumeID {
		return d, contracts.Fail("CONTENT_CHANGED", "Object, version, authorization or Broker changed; start a new download")
	}
	if state.Offset < 0 || state.Offset > d.Size {
		return d, contracts.Fail("INVALID_ARGUMENT", "Invalid checkpoint offset")
	}
	end, err := dst.Seek(0, io.SeekEnd)
	if err != nil || end != state.Offset {
		return d, contracts.Fail("OUTPUT_UNAVAILABLE", "Output length differs from the checkpoint")
	}
	if pos, err := dst.Seek(0, io.SeekStart); err != nil || pos != 0 {
		return d, contracts.Fail("OUTPUT_UNAVAILABLE", "Cannot seek in the partial output")
	}
	h := sha256.New()
	var buf [32 << 10]byte
	defer clear(buf[:])
	for remaining := end; remaining > 0; {
		if ctx.Err() != nil {
			return d, transportError(ctx, ctx.Err())
		}
		n, err := io.ReadFull(dst, buf[:min(remaining, int64(len(buf)))])
		if err != nil {
			return d, contracts.Fail("OUTPUT_UNAVAILABLE", "Cannot verify the partial output")
		}
		h.Write(buf[:n])
		remaining -= int64(n)
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if !fresh && state.PrefixSHA256 != digest {
		return d, contracts.Fail("OUTPUT_UNAVAILABLE", "Partial output does not match the checkpoint")
	}
	*state = DownloadCheckpoint{ResumeID: d.ResumeID, Offset: end, PrefixSHA256: digest}
	return c.copyContent(ctx, d, end, &checkpointWriter{dst, h, state}, progress)
}

type checkpointWriter struct {
	dst    io.Writer
	digest hash.Hash
	state  *DownloadCheckpoint
}

func (w *checkpointWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if n == len(p) && err == nil {
		w.digest.Write(p)
		w.state.Offset += int64(n)
		w.state.PrefixSHA256 = hex.EncodeToString(w.digest.Sum(nil))
	}
	return n, err
}
