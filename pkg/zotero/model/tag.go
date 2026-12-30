package model

// TagMeta holds Zotero tag type and item count metadata.
type TagMeta struct {
	Type     int64 `json:"type"`
	NumItems int64 `json:"numItems"`
}

// Tag represents a Zotero library tag and its optional metadata.
type Tag struct {
	Tag   string   `json:"tag"`
	Links any      `json:"links,omitempty"`
	Meta  *TagMeta `json:"meta,omitempty"`
}
