package engine

import (
	"path"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
)

func projectStorage(id string, q contracts.CampusQuery, r contracts.CampusRecord) (contracts.CampusRecord, error) {
	bad := func() (contracts.CampusRecord, error) {
		return contracts.CampusRecord{}, contracts.Fail("UPSTREAM_CHANGED", "Invalid fixed personal storage view")
	}
	date := func(v string, required bool) bool {
		if v == "" {
			return !required
		}
		if !safeCampusText(v, 64) {
			return false
		}
		_, e := time.Parse(time.RFC3339, v)
		return e == nil
	}
	s := r.Storage
	if !contracts.StorageQueryValid(id, q) || r.ResourceRef != q.ResourceRef || s == nil || !contracts.ValidPanPath(s.Path, false) || r.Title != path.Base(s.Path) || (s.Kind != "file" && s.Kind != "dir") {
		return bad()
	}
	p := &contracts.StorageRecord{Path: s.Path, Kind: s.Kind}
	if s.Kind == "file" {
		if s.Size == nil || *s.Size < 0 {
			return bad()
		}
		n := *s.Size
		p.Size = &n
	} else if s.Size != nil {
		return bad()
	}
	switch id {
	case contracts.PanSearchCapability:
		if !date(s.ModifiedAt, false) {
			return bad()
		}
		p.ModifiedAt = s.ModifiedAt
	case contracts.PanHistoryCapability:
		if s.Kind != "file" || s.Path != q.Path || s.HistoryID < 0 || s.VersionID < 1 || s.Latest == nil || (!*s.Latest && s.HistoryID < 1) || !date(s.CreatedAt, true) {
			return bad()
		}
		b := *s.Latest
		p.HistoryID, p.VersionID, p.Latest, p.CreatedAt = s.HistoryID, s.VersionID, &b, s.CreatedAt
		if b {
			p.HistoryID = 0
		}
	case contracts.PanRecycleCapability:
		if s.RecycledID < 1 || s.RemainingDays == nil || *s.RemainingDays < 0 || !date(s.RemovedAt, true) {
			return bad()
		}
		n := *s.RemainingDays
		p.RecycledID, p.RemovedAt, p.RemainingDays = s.RecycledID, s.RemovedAt, &n
	default:
		return bad()
	}
	if r.Ref != contracts.StorageRecordRef(id, *p) {
		return bad()
	}
	return contracts.CampusRecord{ResourceRef: q.ResourceRef, Ref: r.Ref, Title: r.Title, Storage: p}, nil
}
