package model

// SyncStatus tracks the local synchronization lifecycle state of an item or
// collection in PostgreSQL.
type SyncStatus int64

// Synchronization states for locally stored Zotero objects.
const (
	SyncStatus_New        SyncStatus = 0
	SyncStatus_Synced     SyncStatus = 1
	SyncStatus_Modified   SyncStatus = 2
	SyncStatus_Incomplete SyncStatus = 3
)

// SyncStatusString maps each SyncStatus value to its database string name.
var SyncStatusString = map[SyncStatus]string{
	SyncStatus_New:        "new",
	SyncStatus_Synced:     "synced",
	SyncStatus_Modified:   "modified",
	SyncStatus_Incomplete: "incomplete",
}

// SyncStatusId maps each database string name to its SyncStatus value.
var SyncStatusId = map[string]SyncStatus{
	"new":        SyncStatus_New,
	"synced":     SyncStatus_Synced,
	"modified":   SyncStatus_Modified,
	"incomplete": SyncStatus_Incomplete,
}
