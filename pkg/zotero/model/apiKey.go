package model

// AccessElements describes the permission flags granted by a Zotero API key
// for a user library or group library.
type AccessElements struct {
	Library bool `json:"library,omitempty"`
	Files   bool `json:"files,omitempty"`
	Notes   bool `json:"notes,omitempty"`
	Write   bool `json:"write,omitempty"`
}

// Access groups user-level and per-group permissions for an ApiKey.
type Access struct {
	User   AccessElements            `json:"user"`
	Groups map[string]AccessElements `json:"groups,omitempty"`
}

// ApiKey represents the metadata returned by Zotero's /keys/current endpoint.
type ApiKey struct {
	UserId   int64  `json:"userID"`
	Username string `json:"username"`
	Access   Access `json:"access"`
}

// LocalAuthResponse is the JSON payload returned by the local Zotero desktop
// authorization endpoint after the user approves access.
type LocalAuthResponse struct {
	Key      string `json:"key"`
	Remember bool   `json:"remember"`
}
