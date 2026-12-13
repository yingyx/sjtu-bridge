package pan

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

func storageQuery(id string) contracts.CampusQuery {
	r, _ := contracts.StorageRules(id)
	q := contracts.CampusQuery{AccountRef: "pan:user:1:42", View: r.View, Limit: 20}
	switch id {
	case contracts.PanSearchCapability:
		q.ResourceRef = "pan:search:self"
		q.Query = "notes"
	case contracts.PanHistoryCapability:
		q.ResourceRef = "pan:files:self"
		q.Path = "new.txt"
	default:
		q.ResourceRef = "pan:recycle:self"
	}
	return q
}
func queryReply(t *testing.T, body string) (*Service, *writeFake) {
	t.Helper()
	s, f, flow, exists := setupWrite(t)
	*exists = true
	old := flow.override
	flow.override = func(r request) (transport.Reply, error, bool) {
		if strings.HasPrefix(r.path, "/api/v1/search/") || strings.HasPrefix(r.path, "/user/v1/history/") || strings.HasPrefix(r.path, "/api/v1/recycled/") {
			return jsonReply(body), nil, true
		}
		return old(r)
	}
	return s, f
}

const searchFile = `{"type":"file","name":"notes.txt","path":["notes.txt"],"size":"4","modificationTime":"2030-01-01T00:00:00Z"}`

func TestStorageSearchAsyncPagesRetainContinuation(t *testing.T) {
	s, f, flow, _ := setupWrite(t)
	old := flow.override
	calls := 0
	flow.override = func(r request) (transport.Reply, error, bool) {
		if !strings.HasPrefix(r.path, "/api/v1/search/") {
			return old(r)
		}
		calls++
		switch calls {
		case 1:
			if r.method != "POST" || r.path != "/api/v1/search/lib/self/space-contents" || r.body != `{"keyword":"notes","scope":"","type":"all"}` {
				t.Fatal("initial scoped search request changed")
			}
			return jsonReply(`{"searchId":"synthetic-search","searchFinished":false,"hasMore":true,"nextMarker":0,"contents":[]}`), nil, true
		case 2:
			if r.method != "GET" || r.path != "/api/v1/search/lib/self/synthetic-search" || r.query.Get("marker") != "0" {
				t.Fatal("continuation route or zero marker changed")
			}
			return jsonReply(`{"searchId":"synthetic-search","searchFinished":false,"hasMore":true,"nextMarker":0,"contents":[]}`), nil, true
		case 3:
			return jsonReply(`{"searchId":"synthetic-search-rotated","searchFinished":true,"hasMore":true,"nextMarker":1,"contents":[` + searchFile + `]}`), nil, true
		default:
			if r.path != "/api/v1/search/lib/self/synthetic-search-rotated" || r.query.Get("marker") != "1" {
				t.Fatal("rotated continuation ID was not consumed")
			}
			return jsonReply(`{"searchId":"synthetic-search-rotated","searchFinished":true,"hasMore":false,"contents":[]}`), nil, true
		}
	}
	q := storageQuery(contracts.PanSearchCapability)
	next := ""
	for i, want := range []int{0, 0, 1, 0} {
		p, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, next)
		if e != nil || len(p.Rows) != want {
			t.Fatalf("page %d: rows=%d error=%v", i, len(p.Rows), e)
		}
		if i < 3 && (p.Next == "" || p.Next == next) {
			t.Fatal("pending page lost its bounded continuation")
		}
		next = p.Next
	}
	if next != "" || calls != 4 {
		t.Fatal("search completion changed")
	}
	for _, r := range f.requests {
		if strings.HasPrefix(r.path, "/api/v1/search/") && (r.header.Get("Cookie") != "" || len(r.query) > 2) {
			t.Fatal("search request escaped fixed token transport")
		}
	}
}

