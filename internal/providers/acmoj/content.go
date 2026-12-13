package acmoj

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

type boundedHTTP interface {
	GetBounded(context.Context, *url.URL, http.Header, int) (transport.Reply, error)
}
type contentInfo struct {
	attachment
	ETag, MIME string
}

func contentScope(scope contracts.ReadScope, name string) bool {
	r, ok := contracts.AcmojRules(scope.Capability)
	return ok && scope.Capability == contracts.AcmojAttachmentContentCapability && contracts.ValidAcmojAccount(scope.AccountRef) && contracts.ValidAcmojResource(scope.Capability, scope.ResourceRef) && r.ValidViewLimit(scope.View, scope.Limit) && contracts.ValidAcmojAttachmentName(name)
}
func strongETag(s string) bool {
	if len(s) < 3 || len(s) > 128 || s[0] != '"' || s[len(s)-1] != '"' {
		return false
	}
	for _, c := range s[1 : len(s)-1] {
		if c < 0x21 || c > 0x7e || c == '"' {
			return false
		}
	}
	return true
}
func (v contentInfo) version() string {
	sum := sha256.Sum256([]byte(v.URL.Path + "\x00" + v.ETag + "\x00" + strconv.FormatInt(v.Size, 10)))
	return hex.EncodeToString(sum[:])
}
func (s *Service) attachment(ctx context.Context, secret []byte, scope contracts.ReadScope, name string) (attachment, error) {
	if !contentScope(scope, name) {
		return attachment{}, contracts.Fail("PERMISSION_DENIED", "ACMOJ attachment scope denied")
	}
	if e := s.verify(ctx, secret, scope.AccountRef); e != nil {
		return attachment{}, e
	}
	id := strings.TrimPrefix(scope.ResourceRef, "acmoj:problem:")
	b, e := s.get(ctx, secret, base+"/problem/"+id, nil)
	if e != nil {
		return attachment{}, e
	}
	v, e := object(b)
	if e != nil {
		return attachment{}, e
	}
	n, e := numberValue(v, "id")
	if e != nil || ref("problem", n) != scope.ResourceRef {
		return attachment{}, changed()
	}
	items, e := attachments(v, scope.ResourceRef)
	if e != nil {
		return attachment{}, e
	}
	for _, a := range items {
		if a.Name == name {
			return a, nil
		}
	}
	return attachment{}, contracts.Fail("NOT_FOUND", "Attachment is not listed in the selected ACMOJ problem")
}
func (s *Service) rangeRead(ctx context.Context, secret []byte, a attachment, etag string, offset int64, length int) (transport.Reply, error) {
	client, ok := s.HTTP.(boundedHTTP)
	if !ok {
		return transport.Reply{}, contracts.Fail("UNSUPPORTED", "Bounded ACMOJ attachment transport unavailable")
	}
	if length < 1 || length > contracts.ContentChunkSize || offset < 0 || offset >= a.Size || int64(length) > a.Size-offset {
		return transport.Reply{}, contracts.Fail("INVALID_ARGUMENT", "Invalid ACMOJ attachment range")
	}
	h := auth(secret)
	h.Set("Accept", "application/octet-stream")
	h.Set("Accept-Encoding", "identity")
	h.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+int64(length)-1))
	if etag != "" {
		h.Set("If-Match", etag)
	}
	r, e := client.GetBounded(ctx, a.URL, h, length)
	if e != nil {
		return transport.Reply{}, e
	}
	if r.Status == http.StatusFound {
		u, err := url.Parse(r.Header.Get("Location"))
		if err != nil || u == nil || r.Header.Get("Location") == "" {
			return transport.Reply{}, withDiagnostic(changed(), "attachment_object_location", r.Status)
		}
		u = a.URL.ResolveReference(u)
		parts := strings.Split(strings.TrimPrefix(a.URL.Path, base+"/"), "/")
		if len(parts) != 4 || parts[0] != "problem" || !number.MatchString(parts[1]) || parts[2] != "attachment" || parts[3] != a.Name || !validSignedObjectURL(u, "/OnlineJudge/oj-attachments/"+parts[1]+"/"+a.Name, time.Now()) {
			return transport.Reply{}, withDiagnostic(contracts.Fail("PERMISSION_DENIED", "ACMOJ attachment object destination or signature contract was not verified"), "attachment_object_scope", r.Status)
		}
		if s.Objects == nil {
			return transport.Reply{}, withDiagnostic(contracts.Fail("UNSUPPORTED", "Independent bounded ACMOJ object transport unavailable"), "attachment_object_transport", 0)
		}
		objectHeaders := http.Header{"Accept": {"application/octet-stream"}, "Accept-Encoding": {"identity"}, "Cache-Control": {"no-store"}, "Range": {h.Get("Range")}}
		if etag != "" {
			objectHeaders.Set("If-Match", etag)
		}
		r, e = s.Objects.GetBounded(ctx, u, objectHeaders, length)
		if e != nil {
			return transport.Reply{}, withDiagnostic(e, "attachment_object_request", 0)
		}
	}
	if e = status(r); e != nil {
		return transport.Reply{}, withDiagnostic(e, "attachment_range_response", r.Status)
	}
	want := fmt.Sprintf("bytes %d-%d/%d", offset, offset+int64(length)-1, a.Size)
	if r.Status != 206 || r.Header.Get("Content-Range") != want || len(r.Body) != length || r.Header.Get("Content-Encoding") != "" && r.Header.Get("Content-Encoding") != "identity" {
		clear(r.Body)
		return transport.Reply{}, contracts.Fail("UNSUPPORTED", "ACMOJ attachment does not provide exact byte ranges")
	}
	if !strongETag(r.Header.Get("ETag")) {
		clear(r.Body)
		return transport.Reply{}, contracts.Fail("UNSUPPORTED", "ACMOJ attachment does not provide a strong version")
	}
	if etag != "" && r.Header.Get("ETag") != etag {
		clear(r.Body)
		return transport.Reply{}, contracts.Fail("CONTENT_CHANGED", "ACMOJ attachment version changed")
	}
	return r, nil
}
func (s *Service) describeAttachment(ctx context.Context, secret []byte, scope contracts.ReadScope, name string) (contentInfo, error) {
	a, e := s.attachment(ctx, secret, scope, name)
	if e != nil {
		return contentInfo{}, e
	}
	if a.Size == 0 {
		return contentInfo{}, contracts.Fail("UNSUPPORTED", "Zero-byte ACMOJ attachments have no verifiable range version")
	}
	r, e := s.rangeRead(ctx, secret, a, "", 0, 1)
	if e != nil {
		return contentInfo{}, e
	}
	defer clear(r.Body)
	media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || len(media) > 128 || media == "text/html" || media == "application/xhtml+xml" {
		return contentInfo{}, changed()
	}
	if e = s.verify(ctx, secret, scope.AccountRef); e != nil {
		return contentInfo{}, e
	}
	return contentInfo{attachment: a, ETag: r.Header.Get("ETag"), MIME: media}, nil
}
func (s *Service) DescribeContent(ctx context.Context, secret []byte, scope contracts.ReadScope, name string) (domain.ContentObject, error) {
	v, e := s.describeAttachment(ctx, secret, scope, name)
	if e != nil {
		return domain.ContentObject{}, e
	}
	return domain.ContentObject{Name: v.Name, MIMEType: v.MIME, Version: v.version(), Size: v.Size}, nil
}
func (s *Service) ReadContent(ctx context.Context, secret []byte, scope contracts.ReadScope, name, version string, offset int64, length int) (domain.ContentChunk, error) {
	if !contracts.ValidContentVersion(version) || offset < 0 || length < 0 || length > contracts.ContentChunkSize {
		return domain.ContentChunk{}, contracts.Fail("INVALID_ARGUMENT", "Invalid ACMOJ content request")
	}
	v, e := s.describeAttachment(ctx, secret, scope, name)
	if e != nil {
		return domain.ContentChunk{}, e
	}
	if v.version() != version {
		return domain.ContentChunk{}, contracts.Fail("CONTENT_CHANGED", "ACMOJ attachment version changed")
	}
	if offset > v.Size || int64(length) > v.Size-offset {
		return domain.ContentChunk{}, contracts.Fail("INVALID_ARGUMENT", "ACMOJ range exceeds the attachment")
	}
	if length == 0 {
		return domain.ContentChunk{Version: version, Offset: offset, Size: v.Size, Data: []byte{}}, nil
	}
	r, e := s.rangeRead(ctx, secret, v.attachment, v.ETag, offset, length)
	if e != nil {
		return domain.ContentChunk{}, e
	}
	if e = s.verify(ctx, secret, scope.AccountRef); e != nil {
		clear(r.Body)
		return domain.ContentChunk{}, e
	}
	return domain.ContentChunk{Version: version, Offset: offset, Size: v.Size, Data: r.Body}, nil
}

var _ domain.Content = (*Service)(nil)
