package model

// User represents a Zotero user summary embedded in object metadata.
type User struct {
	Id       int64  `json:"id"`
	Username string `json:"username"`
	Links    any    `json:"links,omitempty"`
}
