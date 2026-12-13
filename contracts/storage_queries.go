package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	PanSearchCapability  = "digital.pan.files.search"
	PanHistoryCapability = "digital.pan.files.history"
	PanRecycleCapability = "digital.pan.recycle.list"
)

type StorageRecord struct {
	Path          string `json:"path"`
	Kind          string `json:"kind"`
	Size          *int64 `json:"size"`
	HistoryID     int64  `json:"history_id,omitempty"`
	RecycledID    int64  `json:"recycled_id,omitempty"`
	VersionID     int64  `json:"version_id,omitempty"`
	Latest        *bool  `json:"latest,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	ModifiedAt    string `json:"modified_at,omitempty"`
	RemovedAt     string `json:"removed_at,omitempty"`
	RemainingDays *int   `json:"remaining_days,omitempty"`
}

// StorageRecordRef distinguishes the current file version from stored historical
// versions: SMH deliberately omits id for the latest version.
func StorageRecordRef(id string, r StorageRecord) string {
	key := ""
	switch id {
	case PanSearchCapability:
	case PanHistoryCapability:
		if r.Latest != nil && *r.Latest {
			key = "latest:" + strconv.FormatInt(r.VersionID, 10)
		} else {
			key = "history:" + strconv.FormatInt(r.HistoryID, 10)
		}
	case PanRecycleCapability:
		key = strconv.FormatInt(r.RecycledID, 10)
	default:
		return ""
	}
	sum := sha256.Sum256([]byte(id + "\x00" + r.Path + "\x00" + key))
	return "pan:record:" + hex.EncodeToString(sum[:])
}
func StorageIDs() []string {
	return []string{PanSearchCapability, PanHistoryCapability, PanRecycleCapability}
}
func IsStorageQuery(id string) bool {
	for _, v := range StorageIDs() {
		if v == id {
			return true
		}
	}
	return false
}
func StorageRules(id string) (CampusReadRules, bool) {
	r := CampusReadRules{capability: id, MaxResources: 1, MaxLimit: 100, Paginated: true}
	switch id {
	case PanSearchCapability:
		r.View, r.Coverage, r.QueryAllowed, r.MinLimit, r.MaxLimit = "pan_search_v1", "personal_space_name_search_page", true, 20, 20
	case PanHistoryCapability:
		r.View, r.Coverage = "pan_history_v1", "personal_file_version_metadata_page"
	case PanRecycleCapability:
		r.View, r.Coverage = "pan_recycle_v1", "personal_recycle_metadata_page"
	default:
		return CampusReadRules{}, false
	}
	return r, true
}
func ValidStorageResource(id, ref string) bool {
	switch id {
	case PanSearchCapability:
		return ref == "pan:search:self"
	case PanHistoryCapability:
		return ref == "pan:files:self"
	case PanRecycleCapability:
		return ref == "pan:recycle:self"
	}
	return false
}
func StorageField(id, key string) bool {
	if !IsStorageQuery(id) {
		return false
	}
	switch key {
	case "account_ref", "resource_ref", "view", "limit", "cursor":
		return true
	case "query":
		return id == PanSearchCapability
	case "path":
		return id == PanHistoryCapability
	}
	return false
}
func StorageQueryValid(id string, q CampusQuery) bool {
	b, _ := json.Marshal(q)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	for k := range m {
		if !StorageField(id, k) {
			return false
		}
	}
	r, ok := StorageRules(id)
	if !ok || !r.ValidViewLimit(q.View, q.Limit) || !ValidStorageResource(id, q.ResourceRef) {
		return false
	}
	if id == PanHistoryCapability {
		return ValidPanPath(q.Path, false)
	}
	return id != PanSearchCapability || (q.Query != "" && utf8.ValidString(q.Query) && utf8.RuneCountInString(q.Query) <= 128 && strings.TrimSpace(q.Query) == q.Query && !strings.ContainsAny(q.Query, "\r\n\x00"))
}
func StorageInput(id string, p map[string]any, req *[]string) {
	if !IsStorageQuery(id) {
		return
	}
	ref := "pan:recycle:self"
	if id == PanHistoryCapability {
		ref = "pan:files:self"
		p["path"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 1024}
		*req = append(*req, "path")
	}
	if id == PanSearchCapability {
		ref = "pan:search:self"
		p["limit"] = map[string]any{"const": 20, "type": "integer"}
		p["query"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 128, "description": "个人空间文件名关键词；上游临时搜索任务不修改文件，不检索共享空间或正文"}
		*req = append(*req, "query")
	}
	p["resource_ref"] = map[string]any{"type": "string", "enum": []string{ref}}
}
func StorageSchema() map[string]any {
	s := func(n int) map[string]any { return map[string]any{"type": "string", "maxLength": n} }
	return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"path": s(1024), "kind": map[string]any{"enum": []string{"file", "dir"}}, "size": map[string]any{"type": []string{"integer", "null"}, "minimum": 0}, "history_id": map[string]any{"type": "integer", "minimum": 1}, "recycled_id": map[string]any{"type": "integer", "minimum": 1}, "version_id": map[string]any{"type": "integer", "minimum": 1}, "latest": map[string]any{"type": "boolean"}, "created_at": s(64), "modified_at": s(64), "removed_at": s(64), "remaining_days": map[string]any{"type": "integer", "minimum": 0}}, "required": []string{"path", "kind", "size"}}
}
func StorageMetadata() []Capability {
	titles := []string{"搜索本人云盘文件名", "查询本人云盘文件历史版本", "查询本人云盘回收站"}
	out := []Capability{}
	for i, id := range StorageIDs() {
		out = append(out, Capability{ID: id, ContractVersion: "1", Title: titles[i], Category: "digital", CategoryLabel: "账号、网络与数字工具", TaskGroup: "communication", TaskGroupLabel: "通信与协作", Service: "交大云盘 Pan", Provider: "pan", Description: "仅已开通本人个人空间的独立授权查询。返回有界元数据，不下载历史文件、恢复或删除回收站；搜索不含共享空间或文件正文，按上游hasMore继续读取，包括尚未产出条目的搜索页。", Aliases: []string{titles[i]}, Keywords: []string{"云盘", "历史版本", "回收站", "文件搜索"}, DataClass: PersonalData, ExecutionRule: GrantExecution, Operation: Read, Delivery: QueryDelivery, Effects: []Effect{NoEffect}, Reversibility: NotApplicable, Credentials: []string{"JAAuthCookie"}})
	}
	return out
}
