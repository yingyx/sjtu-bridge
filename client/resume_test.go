package client

import (
	"bytes"
	"context"
	"errors"
	"github.com/yingyx/sjtu-bridge/contracts"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestResumableDownloadChecksPrefixAndContinues(t *testing.T) {
	ctx := context.Background()
	c, d, reads := contentFixture(t, 2*contracts.ContentChunkSize+11)
	f, err := os.CreateTemp(t.TempDir(), "partial")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var cp DownloadCheckpoint
	_, err = c.DownloadResumable(ctx, d.Ref, f, &cp, func(n, total int64) error {
		if n > 0 {
			return errors.New("pause")
		}
		return nil
	})
	contentCode(t, err, "CANCELED")
	if cp.Offset != contracts.ContentChunkSize || *reads != 1 {
		t.Fatal("unexpected checkpoint")
	}
	other := cp
	other.ResumeID = strings.Repeat("b", 64)
	_, err = c.DownloadResumable(ctx, d.Ref, f, &other, nil)
	contentCode(t, err, "CONTENT_CHANGED")
	if _, err = f.WriteAt([]byte{'y'}, 0); err != nil {
		t.Fatal(err)
	}
	_, err = c.DownloadResumable(ctx, d.Ref, f, &cp, nil)
	contentCode(t, err, "OUTPUT_UNAVAILABLE")
	if *reads != 1 {
		t.Fatal("read before verifying local prefix")
	}
	if _, err = f.WriteAt([]byte{'x'}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = c.DownloadResumable(ctx, d.Ref, f, &cp, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, bytes.Repeat([]byte("x"), int(d.Size))) || cp.Offset != d.Size || *reads != 3 {
		t.Fatal("resume repeated or lost bytes", err)
	}
}

func TestRequestContentCannotInvokeOtherOperations(t *testing.T) {
	c, _, _ := contentFixture(t, 20)
	c.http.Transport = responseTransport(func(*http.Request) (*http.Response, error) { t.Fatal("non-content invocation"); return nil, nil })
	for _, id := range []string{contracts.AssignmentsCapability, contracts.PanUploadCapability} {
		_, err := c.RequestContent(context.Background(), contracts.Invocation{Capability: id})
		contentCode(t, err, "INVALID_ARGUMENT")
	}
}
