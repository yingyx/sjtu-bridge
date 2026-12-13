package acmoj

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

func signedSyntheticCode(id string, now time.Time) *url.URL {
	u, _ := url.Parse(root + "/OnlineJudge/oj-submissions/" + id + ".code")
	u.RawQuery = url.Values{"X-Amz-Algorithm": {"AWS4-HMAC-SHA256"}, "X-Amz-Credential": {"SYNTHETIC_KEY/" + now.UTC().Format("20060102") + "/us-east-1/s3/aws4_request"}, "X-Amz-Date": {now.UTC().Format("20060102T150405Z")}, "X-Amz-Expires": {"60"}, "X-Amz-SignedHeaders": {"host"}, "X-Amz-Signature": {strings.Repeat("0", 64)}}.Encode()
	return u
}

type fakeCodeObjects struct {
	t             *testing.T
	calls         int
	response      transport.Reply
	api           *fakeHTTP
	switchAccount bool
}

func (f *fakeCodeObjects) GetBounded(_ context.Context, u *url.URL, h http.Header, max int) (transport.Reply, error) {
	f.t.Helper()
	f.calls++
	if !objectAllowed(u) || max != 32768 || h.Get("Authorization") != "" || h.Get("Cookie") != "" || h.Get("Referer") != "" || h.Get("Accept-Encoding") != "identity" || h.Get("Cache-Control") != "no-store" {
		f.t.Fatal("object transport received credentials or unbounded destination")
	}
	if f.switchAccount {
		f.api.switched = true
	}
	return f.response, nil
}

func TestSignedCodeObjectUsesIndependentBoundedCredentialFreeTransport(t *testing.T) {
	u := signedSyntheticCode("9", time.Now())
	path := base + "/submission/9/code"
	f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/submission/9": reply(submission), path: {Status: 302, Header: http.Header{"Location": {u.String()}}}}}
	objects := &fakeCodeObjects{t: t, api: f, response: transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"binary/octet-stream"}}, Body: []byte("int main() {}\n")}}
	s := &Service{HTTP: f, Objects: objects}
	q := query(contracts.AcmojSubmissionCodeCapability, "acmoj:submission:9")
	p, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, "")
	if e != nil || len(p.Rows) != 1 || p.Rows[0].Acmoj.Code != "int main() {}\n" || objects.calls != 1 || f.profiles != 2 {
		t.Fatal("signed code", p, e)
	}
	objects.switchAccount = true
	f.profiles = 0
	if p, e = s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, q, ""); e == nil || len(p.Rows) != 0 {
		t.Fatal("changed account leaked code")
	}
}

func TestSignedCodeObjectRejectsCrossResourceSignatureAndExpiryChanges(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for _, change := range []func(*url.URL){
		func(u *url.URL) { u.Path = "/OnlineJudge/oj-submissions/8.code" }, func(u *url.URL) { u.Host = "other.example" }, func(u *url.URL) { u.Scheme = "http" },
		func(u *url.URL) { q := u.Query(); q.Set("X-Amz-Expires", "61"); u.RawQuery = q.Encode() }, func(u *url.URL) {
			q := u.Query()
			q.Set("X-Amz-SignedHeaders", "authorization;host")
			u.RawQuery = q.Encode()
		},
		func(u *url.URL) {
			q := u.Query()
			q.Set("X-Amz-Date", now.Add(-61*time.Second).Format("20060102T150405Z"))
			u.RawQuery = q.Encode()
		}, func(u *url.URL) {
			q := u.Query()
			q.Set("X-Amz-Date", now.Add(time.Minute).Format("20060102T150405Z"))
			u.RawQuery = q.Encode()
		},
		func(u *url.URL) {
			q := u.Query()
			q.Set("X-Amz-Credential", "SYNTHETIC_KEY/20000101/us-east-1/s3/aws4_request")
			u.RawQuery = q.Encode()
		}, func(u *url.URL) { q := u.Query(); q.Add("X-Amz-Expires", "60"); u.RawQuery = q.Encode() }, func(u *url.URL) { q := u.Query(); q.Set("unknown", "PRIVATE"); u.RawQuery = q.Encode() }, func(u *url.URL) { u.Fragment = "PRIVATE" },
	} {
		u := signedSyntheticCode("9", now)
		change(u)
		if validCodeObjectURL(u, "9", now) {
			t.Fatal("unverified signed destination accepted")
		}
	}
}

func TestSignedCodeObjectDoesNotFollowOrReturnBadStorageResponses(t *testing.T) {
	for _, r := range []transport.Reply{
		{Status: 302, Header: http.Header{"Location": {"https://other.example/PRIVATE"}}}, {Status: 206}, {Status: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte("PRIVATE")}, {Status: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: make([]byte, 32769)},
	} {
		u := signedSyntheticCode("9", time.Now())
		f := &fakeHTTP{t: t, data: map[string]transport.Reply{base + "/submission/9": reply(submission), base + "/submission/9/code": {Status: 302, Header: http.Header{"Location": {u.String()}}}}}
		objects := &fakeCodeObjects{t: t, api: f, response: r}
		s := &Service{HTTP: f, Objects: objects}
		p, e := s.Read(context.Background(), []byte(syntheticPAT), syntheticAccount, query(contracts.AcmojSubmissionCodeCapability, "acmoj:submission:9"), "")
		if e == nil || len(p.Rows) != 0 || objects.calls != 1 || strings.Contains(e.Error(), "PRIVATE") || strings.Contains(e.Error(), "X-Amz") {
			t.Fatal("unsafe storage response", p, e)
		}
	}
}
