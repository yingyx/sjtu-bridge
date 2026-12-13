package broker

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

// Only these application fields may cross the owner IPC boundary.
type appSummary struct {
	ID         string    `json:"id"`
	Active     bool      `json:"active"`
	Expires    time.Time `json:"expires"`
	Generation uint64    `json:"generation"`
}

type grantSummary struct {
	storage.Grant
	Status string `json:"status"`
}

func grantStatus(s storage.State, g storage.Grant, now time.Time) string {
	a, c := s.Apps[g.ClientID], s.Credentials[g.CredentialID]
	switch {
	case !g.Active || !a.Active || !c.Active:
		return "revoked"
	case !now.Before(g.Expires) || !now.Before(a.Expires) || c.Expires != nil && !now.Before(*c.Expires):
		return "expired"
	default:
		return "active"
	}
}

type statusRecord struct {
	App        *appSummary         `json:"app,omitempty"`
	Credential *storage.Credential `json:"credential,omitempty"`
	Grant      *grantSummary       `json:"grant,omitempty"`
}

type statusPage struct {
	Revision uint64         `json:"revision"`
	Offset   int            `json:"offset"`
	Total    int            `json:"total"`
	Items    []statusRecord `json:"items"`
}

func statusChanged() error {
	return contracts.Fail("STATUS_CHANGED", "Management state changed during pagination; repeat the status query")
}

// A stable order and revision allow stateless pages. A client can ask for
// just its selected app's grants without transferring other apps' scopes.
func buildStatusPage(s storage.State, q AdminRequest, now time.Time) (statusPage, error) {
	var page statusPage
	if q.ClientID != "" && !name.MatchString(q.ClientID) || q.StatusView != "" && q.StatusView != "grants" && q.StatusView != "credentials" {
		return page, contracts.Fail("INVALID_ARGUMENT", "Invalid status filter")
	}
	if q.StatusOffset != 0 && q.StatusRevision != s.Revision {
		return page, statusChanged()
	}
	var rows []statusRecord
	if q.StatusView == "" {
		for _, id := range slices.Sorted(maps.Keys(s.Apps)) {
			if q.ClientID != "" && id != q.ClientID {
				continue
			}
			a := s.Apps[id]
			rows = append(rows, statusRecord{App: &appSummary{a.ID, a.Active, a.Expires, a.Generation}})
		}
	}
	if q.StatusView != "grants" {
		for _, id := range slices.Sorted(maps.Keys(s.Credentials)) {
			c := s.Credentials[id]
			rows = append(rows, statusRecord{Credential: &c})
		}
	}
	if q.StatusView != "credentials" {
		for _, id := range slices.Sorted(maps.Keys(s.Grants)) {
			g := s.Grants[id]
			if q.ClientID != "" && g.ClientID != q.ClientID {
				continue
			}
			rows = append(rows, statusRecord{Grant: &grantSummary{Grant: g, Status: grantStatus(s, g, now)}})
		}
	}
	if q.StatusOffset < 0 || q.StatusOffset > len(rows) {
		return page, contracts.Fail("INVALID_ARGUMENT", "Invalid status offset")
	}
	page = statusPage{Revision: s.Revision, Offset: q.StatusOffset, Total: len(rows), Items: []statusRecord{}}
	header, _ := json.Marshal(page)
	size := len(header)
	for _, row := range rows[q.StatusOffset:] {
		raw, err := json.Marshal(row)
		if err != nil {
			return statusPage{}, storageError()
		}
		if size+len(raw)+1 > contracts.MaxJSONBytes {
			if len(page.Items) == 0 {
				return statusPage{}, contracts.Fail("RESPONSE_TOO_LARGE", "Single status record exceeds response limit")
			}
			break
		}
		size += len(raw) + 1
		page.Items = append(page.Items, row)
	}
	return page, nil
}

// Reassemble in memory only after all pages pass their consistency checks.
// An interrupted listing must never look like an empty or partial account.
func readStatus(q AdminRequest, out any, fetch func(AdminRequest, *statusPage) error) error {
	invalid := contracts.Fail("RESPONSE_INCOMPLETE", "Incomplete Broker management snapshot")
	apps := []appSummary{}
	credentials := map[string]storage.Credential{}
	grants := map[string]grantSummary{}
	q.Action, q.StatusOffset, q.StatusRevision = "status_page", 0, 0
	total := -1
	for {
		var page statusPage
		if err := fetch(q, &page); err != nil {
			return err
		}
		if total < 0 {
			total, q.StatusRevision = page.Total, page.Revision
		}
		if page.Revision != q.StatusRevision {
			return statusChanged()
		}
		if page.Total != total || total < 0 || total > storage.MaxGrants+512 || page.Offset != q.StatusOffset || page.Items == nil || len(page.Items) > total-page.Offset || len(page.Items) == 0 && total != 0 {
			return invalid
		}
		for _, r := range page.Items {
			switch {
			case r.App != nil && r.Credential == nil && r.Grant == nil:
				if q.StatusView != "" || q.ClientID != "" && r.App.ID != q.ClientID || len(apps) > 0 && apps[len(apps)-1].ID >= r.App.ID {
					return invalid
				}
				apps = append(apps, *r.App)
			case r.Credential != nil && r.App == nil && r.Grant == nil:
				if _, dup := credentials[r.Credential.ID]; dup || q.StatusView == "grants" || r.Credential.ID == "" {
					return invalid
				}
				credentials[r.Credential.ID] = *r.Credential
			case r.Grant != nil && r.App == nil && r.Credential == nil:
				if _, dup := grants[r.Grant.ID]; dup || q.StatusView == "credentials" || r.Grant.ID == "" || q.ClientID != "" && r.Grant.ClientID != q.ClientID {
					return invalid
				}
				grants[r.Grant.ID] = *r.Grant
			default:
				return invalid
			}
		}
		q.StatusOffset += len(page.Items)
		if q.StatusOffset == total {
			break
		}
	}
	raw, err := json.Marshal(map[string]any{"revision": q.StatusRevision, "apps": apps, "credentials": credentials, "grants": grants, "jaccount": "portal_specific_identity_required"})
	if err != nil || json.Unmarshal(raw, out) != nil {
		return invalid
	}
	return nil
}
