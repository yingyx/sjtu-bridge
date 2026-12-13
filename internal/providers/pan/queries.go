package pan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/providers/sso"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

// Search IDs occupy one path segment; token grammars also allow slash and dots.
var searchID = regexp.MustCompile(`^[A-Za-z0-9_~+=.-]+$`)

func validSearchID(v string) bool {
	return len(v) <= 1024 && searchID.MatchString(v) && v != "." && v != ".." && v != "space-contents"
}
func markerValue(v string) bool {
	n, e := strconv.ParseUint(v, 10, 63)
	return e == nil && strconv.FormatUint(n, 10) == v
}

func storageAllowed(u *url.URL) bool {
	if !transport.ExactHTTPS(u, Host) {
		return false
	}
	q, ok := sso.Values(u, 6)
	if !ok {
		return false
	}
	seg := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(seg) >= 7 && seg[0] == "user" && seg[1] == "v1" && seg[2] == "history" && seg[3] == "1" && spaceID.MatchString(seg[4]) && seg[5] == "history-list" && contracts.ValidPanPath(strings.Join(seg[6:], "/"), false) {
		return pagingQuery(q, "user_token", "creationTime", "desc")
	}
	if len(seg) != 5 && len(seg) != 6 {
		return false
	}
	if seg[0] != "api" || seg[1] != "v1" || !spaceID.MatchString(seg[3]) || !spaceID.MatchString(seg[4]) {
		return false
	}
	switch seg[2] {
	case "recycled":
		return len(seg) == 5 && pagingQuery(q, "access_token", "removalTime", "desc")
	case "search":
		if len(seg) != 6 || !tokenPattern.MatchString(q.Get("access_token")) {
			return false
		}
		if seg[5] == "space-contents" {
			return len(q) == 1
		}
		return validSearchID(seg[5]) && len(q) == 2 && markerValue(q.Get("marker"))
	}
	return false
}
func pagingQuery(q url.Values, token, order, direction string) bool {
	if len(q) != 5 || !tokenPattern.MatchString(q.Get(token)) || q.Get("order_by") != order || q.Get("order_by_type") != direction {
		return false
	}
	p, e := strconv.Atoi(q.Get("page"))
	n, er := strconv.Atoi(q.Get("page_size"))
	return e == nil && er == nil && p >= 1 && p <= 100 && n >= 1 && n <= 100 && q.Get("page") == strconv.Itoa(p) && q.Get("page_size") == strconv.Itoa(n)
}
func (x *fileSession) storageJSON(ctx context.Context, route string, q url.Values, body []byte, out any) error {
	u := &url.URL{Scheme: "https", Host: Host, Path: route, RawQuery: q.Encode()}
	if !storageAllowed(u) {
		return contracts.Fail("PERMISSION_DENIED", "Pan query destination denied")
	}
	h := http.Header{"Accept": {"application/json"}}
	var e error
	var r transport.Reply
	if body == nil {
		r, e = x.service.Portal.Get(ctx, u, h)
	} else {
		h.Set("Content-Type", "application/json")
		r, e = x.service.Portal.Post(ctx, u, h, body)
	}
	u.RawQuery = ""
	defer clear(r.Body)
	if e != nil {
		return requestError(ctx, e)
	}
	return decode(r, out)
}
func searchChanged(stage string) error {
	return contracts.Fail("UPSTREAM_CHANGED", "Pan search response changed at "+stage)
}

type storageWire struct {
	fileWire
	ID         int64    `json:"id"`
	Version    int64    `json:"version"`
	Latest     *bool    `json:"isLatestVersion"`
	Creation   string   `json:"creationTime"`
	RecycledID int64    `json:"recycledItemId"`
	Original   []string `json:"originalPath"`
	Space      string   `json:"spaceId"`
	Removal    string   `json:"removalTime"`
	Remaining  *int     `json:"remainingTime"`
}
type storagePage struct {
	Total    *int            `json:"totalNum"`
	Contents []storageWire   `json:"contents"`
	SearchID string          `json:"searchId"`
	More     *bool           `json:"hasMore"`
	Finished *bool           `json:"searchFinished"`
	Marker   json.RawMessage `json:"nextMarker"`
}

// Only bounded continuation metadata is retained, never private search results.
// Empty asynchronous pages may repeat marker; callers explicitly request each
// continuation and a separate counter bounds pending pages.
type searchContinuation struct {
	ID         string `json:"id"`
	Marker     string `json:"marker"`
	Library    string `json:"library"`
	Space      string `json:"space"`
	QueryHash  string `json:"query_hash"`
	Pages      int    `json:"pages"`
	EmptyPages int    `json:"empty_pages"`
}