func TestStorageSearchRejectsMalformedOrIncompletePages(t *testing.T) {
	for name, body := range map[string]string{
		"missing contents":   `{"hasMore":false}`,
		"null contents":      `{"hasMore":false,"contents":null}`,
		"missing completion": `{"contents":[]}`,
		"invalid search id":  `{"hasMore":true,"searchId":"../other","nextMarker":0,"contents":[]}`,
		"missing marker":     `{"hasMore":true,"searchId":"synthetic-search","contents":[]}`,
		"negative marker":    `{"hasMore":true,"searchId":"synthetic-search","nextMarker":-1,"contents":[]}`,
		"null size":          `{"hasMore":false,"contents":[{"name":"notes.txt","path":["notes.txt"],"type":"file","size":null}]}`,
		"duplicate":          `{"hasMore":false,"contents":[` + searchFile + `,` + searchFile + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := queryReply(t, body)
			q := storageQuery(contracts.PanSearchCapability)
			_, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, "")
			errCode(t, e, "UPSTREAM_CHANGED")
		})
	}
	s, _ := queryReply(t, `{"hasMore":false,"contents":[{"name":"notes.txt","path":["notes.txt"],"type":"file","size":4,"spaceId":"other"}]}`)
	q := storageQuery(contracts.PanSearchCapability)
	_, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, "")
	errCode(t, e, "PERMISSION_DENIED")
}

func TestStorageSearchContinuationBindingAndBounds(t *testing.T) {
	q := storageQuery(contracts.PanSearchCapability)
	base := searchContinuation{ID: "synthetic-search", Marker: "0", Library: "lib", Space: "self", QueryHash: searchQueryHash(q), Pages: 1}
	for name, change := range map[string]func(*searchContinuation){"space": func(c *searchContinuation) { c.Space = "other" }, "library": func(c *searchContinuation) { c.Library = "other" }, "query": func(c *searchContinuation) { c.QueryHash = "other" }, "dot": func(c *searchContinuation) { c.ID = ".." }, "page bound": func(c *searchContinuation) { c.Pages = 100 }, "empty bound": func(c *searchContinuation) { c.EmptyPages = 10 }} {
		t.Run(name, func(t *testing.T) {
			s, f := queryReply(t, `{"hasMore":false,"contents":[]}`)
			c := base
			change(&c)
			b, _ := json.Marshal(c)
			_, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, string(b))
			errCode(t, e, "CURSOR_INVALID")
			for _, r := range f.requests {
				if strings.HasPrefix(r.path, "/api/v1/search/") {
					t.Fatal("invalid cursor reached search endpoint")
				}
			}
		})
	}
	for name, body := range map[string]string{
		"nonempty repeated marker": `{"hasMore":true,"nextMarker":0,"contents":[` + searchFile + `]}`,
		"invalid rotated search":   `{"hasMore":true,"searchId":"../other","nextMarker":1,"contents":[]}`,
		"finished repeated empty":  `{"hasMore":true,"searchFinished":true,"nextMarker":0,"contents":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := queryReply(t, body)
			b, _ := json.Marshal(base)
			_, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, string(b))
			errCode(t, e, "UPSTREAM_CHANGED")
		})
	}
	s, _ := queryReply(t, `{"hasMore":true,"nextMarker":0,"contents":[]}`)
	c := base
	c.EmptyPages = 9
	b, _ := json.Marshal(c)
	_, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, string(b))
	errCode(t, e, "RESULT_LIMIT_EXCEEDED")
}

func TestStorageHistoryLatestWithoutIDAndPagination(t *testing.T) {
	q := storageQuery(contracts.PanHistoryCapability)
	q.Limit = 1
	s, f, flow, exists := setupWrite(t)
	*exists = true
	old := flow.override
	flow.override = func(r request) (transport.Reply, error, bool) {
		if !strings.HasPrefix(r.path, "/user/v1/history/") {
			return old(r)
		}
		if r.method != "GET" || r.path != "/user/v1/history/1/self/history-list/new.txt" || r.query.Get("order_by") != "creationTime" || r.query.Get("page_size") != "1" {
			t.Fatal("history route changed")
		}
		entry := `{"version":2,"isLatestVersion":true,"name":"new.txt","size":4,"creationTime":"2030-01-01T00:00:00Z"}`
		if r.query.Get("page") == "2" {
			entry = `{"id":1,"version":2,"isLatestVersion":false,"name":"new.txt","size":3,"creationTime":"2029-01-01T00:00:00Z"}`
		}
		return jsonReply(`{"totalNum":2,"contents":[` + entry + `]}`), nil, true
	}
	p, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, "")
	if e != nil || len(p.Rows) != 1 || p.Next != "2" || p.Rows[0].Storage.HistoryID != 0 || !*p.Rows[0].Storage.Latest {
		t.Fatal("latest history without id rejected", e)
	}
	p2, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, p.Next)
	if e != nil || len(p2.Rows) != 1 || p2.Next != "" || p2.Rows[0].Storage.HistoryID != 1 || p2.Rows[0].Ref == p.Rows[0].Ref {
		t.Fatal("historical version pagination changed", e)
	}
	for _, r := range f.requests {
		if strings.Contains(r.path, "history") && r.query.Has("access_token") {
			t.Fatal("wrong token forwarded to history wrapper")
		}
	}
}

func TestStorageHistoryRecycleFailClosed(t *testing.T) {
	for name, body := range map[string]string{
		"missing historical id": `{"totalNum":1,"contents":[{"name":"new.txt","version":1,"isLatestVersion":false,"size":4,"creationTime":"2030-01-01T00:00:00Z"}]}`,
		"invalid creation":      `{"totalNum":1,"contents":[{"name":"new.txt","version":1,"isLatestVersion":true,"size":4,"creationTime":"invalid"}]}`,
		"mismatched total":      `{"totalNum":1,"contents":[]}`,
		"missing total":         `{"contents":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := queryReply(t, body)
			q := storageQuery(contracts.PanHistoryCapability)
			_, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, "")
			errCode(t, e, "UPSTREAM_CHANGED")
		})
	}
	q := storageQuery(contracts.PanRecycleCapability)
	s, f := queryReply(t, `{"totalNum":1,"nextMarker":"opaque-unused-marker","contents":[{"recycledItemId":7,"spaceId":"self","originalPath":["folder","old.txt"],"name":"old.txt","type":"file","size":"0","removalTime":"2030-01-01T00:00:00Z","remainingTime":0}]}`)
	p, e := s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, "")
	if e != nil || len(p.Rows) != 1 || p.Rows[0].Storage.RecycledID != 7 || p.Rows[0].Storage.HistoryID != 0 || *p.Rows[0].Storage.Size != 0 {
		t.Fatal("recycle fixed view", e)
	}
	for _, r := range f.requests {
		if strings.HasPrefix(r.path, "/api/v1/recycled/") && (r.method != "GET" || r.query.Get("order_by") != "removalTime") {
			t.Fatal("recycle read changed")
		}
	}
	s, _ = queryReply(t, `{"totalNum":0,"contents":[]}`)
	_, e = s.Read(context.Background(), []byte(syntheticRoot), q.AccountRef, q, "2")
	errCode(t, e, "UPSTREAM_CHANGED")
}

