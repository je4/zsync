package model

// Delete represents the JSON payload returned by Zotero's /deleted feed,
// listing object keys removed since a requested library version.
type Delete struct {
	Collections []string `json:"collections"`
	Searches    []string `json:"searches"`
	Items       []string `json:"items"`
	Tags        []string `json:"tags"`
}
