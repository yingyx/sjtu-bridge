package acmoj

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

var codeObjectPath = regexp.MustCompile(`^/OnlineJudge/oj-submissions/([1-9][0-9]{0,15})\.code$`)
var codeSigningKey = regexp.MustCompile(`^[A-Za-z0-9_-]{3,128}$`)
var codeSigningRegion = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
var codeSignature = regexp.MustCompile(`^[0-9a-f]{64}$`)

// This is a distinct transport allowlist. The PAT-bearing API transport cannot
// fetch object URLs, and object requests never carry API authentication.
func objectAllowed(u *url.URL) bool {
	if u == nil {
		return false
	}
	match := codeObjectPath.FindStringSubmatch(u.Path)
	if len(match) == 2 {
		return validCodeObjectURL(u, match[1], time.Now())
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/OnlineJudge/"), "/")
	return len(parts) == 3 && parts[0] == "oj-attachments" && number.MatchString(parts[1]) && contracts.ValidAcmojAttachmentName(parts[2]) && validSignedObjectURL(u, u.Path, time.Now())
}

func validCodeObjectURL(u *url.URL, id string, now time.Time) bool {
	return number.MatchString(id) && validSignedObjectURL(u, "/OnlineJudge/oj-submissions/"+id+".code", now)
}

func validSignedObjectURL(u *url.URL, path string, now time.Time) bool {
	if !transport.ExactHTTPS(u, Host) || u.Path != path || len(u.RawQuery) > 2048 {
		return false
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q) != 6 {
		return false
	}
	for key, v := range q {
		if len(v) != 1 || len(v[0]) > 512 {
			return false
		}
		switch key {
		case "X-Amz-Algorithm", "X-Amz-Credential", "X-Amz-Date", "X-Amz-Expires", "X-Amz-SignedHeaders", "X-Amz-Signature":
		default:
			return false
		}
	}
	if q.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" || q.Get("X-Amz-SignedHeaders") != "host" || !codeSignature.MatchString(q.Get("X-Amz-Signature")) {
		return false
	}
	timestamp, e := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	if e != nil {
		return false
	}
	expires, e := strconv.Atoi(q.Get("X-Amz-Expires"))
	if e != nil || expires < 1 || expires > 60 || strconv.Itoa(expires) != q.Get("X-Amz-Expires") {
		return false
	}
	if timestamp.After(now.Add(30*time.Second)) || !now.Before(timestamp.Add(time.Duration(expires)*time.Second)) {
		return false
	}
	credential := strings.Split(q.Get("X-Amz-Credential"), "/")
	return len(credential) == 5 && codeSigningKey.MatchString(credential[0]) && credential[1] == timestamp.Format("20060102") && codeSigningRegion.MatchString(credential[2]) && credential[3] == "s3" && credential[4] == "aws4_request"
}

func (s *Service) readCodeObject(ctx context.Context, origin *url.URL, redirect transport.Reply, id string) (transport.Reply, error) {
	u, e := url.Parse(redirect.Header.Get("Location"))
	if e != nil || u == nil || redirect.Header.Get("Location") == "" {
		return transport.Reply{}, withDiagnostic(changed(), "code_object_location", redirect.Status)
	}
	u = origin.ResolveReference(u)
	if !validCodeObjectURL(u, id, time.Now()) {
		return transport.Reply{}, withDiagnostic(contracts.Fail("PERMISSION_DENIED", "ACMOJ code object destination or signature contract was not verified"), codeResponseStage(origin, redirect), redirect.Status)
	}
	if s.Objects == nil {
		return transport.Reply{}, withDiagnostic(contracts.Fail("UNSUPPORTED", "Independent bounded ACMOJ code transport unavailable"), "code_object_transport", 0)
	}
	// The signed URL is a short-lived bearer grant. It stays within this stack;
	// no PAT, cookies, Referer, cache, external redirect or retry is involved.
	h := http.Header{"Accept": {"text/plain, application/octet-stream, binary/octet-stream"}, "Accept-Encoding": {"identity"}, "Cache-Control": {"no-store"}}
	r, e := s.Objects.GetBounded(ctx, u, h, 32768)
	if e != nil {
		return transport.Reply{}, withDiagnostic(e, "code_object_request", 0)
	}
	if r.Status != http.StatusOK {
		e := status(r)
		if e == nil {
			e = changed()
		}
		return transport.Reply{}, withDiagnostic(e, "code_object_response", r.Status)
	}
	if r.Header.Get("Content-Encoding") != "" && r.Header.Get("Content-Encoding") != "identity" {
		return transport.Reply{}, withDiagnostic(changed(), "code_object_encoding", r.Status)
	}
	if len(r.Body) > 32768 {
		return transport.Reply{}, withDiagnostic(contracts.Fail("RESPONSE_TOO_LARGE", "ACMOJ code exceeds 32 KiB"), "code_object_size", r.Status)
	}
	return r, nil
}
