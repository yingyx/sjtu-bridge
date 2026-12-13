package contracts

import (
	"strings"
	"testing"
)

func TestStorageQueryFixedViewsAndBounds(t *testing.T) {
	q := CampusQuery{AccountRef: "pan:user:1:42", ResourceRef: "pan:search:self", View: "pan_search_v1", Limit: 20, Query: strings.Repeat("课", 128)}
	if !StorageQueryValid(PanSearchCapability, q) {
		t.Fatal("schema-sized Unicode query rejected")
	}
	for name, change := range map[string]func(*CampusQuery){"limit": func(q *CampusQuery) { q.Limit = 19 }, "blank": func(q *CampusQuery) { q.Query = " " }, "length": func(q *CampusQuery) { q.Query += "a" }, "foreign field": func(q *CampusQuery) { q.Path = "other.txt" }, "resource": func(q *CampusQuery) { q.ResourceRef = "pan:recycle:self" }} {
		t.Run(name, func(t *testing.T) {
			other := q
			change(&other)
			if StorageQueryValid(PanSearchCapability, other) {
				t.Fatal("invalid storage query accepted")
			}
		})
	}
	latest := true
	historical := false
	r := StorageRecord{Path: "notes.txt", VersionID: 2, Latest: &latest}
	current := StorageRecordRef(PanHistoryCapability, r)
	r.Latest = &historical
	r.HistoryID = 2
	if current == StorageRecordRef(PanHistoryCapability, r) {
		t.Fatal("latest and historical records collided")
	}
}
