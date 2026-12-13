package acmoj

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

type signedAttachmentAPI struct {
	*fakeHTTP
	destination string
}

func (f *signedAttachmentAPI) GetBounded(_ context.Context, u *url.URL, h http.Header, max int) (transport.Reply, error) {
	f.t.Helper()
	if !Allowed(u) || u.Path != base+"/problem/1000/attachment/handout.txt" || h.Get("Authorization") != "Bearer "+syntheticPAT || h.Get("Range") == "" || max < 1 {
		f.t.Fatal("unbound attachment signing request")
	}
	return transport.Reply{Status: 302, Header: http.Header{"Location": {f.destination}}}, nil
}

type attachmentObjects struct {
	t       *testing.T
	calls   int
	matches []string
	mode    string
}

func (f *attachmentObjects) GetBounded(_ context.Context, u *url.URL, h http.Header, max int) (transport.Reply, error) {
	f.t.Helper()
	f.calls++
	f.matches = append(f.matches, h.Get("If-Match"))
	if !objectAllowed(u) || u.Path != "/OnlineJudge/oj-attachments/1000/handout.txt" || h.Get("Authorization") != "" || h.Get("Cookie") != "" || h.Get("Referer") != "" || h.Get("Accept-Encoding") != "identity" || h.Get("Cache-Control") != "no-store" {
		f.t.Fatal("unbound or credential-bearing object request")
	}
	var start, end int
	if _, e := fmt.Sscanf(h.Get("Range"), "bytes=%d-%d", &start, &end); e != nil || start < 0 || end < start || end > 2 || max != end-start+1 {
		f.t.Fatal("bad object range")
	}
	r := transport.Reply{Status: 206, Header: http.Header{"Content-Type": {"application/octet-stream"}, "Content-Range": {fmt.Sprintf("bytes %d-%d/3", start, end)}, "Etag": {`"v1"`}}, Body: append([]byte{}, []byte("abc")[start:end+1]...)}
	switch f.mode {
	case "redirect":
		r.Status = 302
		r.Header.Set("Location", "https://other.example/PRIVATE")
	case "weak":
		r.Header.Set("ETag", `W/"v1"`)
	case "range":
		r.Header.Set("Content-Range", "bytes 0-0/4")
	case "changed":
		r.Header.Set("ETag", `"v2"`)
	case "html":
		r.Header.Set("Content-Type", "text/html")
	case "ignored":
		r.Status = 200
	}
	return r, nil
}
func signedAttachmentTest(t *testing.T) (*Service, *signedAttachmentAPI, *attachmentObjects, contracts.ReadScope) {
	u := signedSyntheticCode("9", time.Now())
	u.Path = "/OnlineJudge/oj-attachments/1000/handout.txt"
	f := &signedAttachmentAPI{fakeHTTP: &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/problem/1000": reply(problem)}}, destination: u.String()}
	o := &attachmentObjects{t: t}
	return &Service{HTTP: f, Objects: o}, f, o, query(contracts.AcmojAttachmentContentCapability, "acmoj:problem:1000").Scope(contracts.AcmojAttachmentContentCapability)
}
func TestAttachmentSignedObjectPreservesRangeAndVersion(t *testing.T) {
	s, _, o, scope := signedAttachmentTest(t)
	d, e := s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, "handout.txt")
	if e != nil || d.Size != 3 || d.Version == "" {
		t.Fatal("descriptor", d, e)
	}
	r, e := s.ReadContent(context.Background(), []byte(syntheticPAT), scope, "handout.txt", d.Version, 1, 2)
	if e != nil || string(r.Data) != "bc" || len(o.matches) != 3 || o.matches[2] != `"v1"` {
		t.Fatal("bound range", r, e, o.matches)
	}
	o.mode = "changed"
	if _, e = s.ReadContent(context.Background(), []byte(syntheticPAT), scope, "handout.txt", d.Version, 0, 1); e == nil {
		t.Fatal("changed object version accepted")
	}
}
func TestAttachmentSignedObjectRejectsCrossProblemNameAndUnknownDestination(t *testing.T) {
	for _, path := range []string{"/OnlineJudge/oj-attachments/1001/handout.txt", "/OnlineJudge/oj-attachments/1000/other.txt", "/OnlineJudge/oj-submissions/1000.code"} {
		s, f, o, scope := signedAttachmentTest(t)
		u, _ := url.Parse(f.destination)
		u.Path = path
		f.destination = u.String()
		if _, e := s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, "handout.txt"); e == nil || o.calls != 0 {
			t.Fatal("cross resource object fetched")
		}
	}
}
func TestAttachmentSignedObjectRejectsUnverifiableStorageResponses(t *testing.T) {
	for _, mode := range []string{"redirect", "weak", "range", "html", "ignored"} {
		s, _, o, scope := signedAttachmentTest(t)
		o.mode = mode
		if _, e := s.DescribeContent(context.Background(), []byte(syntheticPAT), scope, "handout.txt"); e == nil || o.calls != 1 {
			t.Fatal("invalid object accepted or retried", mode, e)
		}
	}
}