func searchQueryHash(q contracts.CampusQuery) string {
	sum := sha256.Sum256([]byte(q.AccountRef + "\x00" + q.Query))
	return hex.EncodeToString(sum[:])
}
func searchMarker(raw json.RawMessage) (string, bool) {
	v := string(raw)
	if len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &v) != nil {
			return "", false
		}
	}
	return v, markerValue(v)
}
func storageTime(v string, required bool) bool {
	if v == "" {
		return !required
	}
	if len(v) > 64 {
		return false
	}
	_, e := time.Parse(time.RFC3339, v)
	return e == nil
}
func storageSize(raw json.RawMessage) (*int64, error) {
	v := string(raw)
	if len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &v) != nil {
			return nil, changed()
		}
	}
	n, e := strconv.ParseInt(v, 10, 64)
	if e != nil || n < 0 || strconv.FormatInt(n, 10) != v {
		return nil, changed()
	}
	return &n, nil
}
func (s *Service) readStorage(ctx context.Context, secret []byte, account string, q contracts.CampusQuery, next string) (domain.CampusPage, error) {
	id := map[string]string{"pan_search_v1": contracts.PanSearchCapability, "pan_history_v1": contracts.PanHistoryCapability, "pan_recycle_v1": contracts.PanRecycleCapability}[q.View]
	r, ok := contracts.StorageRules(id)
	if !ok || !contracts.StorageQueryValid(id, q) || q.AccountRef != account {
		return domain.CampusPage{}, contracts.Fail("INVALID_ARGUMENT", "Invalid personal Pan query")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	x, e := s.openFiles(ctx, secret, account)
	if e != nil {
		return domain.CampusPage{}, e
	}
	defer x.close()
	out := domain.CampusPage{AccountRef: account, Coverage: r.Coverage, Rows: []contracts.CampusRecord{}}
	var page storagePage
	n := 1
	if id == contracts.PanSearchCapability {
		route := "/api/v1/search/" + x.library + "/" + x.space + "/"
		params := url.Values{"access_token": {string(x.access)}}
		var b []byte
		c := searchContinuation{Library: x.library, Space: x.space, QueryHash: searchQueryHash(q)}
		if next == "" {
			route += "space-contents"
			b, _ = json.Marshal(map[string]any{"keyword": q.Query, "scope": "", "type": "all"})
		} else {
			if len(next) > 4096 || json.Unmarshal([]byte(next), &c) != nil || !validSearchID(c.ID) || !markerValue(c.Marker) || c.Library != x.library || c.Space != x.space || c.QueryHash != searchQueryHash(q) || c.Pages < 1 || c.Pages >= 100 || c.EmptyPages < 0 || c.EmptyPages >= 10 {
				return out, contracts.Fail("CURSOR_INVALID", "Invalid Pan search continuation")
			}
			route += c.ID
			params.Set("marker", c.Marker)
		}
		if e = x.storageJSON(ctx, route, params, b, &page); e != nil {
			return out, e
		}
		if page.More == nil {
			return out, searchChanged("has_more_missing")
		}
		if page.Contents == nil {
			return out, searchChanged("contents_missing")
		}
		if len(page.Contents) > 20 {
			return out, searchChanged("contents_page_bound")
		}
		if page.Finished != nil && !*page.Finished && !*page.More {
			return out, searchChanged("unfinished_without_more")
		}
		if page.SearchID != "" && !validSearchID(page.SearchID) {
			return out, searchChanged("search_id_shape")
		}
		if *page.More {
			// searchId is opaque continuation state, not the authorization identity.
			// Consume the current first-party response just like the official SDK;
			// a signed ID may rotate while account/query/own-space stay bound.
			if page.SearchID != "" {
				c.ID = page.SearchID
			}
			marker, valid := searchMarker(page.Marker)
			if !validSearchID(c.ID) {
				return out, searchChanged("search_id_missing")
			}
			if !valid {
				return out, searchChanged("marker_shape")
			}
			if next == "" && len(page.Contents) > 0 && marker == "0" {
				return out, searchChanged("initial_nonempty_zero_marker")
			}
			if next != "" {
				before, _ := strconv.ParseUint(c.Marker, 10, 63)
				after, _ := strconv.ParseUint(marker, 10, 63)
				if after < before || (after == before && (len(page.Contents) > 0 || (page.Finished != nil && *page.Finished))) {
					return out, searchChanged("marker_regressed_or_nonprogressing")
				}
			}
			c.Marker = marker
			c.Pages++
			if len(page.Contents) == 0 {
				c.EmptyPages++
			} else {
				c.EmptyPages = 0
			}
			if c.Pages >= 100 || c.EmptyPages >= 10 {
				return out, contracts.Fail("RESULT_LIMIT_EXCEEDED", "Pan search continuation bound reached")
			}
			b, _ = json.Marshal(c)
			out.Next = string(b)
		}
	} else {
		if next != "" {
			n, e = strconv.Atoi(next)
			if e != nil || n < 2 || n > 100 || strconv.Itoa(n) != next {
				return out, contracts.Fail("CURSOR_INVALID", "Invalid Pan query page")
			}
		}
		params := url.Values{"page": {strconv.Itoa(n)}, "page_size": {strconv.Itoa(q.Limit)}, "order_by_type": {"desc"}}
		route := ""
		if id == contracts.PanHistoryCapability {
			if _, e = s.fileInfo(ctx, x, q.Path); e != nil {
				return out, e
			}
			route = "/user/v1/history/1/" + x.space + "/history-list/" + q.Path
			params.Set("user_token", string(x.token))
			params.Set("order_by", "creationTime")
		} else {
			route = "/api/v1/recycled/" + x.library + "/" + x.space
			params.Set("access_token", string(x.access))
			params.Set("order_by", "removalTime")
		}
		if e = x.storageJSON(ctx, route, params, nil, &page); e != nil {
			return out, e
		}
		if page.Total == nil || *page.Total < 0 || *page.Total > 10000 || page.Contents == nil {
			return out, changed()
		}
		remaining := *page.Total - (n-1)*q.Limit
		if remaining < 0 || (remaining == 0 && n > 1) || len(page.Contents) != min(q.Limit, remaining) {
			return out, changed()
		}
		if n*q.Limit < *page.Total {
			if n == 100 {
				return out, contracts.Fail("RESULT_LIMIT_EXCEEDED", "Pan page bound reached")
			}
			out.Next = strconv.Itoa(n + 1)
		}
	}
	seen := map[string]bool{}
	for _, w := range page.Contents {
		if w.Space != "" && w.Space != x.space {
			return out, contracts.Fail("PERMISSION_DENIED", "Pan result belongs to a different space")
		}
		p := strings.Join(w.Path, "/")
		kind := w.Kind
		v := &contracts.StorageRecord{}
		switch id {
		case contracts.PanSearchCapability:
			if !contracts.ValidPanPath(p, false) || path.Base(p) != w.Name || !storageTime(w.Modified, false) {
				return out, searchChanged("entry_path_name_or_time")
			}
			v.ModifiedAt = w.Modified
		case contracts.PanHistoryCapability:
			p = q.Path
			kind = "file"
			if w.Name != path.Base(p) || w.ID < 0 || w.Version < 1 || w.Latest == nil || (!*w.Latest && w.ID < 1) || !storageTime(w.Creation, true) || (w.Kind != "" && w.Kind != "file") {
				return out, changed()
			}
			v.HistoryID, v.VersionID, v.Latest, v.CreatedAt = w.ID, w.Version, w.Latest, w.Creation
			if *w.Latest {
				v.HistoryID = 0
			}
		case contracts.PanRecycleCapability:
			p = strings.Join(w.Original, "/")
			if !contracts.ValidPanPath(p, false) || w.Name != path.Base(p) || w.RecycledID < 1 || w.Remaining == nil || *w.Remaining < 0 || !storageTime(w.Removal, true) {
				return out, changed()
			}
			v.RecycledID, v.RemovedAt, v.RemainingDays = w.RecycledID, w.Removal, w.Remaining
		}
		if kind != "file" && kind != "dir" {
			return out, contracts.Fail("UNSUPPORTED", "Pan returned an unsupported object type")
		}
		v.Path, v.Kind = p, kind
		if kind == "file" {
			v.Size, e = storageSize(w.Size)
			if e != nil {
				return out, e
			}
		}
		ref := contracts.StorageRecordRef(id, *v)
		if seen[ref] {
			return out, changed()
		}
		seen[ref] = true
		out.Rows = append(out.Rows, contracts.CampusRecord{ResourceRef: q.ResourceRef, Ref: ref, Title: path.Base(p), Storage: v})
	}
	return out, nil
}
