// Package publicsource contains bounded, credential-free parsing helpers.
// It does not perform network requests or choose destinations.
package publicsource

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
	"golang.org/x/net/html"
)

func Changed() error {
	return contracts.Fail("UPSTREAM_CHANGED", "Public source structure changed; no empty result or navigation fallback was substituted")
}
func Invalid() error {
	return contracts.Fail("INVALID_ARGUMENT", "Unsupported or invalid public query input")
}
func Check(reply transport.Reply, kind string, max int) error {
	if reply.Status == 429 {
		return contracts.Fail("RATE_LIMITED", "Public source rate limited the query")
	}
	if reply.Status != 200 {
		return contracts.Fail("UPSTREAM_UNAVAILABLE", "Public source did not return a successful anonymous response")
	}
	if len(reply.Body) > max {
		return contracts.Fail("RESPONSE_TOO_LARGE", "Public source exceeded the response budget")
	}
	media, p, err := mime.ParseMediaType(reply.Header.Get("Content-Type"))
	if err != nil || media != kind || (p["charset"] != "" && !strings.EqualFold(p["charset"], "utf-8")) || !utf8.Valid(reply.Body) {
		return Changed()
	}
	return nil
}
func Decode(body []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	if d.Decode(into) != nil || d.Decode(new(any)) != io.EOF {
		return Changed()
	}
	return nil
}
func Attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
func Class(n *html.Node, name string) bool {
	for _, s := range strings.Fields(Attr(n, "class")) {
		if s == name {
			return true
		}
	}
	return false
}
func Nodes(n *html.Node, match func(*html.Node) bool) []*html.Node {
	out := []*html.Node{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && match(n) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}
func Text(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Data {
		case "script", "style", "svg", "form", "iframe", "object", "embed", "input", "button":
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		switch n.Data {
		case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "br":
			b.WriteByte('\n')
		case "td", "th":
			b.WriteString(" | ")
		}
	}
	walk(n)
	lines := []string{}
	for _, s := range strings.Split(b.String(), "\n") {
		s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return ' '
			}
			return r
		}, s)), " ")
		if s != "" {
			lines = append(lines, s)
		}
	}
	return strings.Join(lines, "\n")
}
func Plain(raw string) string {
	n, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	return Text(n)
}
func Field(k, label, v string) contracts.PublicField {
	return contracts.PublicField{Key: k, Label: label, Value: v}
}
func Bounded(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s, true
}
func Content(n *html.Node, base *url.URL) *contracts.PublicContent {
	text, truncated := Bounded(Text(n), 48<<10)
	links := []contracts.PublicLink{}
	seen := map[string]bool{}
	for _, a := range Nodes(n, func(n *html.Node) bool { return n.Data == "a" }) {
		u, err := url.Parse(Attr(a, "href"))
		if err != nil {
			continue
		}
		u = base.ResolveReference(u)
		if u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Port() != "" || len(u.String()) > 2048 {
			continue
		}
		u.Fragment = ""
		if seen[u.String()] {
			continue
		}
		seen[u.String()] = true
		title := Text(a)
		if title == "" {
			continue
		}
		var titleTruncated bool
		title, titleTruncated = Bounded(title, 512)
		truncated = truncated || titleTruncated
		links = append(links, contracts.PublicLink{Title: title, URL: u.String(), Kind: "source_link"})
		if len(links) == 32 {
			truncated = true
			break
		}
	}
	return &contracts.PublicContent{Text: text, Links: links, Truncated: truncated}
}
func Response(provider, source, coverage string, items []contracts.Item) contracts.Response {
	return contracts.Response{SchemaVersion: "1", Data: contracts.Data{Items: items}, Meta: contracts.Meta{Completeness: "complete", Sources: []contracts.Source{{Provider: provider, URL: source, Status: "ok", Coverage: coverage}}, FetchedAt: time.Now().UTC(), Timezone: "Asia/Shanghai"}, Warnings: []contracts.Warning{}}
}

// Cursor binds an offset to a query and a short-lived source snapshot. The
// untrusted cursor never contains a destination, header, or credential.
type Cursor struct {
	Version int    `json:"v"`
	ID      string `json:"id"`
	Query   string `json:"query"`
	Limit   int    `json:"limit"`
	Page    int    `json:"page"`
	Offset  int    `json:"offset"`
	Digest  string `json:"digest"`
	Expires int64  `json:"expires"`
}

func Start(in contracts.ListInput, id, query string, maxPage int) (Cursor, error) {
	c := Cursor{Version: 1, ID: id, Query: query, Limit: in.Limit, Page: 1, Expires: time.Now().Add(15 * time.Minute).Unix()}
	if in.Limit < 1 || in.Limit > 100 {
		return c, Invalid()
	}
	if in.Cursor == "" {
		return c, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(in.Cursor)
	if err != nil || len(b) > 2048 {
		return c, Invalid()
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.Version != 1 || c.ID != id || c.Query != query || c.Limit != in.Limit || c.Page < 1 || c.Page > maxPage || c.Offset < 0 || c.Offset > 100 || len(c.Digest) != 64 || c.Expires <= time.Now().Unix() || c.Expires > time.Now().Add(15*time.Minute).Unix() {
		return c, Invalid()
	}
	return c, nil
}
func Digest(v any) string {
	b, _ := json.Marshal(v)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
func (c Cursor) String() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}
func Finish(r contracts.Response, c Cursor, items []contracts.Item, more bool) contracts.Response {
	end := c.Offset + c.Limit
	if end > len(items) {
		end = len(items)
	}
	r.Data.Items = items[c.Offset:end]
	if end < len(items) {
		c.Offset = end
		r.Meta.HasMore = true
	} else if more {
		c.Page++
		c.Offset = 0
		c.Digest = ""
		r.Meta.HasMore = true
	}
	if r.Meta.HasMore {
		if c.Digest == "" {
			c.Digest = strings.Repeat("0", 64)
		}
		s := c.String()
		r.Meta.NextCursor = &s
		r.Meta.Completeness = "partial"
	}
	return r
}
