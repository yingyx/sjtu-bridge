package contracts

// BridgeBuild contains no machine, application or account identifiers.
type BridgeBuild struct {
	Revision     string `json:"revision"`
	Modified     bool   `json:"modified"`
	StatusPaging bool   `json:"status_paging"`
}
