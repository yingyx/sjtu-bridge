package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
)

func storageProjectionFixture(id string) (contracts.CampusQuery, contracts.CampusRecord) {
	rules, _ := contracts.StorageRules(id)
	q := contracts.CampusQuery{AccountRef: "pan:user:1:42", View: rules.View, Limit: 20}
	size := int64(4)
	latest := true
	remaining := 0
	s := &contracts.StorageRecord{Path: "new.txt", Kind: "file", Size: &size, ModifiedAt: "2030-01-01T00:00:00Z"}
	switch id {
	case contracts.PanSearchCapability:
		q.ResourceRef = "pan:search:self"
		q.Query = "notes"
	case contracts.PanHistoryCapability:
		q.ResourceRef = "pan:files:self"
		q.Path = "new.txt"
		s.VersionID = 2
		s.Latest = &latest
		s.CreatedAt = "2030-01-01T00:00:00Z"
	case contracts.PanRecycleCapability:
		q.ResourceRef = "pan:recycle:self"
		s.RecycledID = 7
		s.RemainingDays = &remaining
		s.RemovedAt = "2030-01-01T00:00:00Z"
	}
	return q, contracts.CampusRecord{ResourceRef: q.ResourceRef, Ref: contracts.StorageRecordRef(id, *s), Title: "new.txt", Storage: s}
}
func TestStorageViewsStripUnrelatedFieldsAndCopyPointers(t *testing.T) {
	for _, id := range contracts.StorageIDs() {
		t.Run(id, func(t *testing.T) {
			q, r := storageProjectionFixture(id)
			r.Sender = "synthetic@example.invalid"
			r.Storage.HistoryID = 11
			r.Storage.RecycledID = 7
			r.Ref = contracts.StorageRecordRef(id, *r.Storage)
			row, e := projectStorage(id, q, r)
			if e != nil {
				t.Fatal(e)
			}
			raw, _ := json.Marshal(row)
			if strings.Contains(string(raw), "sender") {
				t.Fatal("union field leaked")
			}
			if id == contracts.PanSearchCapability && (row.Storage.HistoryID != 0 || row.Storage.RecycledID != 0) {
				t.Fatal("search exposed other views")
			}
			if id == contracts.PanHistoryCapability && row.Storage.RecycledID != 0 {
				t.Fatal("history exposed recycle")
			}
			if id == contracts.PanRecycleCapability && row.Storage.HistoryID != 0 {
				t.Fatal("recycle exposed history")
			}
			*r.Storage.Size = 99
			if *row.Storage.Size != 4 {
				t.Fatal("provider mutated published size")
			}
			if row.Storage.Latest != nil {
				*r.Storage.Latest = false
				if !*row.Storage.Latest {
					t.Fatal("provider mutated latest flag")
				}
			}
			if row.Storage.RemainingDays != nil {
				*r.Storage.RemainingDays = 99
				if *row.Storage.RemainingDays != 0 {
					t.Fatal("provider mutated remaining days")
				}
			}
		})
	}
}
func TestStorageProjectionRejectsForeignOrMalformedMetadata(t *testing.T) {
	for name, mutate := range map[string]func(*contracts.CampusQuery, *contracts.CampusRecord){
		"resource": func(q *contracts.CampusQuery, r *contracts.CampusRecord) { r.ResourceRef = "pan:files:other" },
		"path": func(q *contracts.CampusQuery, r *contracts.CampusRecord) {
			r.Storage.Path = "other.txt"
			r.Title = "other.txt"
			r.Ref = contracts.StorageRecordRef(contracts.PanHistoryCapability, *r.Storage)
		},
		"reference":     func(q *contracts.CampusQuery, r *contracts.CampusRecord) { r.Ref = "pan:record:forged" },
		"size":          func(q *contracts.CampusQuery, r *contracts.CampusRecord) { r.Storage.Size = nil },
		"historical id": func(q *contracts.CampusQuery, r *contracts.CampusRecord) { *r.Storage.Latest = false },
		"date":          func(q *contracts.CampusQuery, r *contracts.CampusRecord) { r.Storage.CreatedAt = "invalid" },
		"directory": func(q *contracts.CampusQuery, r *contracts.CampusRecord) {
			r.Storage.Kind = "dir"
			r.Storage.Size = nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			q, r := storageProjectionFixture(contracts.PanHistoryCapability)
			mutate(&q, &r)
			if _, e := projectStorage(contracts.PanHistoryCapability, q, r); e == nil {
				t.Fatal("invalid storage metadata accepted")
			}
		})
	}
	q, r := storageProjectionFixture(contracts.PanHistoryCapability)
	if _, e := projectStorage(contracts.PanHistoryCapability, q, r); e != nil {
		t.Fatal("latest version without historical id rejected", e)
	}
}