func TestStorageDestinationAndSizeBounds(t *testing.T) {
	for _, raw := range []string{"null", "-1", "1.5", "1e3", "\"01\"", "9223372036854775808", "\"\""} {
		t.Run(raw, func(t *testing.T) {
			if _, e := storageSize(json.RawMessage(raw)); e == nil {
				t.Fatal("invalid size accepted")
			}
		})
	}
	for _, raw := range []string{"0", "\"0\"", "9223372036854775807"} {
		if _, e := storageSize(json.RawMessage(raw)); e != nil {
			t.Fatal("valid size rejected", e)
		}
	}
	for _, tc := range []struct {
		segment, marker string
		want            bool
	}{{"synthetic-search", "0", true}, {"synthetic-search", "01", false}, {".", "0", false}, {"..", "0", false}, {"nested/search", "0", false}, {"synthetic-search", "-1", false}} {
		u := &url.URL{Scheme: "https", Host: Host, Path: "/api/v1/search/lib/self/" + tc.segment, RawQuery: url.Values{"access_token": {syntheticToken}, "marker": {tc.marker}}.Encode()}
		if storageAllowed(u) != tc.want {
			t.Fatal(fmt.Sprintf("unexpected destination verdict %q %q", tc.segment, tc.marker))
		}
	}
}
