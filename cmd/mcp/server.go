package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/pkg/zotero/client"
	"github.com/je4/zsync/v2/pkg/zotero/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const serverInstructions = `This MCP server exposes a Zotero library API backed by pkg/zotero/client (group libraries and the personal user library).

Zotero item structure:
- Every item has an 'itemType' (e.g. 'journalArticle', 'book', 'artwork', 'document', 'webpage', 'note', 'attachment').
- Common fields (title, abstractNote, date, url, shortTitle, extra, note, parentItem) can be passed directly on create_item / update_item.
- Additional item-type-specific fields (e.g. publicationTitle, DOI, ISBN, publisher, volume, pages, artworkMedium) are passed via the 'fields' map. Some fields declare a 'baseField' alias (e.g. artworkMedium -> medium).
- Contributors are passed via 'creators': each entry has a 'creatorType' (specific to the itemType; primary role is marked in the schema) plus either 'firstName'/'lastName' or single-field 'name'.
- Organization uses 'tags' (list of {tag}), 'collections' (list of collection keys), and 'relations' (map of predicate -> URI list).
- Call list_item_types to discover all valid itemType identifiers.
- Call get_item_type_schema (or read MCP resource 'zotero://schema/item-types/{itemType}' / 'zotero://schema/item-types') before create_item or update_item to inspect allowed fields, baseField mappings, and valid creatorTypes (including primary roles).

Recommended workflow:
1. Call list_groups first if you do not know which groupId to use (unless a default group is configured on the server). list_groups also returns 'userLibrary' showing whether the personal user library is accessible.
2. Use search_items to find items by keyword, tag, itemType, or collection. Use get_item or get_items_by_keys to inspect full metadata and the current item version.
3. Use list_collections and list_tags to discover existing folder structures and tags.
4. Before creating or updating items, check list_item_types and get_item_type_schema so only valid fields and creatorTypes are sent (create_item and update_item validate them against the embedded Zotero schema).
5. When updating an item with update_item, only pass the fields you want to change; existing fields are loaded and preserved automatically (Load-Merge-Save). Pass expectedVersion to guard against concurrent edits.
6. Operations target either a Zotero group library (pass groupId > 0 or libraryType: 'group' -> /groups/<groupId>/...) or the personal user library (pass libraryType: 'user' -> /users/0/... locally, or /users/<userId>/... in the cloud). In the cloud, personal user library access requires the corresponding API key permissions (reported in list_groups.userLibrary).
7. Destructive tools (delete_item, delete_collection) require explicit confirmation of intent from the user and should only be used after verifying the exact key.`

// ZoteroMCP wraps a Zotero API client and exposes it as MCP tools.
type ZoteroMCP struct {
	client         *client.Client
	defaultGroupID int64
	readOnly       bool
	logger         zLogger.ZLogger
}

// NewZoteroMCP creates a new ZoteroMCP handler wrapper.
func NewZoteroMCP(zotClient *client.Client, defaultGroupID int64, readOnly bool, logger zLogger.ZLogger) *ZoteroMCP {
	return &ZoteroMCP{
		client:         zotClient,
		defaultGroupID: defaultGroupID,
		readOnly:       readOnly,
		logger:         logger,
	}
}

func boolPtr(b bool) *bool { return &b }

// NewMCPServer builds an *mcp.Server with all Zotero tools registered.
func (zm *ZoteroMCP) NewMCPServer(version string) *mcp.Server {
	if version == "" {
		version = "1.0.0"
	}
	instructions := serverInstructions
	if zm.readOnly {
		instructions += "\n\nServer mode: READ-ONLY. Write and delete tools (create_item, update_item, delete_item, create_collection, update_collection, delete_collection) remain registered only so they can explicitly report that this server is running in read-only mode; calling any of them will fail without modifying Zotero."
	}
	server := mcp.NewServer(
		&mcp.Implementation{
			Name:    "zotero-mcp",
			Version: version,
		},
		&mcp.ServerOptions{
			Instructions: instructions,
		},
	)

	zm.registerReadTools(server)
	zm.registerSchemaResources(server)
	zm.registerWriteTools(server)
	return server
}

const readOnlyToolDescPrefix = "[DISABLED - READ-ONLY MODE] This server is running in read-only mode. This tool will fail without modifying Zotero (set read_only = false in the TOML config to enable write operations). "

func (zm *ZoteroMCP) writeToolDescription(desc string) string {
	if zm.readOnly {
		return readOnlyToolDescPrefix + desc
	}
	return desc
}

func (zm *ZoteroMCP) readOnlyError(toolName string) error {
	return fmt.Errorf("server is running in read-only mode: %s is disabled and no changes were made to Zotero (set read_only = false in the TOML config to enable write operations)", toolName)
}

const (
	libraryTypeGroup = "group"
	libraryTypeUser  = "user"
)

func (zm *ZoteroMCP) userLibraryInfo() *UserLibraryInfo {
	if zm.client.CurrentKey != nil && zm.client.CurrentKey.UserId != 0 {
		return &UserLibraryInfo{
			LibraryType: libraryTypeUser,
			UserID:      zm.client.CurrentKey.UserId,
			IsLocal:     false,
			Readable:    zm.client.CurrentKey.Access.User.Library,
			Writable:    zm.client.CurrentKey.Access.User.Write && !zm.readOnly,
		}
	}
	return &UserLibraryInfo{
		LibraryType: libraryTypeUser,
		UserID:      0,
		IsLocal:     true,
		Readable:    true,
		Writable:    !zm.readOnly,
	}
}

func (zm *ZoteroMCP) resolveLibrary(groupID int64, libraryType string, write bool) (int64, string, error) {
	lt := strings.ToLower(strings.TrimSpace(libraryType))
	switch lt {
	case libraryTypeUser:
		info := zm.userLibraryInfo()
		if !info.IsLocal {
			if !info.Readable {
				return 0, "", fmt.Errorf("personal user library (userId=%d) is not accessible with the configured cloud API key (missing user library read permission)", info.UserID)
			}
			if write && zm.client.CurrentKey != nil && !zm.client.CurrentKey.Access.User.Write {
				return 0, "", fmt.Errorf("personal user library (userId=%d) is not writable with the configured cloud API key (missing user library write permission)", info.UserID)
			}
		}
		return 0, libraryTypeUser, nil
	case "", libraryTypeGroup:
		if groupID > 0 {
			return groupID, libraryTypeGroup, nil
		}
		if zm.defaultGroupID > 0 {
			return zm.defaultGroupID, libraryTypeGroup, nil
		}
		if lt == libraryTypeGroup {
			return 0, "", fmt.Errorf("groupId is required when libraryType is 'group' (no default_group_id configured on server); call list_groups to find accessible group IDs")
		}
		return 0, "", fmt.Errorf("groupId is required (no default_group_id configured on server); call list_groups to find accessible group IDs, or pass libraryType='user' for the personal library")
	default:
		return 0, "", fmt.Errorf("invalid libraryType %q (expected 'group' or 'user')", libraryType)
	}
}

func libraryDesc(groupID int64, libraryType string) string {
	if libraryType == libraryTypeUser {
		return "personal user library"
	}
	return fmt.Sprintf("group %d", groupID)
}

func (zm *ZoteroMCP) resolveGroupID(groupID int64) (int64, error) {
	if groupID > 0 {
		return groupID, nil
	}
	if zm.defaultGroupID > 0 {
		return zm.defaultGroupID, nil
	}
	return 0, fmt.Errorf("groupId is required (no default_group_id configured on server); call list_groups to find accessible group IDs")
}

func parseLastModifiedVersion(raw string) int64 {
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseTotalResults(raw string) int64 {
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func (zm *ZoteroMCP) registerReadTools(server *mcp.Server) {
	readOnlyAnn := &mcp.ToolAnnotations{
		ReadOnlyHint:   true,
		IdempotentHint: true,
		OpenWorldHint:  boolPtr(true),
	}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_groups",
		Title:       "List Zotero Groups",
		Description: "Lists all Zotero group libraries accessible to the configured API key (or local Zotero API). Returns each group's numeric ID, name, type, item count, editing permissions, and current library version. Call this tool first when you need to find a valid groupId.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "List Zotero Groups",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleListGroups)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_group",
		Title:       "Get Zotero Group",
		Description: "Retrieves full metadata for a single Zotero group library by groupId, including name, description, owner, admins, permissions, item count, and current version.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Get Zotero Group",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleGetGroup)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_items",
		Title:       "Search Zotero Items",
		Description: "Searches and lists items in a Zotero group library using Zotero Web API query parameters. Supports full-text/quick search (q, qmode), filtering by itemType, tag, or collection key, pagination (limit, start), sorting (sort, direction), and incremental sync via since. Returns matching items together with totalResults, lastModifiedVersion, and hasMore.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Search Zotero Items",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleSearchItems)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_item",
		Title:       "Get Zotero Item",
		Description: "Fetches a single Zotero item by its key within a group library. Returns complete item metadata including version, itemType, title, creators, tags, collections, relations, notes, and any type-specific fields.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Get Zotero Item",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleGetItem)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_items_by_keys",
		Title:       "Get Multiple Zotero Items",
		Description: "Fetches up to 50 Zotero items by their keys in a single request (including trashed items). Useful for resolving parent items, related keys, or batch inspection after a search.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Get Multiple Zotero Items",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleGetItemsByKeys)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_collections",
		Title:       "List Zotero Collections",
		Description: "Lists collections (folders) in a Zotero group library. Supports pagination (limit, start), sorting (sort, direction), and filtering to top-level collections only.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "List Zotero Collections",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleListCollections)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_collection",
		Title:       "Get Zotero Collection",
		Description: "Retrieves a single Zotero collection (folder) by its key within a group library, including name, parentCollection, version, and item/subcollection counts.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Get Zotero Collection",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleGetCollection)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_tags",
		Title:       "List Zotero Tags",
		Description: "Lists all tags in a Zotero group library (automatically paginated). Optionally pass sinceVersion to return only tags modified after that library version.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "List Zotero Tags",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleListTags)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_deleted",
		Title:       "Get Deleted Zotero Objects",
		Description: "Returns the keys of collections, items, saved searches, and tags deleted from a Zotero group library since the specified library version (sinceVersion).",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Get Deleted Zotero Objects",
			ReadOnlyHint:   readOnlyAnn.ReadOnlyHint,
			IdempotentHint: readOnlyAnn.IdempotentHint,
			OpenWorldHint:  readOnlyAnn.OpenWorldHint,
		},
	}, zm.handleGetDeleted)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_item_types",
		Title:       "List Valid Zotero Item Types",
		Description: "Returns all valid Zotero itemType identifiers, their localized English labels, and the embedded Zotero schema version. Call get_item_type_schema afterwards to inspect the allowed fields and creatorTypes for a specific itemType.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "List Valid Zotero Item Types",
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  boolPtr(false),
		},
	}, zm.handleListItemTypes)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_item_type_schema",
		Title:       "Get Zotero Item Type Schema",
		Description: "Returns the complete schema definition for a specific Zotero itemType: all allowed fields (with en-US labels and baseField aliases) and all allowed creatorTypes (with en-US labels and primary role flags). Call this before create_item or update_item to know which fields and creatorType values are valid.",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Get Zotero Item Type Schema",
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  boolPtr(false),
		},
	}, zm.handleGetItemTypeSchema)
}

const (
	schemaItemTypesResourceURI = "zotero://schema/item-types"
	schemaItemTypeTemplateURI  = "zotero://schema/item-types/{itemType}"
)

func (zm *ZoteroMCP) registerSchemaResources(server *mcp.Server) {
	server.AddResource(&mcp.Resource{
		URI:         schemaItemTypesResourceURI,
		Name:        "zotero-item-types-schema",
		Title:       "Zotero Item Types Overview",
		Description: "Overview of all valid Zotero item types from the embedded zotero_schema.json, including schema version, labels, and field/creatorType counts.",
		MIMEType:    "application/json",
	}, zm.handleItemTypesResource)

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: schemaItemTypeTemplateURI,
		Name:        "zotero-item-type-schema",
		Title:       "Zotero Item Type Schema",
		Description: "Detailed schema definition (allowed fields, labels, baseField aliases, creatorTypes, and primary creator flags) for a specific Zotero itemType.",
		MIMEType:    "application/json",
	}, zm.handleItemTypeResource)
}

func (zm *ZoteroMCP) registerWriteTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_item",
		Title:       "Create Zotero Item",
		Description: zm.writeToolDescription("Creates a new item in a Zotero group library. Validates itemType, all entries in 'fields', and all creators[].creatorType values against the embedded Zotero schema (call list_item_types and get_item_type_schema to inspect valid values). Standard fields (title, abstractNote, date, url, shortTitle, extra, note, parentItem, creators, tags, collections, relations) can be passed directly; additional item-type-specific fields go in 'fields'. Returns the created item key and updated library version."),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Create Zotero Item",
			ReadOnlyHint:    false,
			IdempotentHint:  false,
			DestructiveHint: boolPtr(false),
			OpenWorldHint:   boolPtr(true),
		},
	}, zm.handleCreateItem)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_item",
		Title:       "Update Zotero Item",
		Description: zm.writeToolDescription("Safely updates an existing Zotero item using Load-Merge-Save: fetches the current item first, verifies expectedVersion if supplied, validates any provided 'fields' and creators[].creatorType values against the item's Zotero schema (call get_item_type_schema to inspect allowed values), merges only the fields you explicitly provide (all other fields remain untouched), optionally clears fields listed in unsetFields, and writes the merged item back to Zotero. Returns the updated item and latest library version."),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Update Zotero Item",
			ReadOnlyHint:    false,
			IdempotentHint:  true,
			DestructiveHint: boolPtr(false),
			OpenWorldHint:   boolPtr(true),
		},
	}, zm.handleUpdateItem)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "delete_item",
		Title:       "Delete Zotero Item",
		Description: zm.writeToolDescription("Permanently deletes an item from a Zotero group library. If expectedVersion is provided, verifies the item version matches before deleting. Use with caution: confirm the exact groupId and item key first."),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Delete Zotero Item",
			ReadOnlyHint:    false,
			IdempotentHint:  false,
			DestructiveHint: boolPtr(true),
			OpenWorldHint:   boolPtr(true),
		},
	}, zm.handleDeleteItem)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_collection",
		Title:       "Create Zotero Collection",
		Description: zm.writeToolDescription("Creates a new collection (folder) in a Zotero group library with a name and an optional parentCollection key for nesting."),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Create Zotero Collection",
			ReadOnlyHint:    false,
			IdempotentHint:  false,
			DestructiveHint: boolPtr(false),
			OpenWorldHint:   boolPtr(true),
		},
	}, zm.handleCreateCollection)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_collection",
		Title:       "Update Zotero Collection",
		Description: zm.writeToolDescription("Safely updates an existing Zotero collection using Load-Merge-Save. You can rename it, move it under another parentCollection, or detach it to top level (set parentCollection to an empty string). Optionally checks expectedVersion to prevent conflicting overwrites."),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Update Zotero Collection",
			ReadOnlyHint:    false,
			IdempotentHint:  true,
			DestructiveHint: boolPtr(false),
			OpenWorldHint:   boolPtr(true),
		},
	}, zm.handleUpdateCollection)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "delete_collection",
		Title:       "Delete Zotero Collection",
		Description: zm.writeToolDescription("Deletes a collection (folder) from a Zotero group library. If expectedVersion is provided, verifies the collection version matches before deleting. Use with caution."),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Delete Zotero Collection",
			ReadOnlyHint:    false,
			IdempotentHint:  false,
			DestructiveHint: boolPtr(true),
			OpenWorldHint:   boolPtr(true),
		},
	}, zm.handleDeleteCollection)
}

// --- Tool input/output structs ---

type EmptyInput struct{}

type UserLibraryInfo struct {
	LibraryType string `json:"libraryType"`
	UserID      int64  `json:"userId"`
	IsLocal     bool   `json:"isLocal"`
	Readable    bool   `json:"readable"`
	Writable    bool   `json:"writable"`
}

type ListGroupsOutput struct {
	Groups      []*model.Group   `json:"groups"`
	Count       int              `json:"count"`
	UserLibrary *UserLibraryInfo `json:"userLibrary,omitempty"`
}

type GroupInput struct {
	GroupID int64 `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured on the server."`
}

type GroupOutput struct {
	Group *model.Group `json:"group"`
}

type SearchItemsInput struct {
	GroupID        int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType    string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Query          string `json:"q,omitempty" jsonschema:"Quick search query string (searches titles, creators, years, or full text depending on qmode)."`
	QueryMode      string `json:"qmode,omitempty" jsonschema:"Search mode: 'titleCreatorYear' (default) or 'everything' (includes full text and notes)."`
	ItemType       string `json:"itemType,omitempty" jsonschema:"Filter by Zotero itemType (e.g. 'journalArticle', 'book', 'document', 'note', '-attachment')."`
	Tag            string `json:"tag,omitempty" jsonschema:"Filter by tag name (supports Zotero tag filter syntax such as 'tagA || tagB' or '-excludedTag')."`
	Collection     string `json:"collection,omitempty" jsonschema:"Filter to items belonging to this collection key."`
	IncludeTrashed bool   `json:"includeTrashed,omitempty" jsonschema:"If true, include items currently in the library trash."`
	Sort           string `json:"sort,omitempty" jsonschema:"Sort field (e.g. 'dateModified', 'dateAdded', 'title', 'creator', 'date', 'itemType')."`
	Direction      string `json:"direction,omitempty" jsonschema:"Sort direction: 'asc' or 'desc'."`
	Limit          int    `json:"limit,omitempty" jsonschema:"Maximum number of items to return per page (1-100, default 25)."`
	Start          int    `json:"start,omitempty" jsonschema:"Pagination offset (0-based index of the first item to return)."`
	Since          int64  `json:"since,omitempty" jsonschema:"Only return items modified after this Zotero library version."`
}

// ItemView represents a Zotero item for MCP responses with Data as a map so
// dynamic Zotero item-type fields (e.g. DOI, publisher, publicationTitle) pass
// strict MCP output schema validation.
type ItemView struct {
	Key     string         `json:"key"`
	Version int64          `json:"version"`
	Library model.Library  `json:"library"`
	Links   any            `json:"links,omitempty"`
	Meta    model.ItemMeta `json:"meta"`
	Data    map[string]any `json:"data"`
}

func toItemView(it *model.Item) (*ItemView, error) {
	if it == nil {
		return nil, nil
	}
	raw, err := json.Marshal(it.Data)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal item %s data: %w", it.Key, err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("failed to decode item %s data map: %w", it.Key, err)
	}
	return &ItemView{
		Key:     it.Key,
		Version: it.Version,
		Library: it.Library,
		Links:   it.Links,
		Meta:    it.Meta,
		Data:    data,
	}, nil
}

func toItemViews(items []model.Item) ([]ItemView, error) {
	out := make([]ItemView, 0, len(items))
	for i := range items {
		v, err := toItemView(&items[i])
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, nil
}

type SearchItemsOutput struct {
	GroupID             int64      `json:"groupId"`
	LibraryType         string     `json:"libraryType,omitempty"`
	Items               []ItemView `json:"items"`
	Returned            int        `json:"returned"`
	TotalResults        int64      `json:"totalResults"`
	LastModifiedVersion int64      `json:"lastModifiedVersion"`
	Limit               int        `json:"limit"`
	Start               int        `json:"start"`
	HasMore             bool       `json:"hasMore"`
}

type GetItemInput struct {
	GroupID     int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Key         string `json:"key" jsonschema:"The 8-character Zotero item key."`
}

type GetItemOutput struct {
	Item *ItemView `json:"item"`
}

type GetItemsByKeysInput struct {
	GroupID     int64    `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType string   `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Keys        []string `json:"keys" jsonschema:"List of Zotero item keys to fetch (1 to 50 keys)."`
}

type GetItemsByKeysOutput struct {
	Items []ItemView `json:"items"`
	Count int        `json:"count"`
}

type ListCollectionsInput struct {
	GroupID     int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	TopOnly     bool   `json:"topOnly,omitempty" jsonschema:"If true, return only top-level collections without a parentCollection."`
	Sort        string `json:"sort,omitempty" jsonschema:"Sort field (e.g. 'title', 'dateModified', 'dateAdded')."`
	Direction   string `json:"direction,omitempty" jsonschema:"Sort direction: 'asc' or 'desc'."`
	Limit       int    `json:"limit,omitempty" jsonschema:"Maximum number of collections to return (1-100, default 50)."`
	Start       int    `json:"start,omitempty" jsonschema:"Pagination offset (0-based)."`
}

// CollectionDataView mirrors model.CollectionData with ParentCollection as a
// plain string so empty top-level values serialize as "" instead of Zotero's
// JSON false (which violates the generated MCP string output schema).
type CollectionDataView struct {
	Key              string             `json:"key,omitempty"`
	Name             string             `json:"name"`
	Version          int64              `json:"version,omitzero"`
	Relations        model.RelationList `json:"relations"`
	ParentCollection string             `json:"parentCollection"`
}

// CollectionView represents a Zotero collection for MCP responses with a
// normalized string parentCollection field.
type CollectionView struct {
	Key     string               `json:"key"`
	Version int64                `json:"version"`
	Library model.Library        `json:"library"`
	Links   any                  `json:"links,omitempty"`
	Meta    model.CollectionMeta `json:"meta"`
	Data    CollectionDataView   `json:"data"`
}

func toCollectionView(c *model.Collection) *CollectionView {
	if c == nil {
		return nil
	}
	relations := c.Data.Relations
	if relations == nil {
		relations = model.RelationList{}
	}
	return &CollectionView{
		Key:     c.Key,
		Version: c.Version,
		Library: c.Library,
		Links:   c.Links,
		Meta:    c.Meta,
		Data: CollectionDataView{
			Key:              c.Data.Key,
			Name:             c.Data.Name,
			Version:          c.Data.Version,
			Relations:        relations,
			ParentCollection: string(c.Data.ParentCollection),
		},
	}
}

func toCollectionViews(collections []model.Collection) []CollectionView {
	out := make([]CollectionView, 0, len(collections))
	for i := range collections {
		out = append(out, *toCollectionView(&collections[i]))
	}
	return out
}

type ListCollectionsOutput struct {
	GroupID             int64            `json:"groupId"`
	LibraryType         string           `json:"libraryType,omitempty"`
	Collections         []CollectionView `json:"collections"`
	Returned            int              `json:"returned"`
	TotalResults        int64            `json:"totalResults"`
	LastModifiedVersion int64            `json:"lastModifiedVersion"`
	HasMore             bool             `json:"hasMore"`
}

type GetCollectionInput struct {
	GroupID     int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Key         string `json:"key" jsonschema:"The Zotero collection key."`
}

type GetCollectionOutput struct {
	Collection *CollectionView `json:"collection"`
}

type ListTagsInput struct {
	GroupID      int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType  string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	SinceVersion int64  `json:"sinceVersion,omitempty" jsonschema:"If positive, return only tags changed after this library version."`
}

type ListTagsOutput struct {
	GroupID             int64       `json:"groupId"`
	LibraryType         string      `json:"libraryType,omitempty"`
	Tags                []model.Tag `json:"tags"`
	Count               int         `json:"count"`
	LastModifiedVersion int64       `json:"lastModifiedVersion"`
}

type GetDeletedInput struct {
	GroupID      int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType  string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	SinceVersion int64  `json:"sinceVersion" jsonschema:"Return objects deleted after this Zotero library version."`
}

type GetDeletedOutput struct {
	GroupID     int64         `json:"groupId"`
	LibraryType string        `json:"libraryType,omitempty"`
	Deleted     *model.Delete `json:"deleted"`
}

type ItemTypeInfo struct {
	ItemType string `json:"itemType"`
	Label    string `json:"label"`
}

type ListItemTypesOutput struct {
	SchemaVersion int            `json:"schemaVersion,omitempty"`
	ItemTypes     []ItemTypeInfo `json:"itemTypes"`
	Count         int            `json:"count"`
}

type ItemTypeSchemaInput struct {
	ItemType string `json:"itemType" jsonschema:"Zotero itemType identifier (e.g. 'journalArticle', 'book', 'artwork', 'document'). Call list_item_types to see all valid values."`
}

type ItemTypeSchemaOutput struct {
	SchemaVersion int                       `json:"schemaVersion,omitempty"`
	ItemType      string                    `json:"itemType"`
	Label         string                    `json:"label,omitempty"`
	Fields        []model.SchemaField       `json:"fields"`
	CreatorTypes  []model.SchemaCreatorType `json:"creatorTypes"`
}

type CreateItemInput struct {
	GroupID      int64                  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType  string                 `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	ItemType     string                 `json:"itemType" jsonschema:"Valid Zotero itemType (e.g. 'journalArticle', 'book', 'document', 'webpage', 'note'). Call list_item_types to see all valid values."`
	Title        string                 `json:"title,omitempty" jsonschema:"Item title."`
	AbstractNote string                 `json:"abstractNote,omitempty" jsonschema:"Abstract or summary text."`
	Date         string                 `json:"date,omitempty" jsonschema:"Publication or creation date string (e.g. '2024-05-12' or '2024')."`
	URL          string                 `json:"url,omitempty" jsonschema:"Associated URL."`
	ShortTitle   string                 `json:"shortTitle,omitempty" jsonschema:"Shortened title."`
	Extra        string                 `json:"extra,omitempty" jsonschema:"Free-form extra field."`
	Note         string                 `json:"note,omitempty" jsonschema:"HTML/text content (used for 'note' items)."`
	ParentItem   string                 `json:"parentItem,omitempty" jsonschema:"Parent item key (used for child notes or attachments)."`
	Creators     []model.ItemDataPerson `json:"creators,omitempty" jsonschema:"List of creators with a valid creatorType for this itemType (validated against Zotero schema; call get_item_type_schema to inspect allowed roles and primary flags), plus firstName/lastName or single-field name."`
	Tags         []model.ItemTag        `json:"tags,omitempty" jsonschema:"List of tags to attach to the item."`
	Collections  []string               `json:"collections,omitempty" jsonschema:"List of collection keys the item should belong to."`
	Relations    map[string][]string    `json:"relations,omitempty" jsonschema:"Optional Zotero relations map."`
	Fields       map[string]string      `json:"fields,omitempty" jsonschema:"Additional item-type-specific Zotero fields (validated against Zotero schema; call get_item_type_schema to list allowed fields and baseField aliases)."`
}

type WriteItemOutput struct {
	GroupID             int64     `json:"groupId"`
	LibraryType         string    `json:"libraryType,omitempty"`
	Key                 string    `json:"key"`
	LastModifiedVersion int64     `json:"lastModifiedVersion"`
	Item                *ItemView `json:"item,omitempty"`
}

type UpdateItemInput struct {
	GroupID         int64                   `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType     string                  `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Key             string                  `json:"key" jsonschema:"Key of the existing item to update."`
	ExpectedVersion int64                   `json:"expectedVersion,omitempty" jsonschema:"Optional optimistic-locking guard: if positive and different from the current server version, the update is aborted without overwriting."`
	Title           *string                 `json:"title,omitempty" jsonschema:"New title (leave omitted to keep current value)."`
	AbstractNote    *string                 `json:"abstractNote,omitempty" jsonschema:"New abstract (leave omitted to keep current value)."`
	Date            *string                 `json:"date,omitempty" jsonschema:"New date string (leave omitted to keep current value)."`
	URL             *string                 `json:"url,omitempty" jsonschema:"New URL (leave omitted to keep current value)."`
	ShortTitle      *string                 `json:"shortTitle,omitempty" jsonschema:"New shortTitle (leave omitted to keep current value)."`
	Extra           *string                 `json:"extra,omitempty" jsonschema:"New extra text (leave omitted to keep current value)."`
	Note            *string                 `json:"note,omitempty" jsonschema:"New note content (leave omitted to keep current value)."`
	ParentItem      *string                 `json:"parentItem,omitempty" jsonschema:"New parentItem key (leave omitted to keep current value)."`
	Creators        *[]model.ItemDataPerson `json:"creators,omitempty" jsonschema:"Replacement list of creators (leave omitted to keep current creators). Each creatorType is validated against the item's Zotero schema."`
	Tags            *[]model.ItemTag        `json:"tags,omitempty" jsonschema:"Replacement list of tags (leave omitted to keep current tags)."`
	Collections     *[]string               `json:"collections,omitempty" jsonschema:"Replacement list of collection keys (leave omitted to keep current collections)."`
	Relations       map[string][]string     `json:"relations,omitempty" jsonschema:"Replacement relations map (leave omitted to keep current relations)."`
	Fields          map[string]string       `json:"fields,omitempty" jsonschema:"Additional item-type-specific fields to set or update (validated against the item's Zotero schema; call get_item_type_schema to inspect allowed fields)."`
	UnsetFields     []string                `json:"unsetFields,omitempty" jsonschema:"List of field names to clear (set to empty) on the item."`
}

type DeleteObjectInput struct {
	GroupID         int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType     string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Key             string `json:"key" jsonschema:"Key of the object to delete."`
	ExpectedVersion int64  `json:"expectedVersion,omitempty" jsonschema:"Optional optimistic-locking guard: if positive and different from the current server version, deletion is aborted."`
}

type DeleteObjectOutput struct {
	GroupID     int64  `json:"groupId"`
	LibraryType string `json:"libraryType,omitempty"`
	Key         string `json:"key"`
	Deleted     bool   `json:"deleted"`
}

type CreateCollectionInput struct {
	GroupID          int64  `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType      string `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Name             string `json:"name" jsonschema:"Display name of the new collection."`
	ParentCollection string `json:"parentCollection,omitempty" jsonschema:"Optional parent collection key for nesting."`
}

type UpdateCollectionInput struct {
	GroupID          int64   `json:"groupId,omitempty" jsonschema:"Zotero group library ID. Optional if default_group_id is configured or libraryType is 'user'."`
	LibraryType      string  `json:"libraryType,omitempty" jsonschema:"Target library type: 'group' (default) or 'user' (personal library; /users/0 locally, /users/<userId> in the cloud)."`
	Key              string  `json:"key" jsonschema:"Key of the existing collection to update."`
	ExpectedVersion  int64   `json:"expectedVersion,omitempty" jsonschema:"Optional optimistic-locking guard: if positive and different from the current server version, update is aborted."`
	Name             *string `json:"name,omitempty" jsonschema:"New collection name (leave omitted to keep current name)."`
	ParentCollection *string `json:"parentCollection,omitempty" jsonschema:"New parent collection key. Pass an empty string to move the collection to the top level."`
}

type WriteCollectionOutput struct {
	GroupID             int64           `json:"groupId"`
	LibraryType         string          `json:"libraryType,omitempty"`
	Key                 string          `json:"key"`
	LastModifiedVersion int64           `json:"lastModifiedVersion"`
	Collection          *CollectionView `json:"collection,omitempty"`
}

// --- Tool handlers ---

func (zm *ZoteroMCP) handleListGroups(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyInput) (*mcp.CallToolResult, ListGroupsOutput, error) {
	groups, err := zm.client.GetGroups(ctx)
	if err != nil {
		return nil, ListGroupsOutput{}, fmt.Errorf("failed to list groups: %w", err)
	}
	return nil, ListGroupsOutput{
		Groups:      groups,
		Count:       len(groups),
		UserLibrary: zm.userLibraryInfo(),
	}, nil
}

func (zm *ZoteroMCP) handleGetGroup(ctx context.Context, _ *mcp.CallToolRequest, in GroupInput) (*mcp.CallToolResult, GroupOutput, error) {
	groupID, err := zm.resolveGroupID(in.GroupID)
	if err != nil {
		return nil, GroupOutput{}, err
	}
	group, err := zm.client.GetGroup(ctx, groupID)
	if err != nil {
		return nil, GroupOutput{}, fmt.Errorf("failed to get group %d: %w", groupID, err)
	}
	if group == nil {
		return nil, GroupOutput{}, fmt.Errorf("group %d not found", groupID)
	}
	return nil, GroupOutput{Group: group}, nil
}

func (zm *ZoteroMCP) handleSearchItems(ctx context.Context, _ *mcp.CallToolRequest, in SearchItemsInput) (*mcp.CallToolResult, SearchItemsOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, SearchItemsOutput{}, err
	}

	limit := in.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	start := in.Start
	if start < 0 {
		start = 0
	}

	params := map[string]string{
		"limit": strconv.Itoa(limit),
		"start": strconv.Itoa(start),
	}
	if in.Query != "" {
		params["q"] = in.Query
	}
	if in.QueryMode != "" {
		params["qmode"] = in.QueryMode
	}
	if in.ItemType != "" {
		params["itemType"] = in.ItemType
	}
	if in.Tag != "" {
		params["tag"] = in.Tag
	}
	if in.IncludeTrashed {
		params["includeTrashed"] = "1"
	}
	if in.Sort != "" {
		params["sort"] = in.Sort
	}
	if in.Direction != "" {
		params["direction"] = in.Direction
	}
	if in.Since > 0 {
		params["since"] = strconv.FormatInt(in.Since, 10)
	}

	var (
		items []model.Item
		resp  *http.Response
	)
	if collectionKey := strings.TrimSpace(in.Collection); collectionKey != "" {
		items, resp, err = zm.client.GetCollectionItemsQuery(ctx, groupID, collectionKey, params)
	} else {
		items, resp, err = zm.client.GetItemsQuery(ctx, groupID, params)
	}
	if err != nil {
		return nil, SearchItemsOutput{}, fmt.Errorf("failed to search items in %s: %w", libraryDesc(groupID, libType), err)
	}

	var totalResults, lastMod int64
	if resp != nil {
		totalResults = parseTotalResults(resp.Header.Get("Total-Results"))
		lastMod = parseLastModifiedVersion(resp.Header.Get("Last-Modified-Version"))
	}
	hasMore := false
	if totalResults > 0 {
		hasMore = int64(start+len(items)) < totalResults
	} else {
		hasMore = len(items) == limit
	}

	views, err := toItemViews(items)
	if err != nil {
		return nil, SearchItemsOutput{}, err
	}

	return nil, SearchItemsOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Items:               views,
		Returned:            len(views),
		TotalResults:        totalResults,
		LastModifiedVersion: lastMod,
		Limit:               limit,
		Start:               start,
		HasMore:             hasMore,
	}, nil
}

func (zm *ZoteroMCP) handleGetItem(ctx context.Context, _ *mcp.CallToolRequest, in GetItemInput) (*mcp.CallToolResult, GetItemOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, GetItemOutput{}, err
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, GetItemOutput{}, fmt.Errorf("key is required")
	}
	item, err := zm.client.GetItemByKey(ctx, groupID, key)
	if err != nil {
		return nil, GetItemOutput{}, fmt.Errorf("failed to get item %s in %s: %w", key, libraryDesc(groupID, libType), err)
	}
	if item == nil {
		return nil, GetItemOutput{}, fmt.Errorf("item %s not found in %s", key, libraryDesc(groupID, libType))
	}
	view, err := toItemView(item)
	if err != nil {
		return nil, GetItemOutput{}, err
	}
	return nil, GetItemOutput{Item: view}, nil
}

func (zm *ZoteroMCP) handleGetItemsByKeys(ctx context.Context, _ *mcp.CallToolRequest, in GetItemsByKeysInput) (*mcp.CallToolResult, GetItemsByKeysOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, GetItemsByKeysOutput{}, err
	}
	if len(in.Keys) == 0 {
		return nil, GetItemsByKeysOutput{Items: []ItemView{}, Count: 0}, nil
	}
	items, err := zm.client.GetItemsByKey(ctx, groupID, in.Keys)
	if err != nil {
		return nil, GetItemsByKeysOutput{}, fmt.Errorf("failed to get items in %s: %w", libraryDesc(groupID, libType), err)
	}
	views, err := toItemViews(items)
	if err != nil {
		return nil, GetItemsByKeysOutput{}, err
	}
	return nil, GetItemsByKeysOutput{
		Items: views,
		Count: len(views),
	}, nil
}

func (zm *ZoteroMCP) handleListCollections(ctx context.Context, _ *mcp.CallToolRequest, in ListCollectionsInput) (*mcp.CallToolResult, ListCollectionsOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, ListCollectionsOutput{}, err
	}

	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	start := in.Start
	if start < 0 {
		start = 0
	}

	params := map[string]string{
		"limit": strconv.Itoa(limit),
		"start": strconv.Itoa(start),
	}
	if in.Sort != "" {
		params["sort"] = in.Sort
	}
	if in.Direction != "" {
		params["direction"] = in.Direction
	}

	collections, resp, err := zm.client.GetCollectionsQuery(ctx, groupID, params)
	if err != nil {
		return nil, ListCollectionsOutput{}, fmt.Errorf("failed to list collections in %s: %w", libraryDesc(groupID, libType), err)
	}
	if in.TopOnly {
		filtered := make([]model.Collection, 0, len(collections))
		for _, c := range collections {
			if c.Data.ParentCollection == "" {
				filtered = append(filtered, c)
			}
		}
		collections = filtered
	}

	var totalResults, lastMod int64
	if resp != nil {
		totalResults = parseTotalResults(resp.Header.Get("Total-Results"))
		lastMod = parseLastModifiedVersion(resp.Header.Get("Last-Modified-Version"))
	}
	hasMore := false
	if totalResults > 0 && !in.TopOnly {
		hasMore = int64(start+len(collections)) < totalResults
	} else if !in.TopOnly {
		hasMore = len(collections) == limit
	}

	return nil, ListCollectionsOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Collections:         toCollectionViews(collections),
		Returned:            len(collections),
		TotalResults:        totalResults,
		LastModifiedVersion: lastMod,
		HasMore:             hasMore,
	}, nil
}

func (zm *ZoteroMCP) handleGetCollection(ctx context.Context, _ *mcp.CallToolRequest, in GetCollectionInput) (*mcp.CallToolResult, GetCollectionOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, GetCollectionOutput{}, err
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, GetCollectionOutput{}, fmt.Errorf("key is required")
	}
	coll, err := zm.client.GetCollectionByKey(ctx, groupID, key)
	if err != nil {
		return nil, GetCollectionOutput{}, fmt.Errorf("failed to get collection %s in %s: %w", key, libraryDesc(groupID, libType), err)
	}
	if coll == nil {
		return nil, GetCollectionOutput{}, fmt.Errorf("collection %s not found in %s", key, libraryDesc(groupID, libType))
	}
	return nil, GetCollectionOutput{Collection: toCollectionView(coll)}, nil
}

func (zm *ZoteroMCP) handleListTags(ctx context.Context, _ *mcp.CallToolRequest, in ListTagsInput) (*mcp.CallToolResult, ListTagsOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, ListTagsOutput{}, err
	}
	tags, lastMod, err := zm.client.GetTags(ctx, groupID, in.SinceVersion)
	if err != nil {
		return nil, ListTagsOutput{}, fmt.Errorf("failed to list tags in %s: %w", libraryDesc(groupID, libType), err)
	}
	if tags == nil {
		tags = []model.Tag{}
	}
	return nil, ListTagsOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Tags:                tags,
		Count:               len(tags),
		LastModifiedVersion: lastMod,
	}, nil
}

func (zm *ZoteroMCP) handleGetDeleted(ctx context.Context, _ *mcp.CallToolRequest, in GetDeletedInput) (*mcp.CallToolResult, GetDeletedOutput, error) {
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, false)
	if err != nil {
		return nil, GetDeletedOutput{}, err
	}
	del, err := zm.client.GetDeleted(ctx, groupID, in.SinceVersion)
	if err != nil {
		return nil, GetDeletedOutput{}, fmt.Errorf("failed to get deleted objects in %s: %w", libraryDesc(groupID, libType), err)
	}
	return nil, GetDeletedOutput{
		GroupID:     groupID,
		LibraryType: libType,
		Deleted:     del,
	}, nil
}

func (zm *ZoteroMCP) handleListItemTypes(_ context.Context, _ *mcp.CallToolRequest, _ EmptyInput) (*mcp.CallToolResult, ListItemTypesOutput, error) {
	validator := model.GetItemTypeValidator()
	types := validator.GetItemTypes()
	out := make([]ItemTypeInfo, 0, len(types))
	for _, t := range types {
		label, _ := validator.GetItemTypeName(t)
		out = append(out, ItemTypeInfo{
			ItemType: t,
			Label:    label,
		})
	}
	return nil, ListItemTypesOutput{
		SchemaVersion: validator.GetSchemaVersion(),
		ItemTypes:     out,
		Count:         len(out),
	}, nil
}

func (zm *ZoteroMCP) handleGetItemTypeSchema(_ context.Context, _ *mcp.CallToolRequest, in ItemTypeSchemaInput) (*mcp.CallToolResult, ItemTypeSchemaOutput, error) {
	itemType := strings.TrimSpace(in.ItemType)
	if itemType == "" {
		return nil, ItemTypeSchemaOutput{}, fmt.Errorf("itemType is required; call list_item_types to see valid values")
	}
	validator := model.GetItemTypeValidator()
	schema, ok := validator.GetItemTypeSchema(itemType)
	if !ok {
		return nil, ItemTypeSchemaOutput{}, fmt.Errorf("unknown itemType %q; call list_item_types to see valid values", itemType)
	}
	return nil, ItemTypeSchemaOutput{
		SchemaVersion: validator.GetSchemaVersion(),
		ItemType:      schema.ItemType,
		Label:         schema.Label,
		Fields:        schema.Fields,
		CreatorTypes:  schema.CreatorTypes,
	}, nil
}

func (zm *ZoteroMCP) handleItemTypesResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	validator := model.GetItemTypeValidator()
	types := validator.GetItemTypes()

	type itemTypeSummary struct {
		ItemType         string `json:"itemType"`
		Label            string `json:"label,omitempty"`
		FieldCount       int    `json:"fieldCount"`
		CreatorTypeCount int    `json:"creatorTypeCount"`
	}
	summaries := make([]itemTypeSummary, 0, len(types))
	for _, t := range types {
		schema, _ := validator.GetItemTypeSchema(t)
		summaries = append(summaries, itemTypeSummary{
			ItemType:         t,
			Label:            schema.Label,
			FieldCount:       len(schema.Fields),
			CreatorTypeCount: len(schema.CreatorTypes),
		})
	}

	payload := map[string]any{
		"schemaVersion": validator.GetSchemaVersion(),
		"count":         len(summaries),
		"itemTypes":     summaries,
		"detailUri":     schemaItemTypeTemplateURI,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal Zotero item types overview: %w", err)
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: "application/json",
			Text:     string(raw),
		}},
	}, nil
}

func (zm *ZoteroMCP) handleItemTypeResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	const prefix = schemaItemTypesResourceURI + "/"
	uri := req.Params.URI
	if !strings.HasPrefix(uri, prefix) {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	itemType := strings.TrimSpace(strings.TrimPrefix(uri, prefix))
	if itemType == "" || strings.Contains(itemType, "/") {
		return nil, mcp.ResourceNotFoundError(uri)
	}

	validator := model.GetItemTypeValidator()
	schema, ok := validator.GetItemTypeSchema(itemType)
	if !ok {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	out := ItemTypeSchemaOutput{
		SchemaVersion: validator.GetSchemaVersion(),
		ItemType:      schema.ItemType,
		Label:         schema.Label,
		Fields:        schema.Fields,
		CreatorTypes:  schema.CreatorTypes,
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal Zotero schema for %q: %w", itemType, err)
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "application/json",
			Text:     string(raw),
		}},
	}, nil
}

func (zm *ZoteroMCP) handleCreateItem(ctx context.Context, _ *mcp.CallToolRequest, in CreateItemInput) (*mcp.CallToolResult, WriteItemOutput, error) {
	if zm.readOnly {
		return nil, WriteItemOutput{}, zm.readOnlyError("create_item")
	}
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, true)
	if err != nil {
		return nil, WriteItemOutput{}, err
	}
	itemType := strings.TrimSpace(in.ItemType)
	if itemType == "" {
		return nil, WriteItemOutput{}, fmt.Errorf("itemType is required; call list_item_types to see valid values")
	}
	itemData, err := model.NewItemGeneric(itemType)
	if err != nil {
		return nil, WriteItemOutput{}, fmt.Errorf("%w; call list_item_types to see valid values", err)
	}
	if err := validateItemCreators(itemType, in.Creators); err != nil {
		return nil, WriteItemOutput{}, err
	}
	if err := validateItemFields(itemType, in.Fields); err != nil {
		return nil, WriteItemOutput{}, err
	}

	itemData.Title = in.Title
	itemData.AbstractNote = in.AbstractNote
	itemData.Date = in.Date
	itemData.Url = in.URL
	itemData.ShortTitle = in.ShortTitle
	itemData.Extra = in.Extra
	itemData.Note = in.Note
	itemData.ParentItem = in.ParentItem
	itemData.Creators = in.Creators
	if in.Tags != nil {
		itemData.Tags = in.Tags
	} else {
		itemData.Tags = []model.ItemTag{}
	}
	if in.Collections != nil {
		itemData.Collections = in.Collections
	} else {
		itemData.Collections = []string{}
	}
	if in.Relations != nil {
		rel := make(model.Relations, len(in.Relations))
		for k, v := range in.Relations {
			rel[k] = model.ZoteroStringList(v)
		}
		itemData.Relations = rel
	} else {
		itemData.Relations = model.Relations{}
	}
	for k, v := range in.Fields {
		if err := applyItemField(itemData, k, v); err != nil {
			return nil, WriteItemOutput{}, err
		}
	}

	var lastMod int64
	key, err := zm.client.UpdateItem(ctx, groupID, itemData, &lastMod)
	if err != nil {
		return nil, WriteItemOutput{}, fmt.Errorf("failed to create item in %s: %w", libraryDesc(groupID, libType), err)
	}

	created, _ := zm.client.GetItemByKey(ctx, groupID, key)
	createdView, _ := toItemView(created)
	return nil, WriteItemOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Key:                 key,
		LastModifiedVersion: lastMod,
		Item:                createdView,
	}, nil
}

func (zm *ZoteroMCP) handleUpdateItem(ctx context.Context, _ *mcp.CallToolRequest, in UpdateItemInput) (*mcp.CallToolResult, WriteItemOutput, error) {
	if zm.readOnly {
		return nil, WriteItemOutput{}, zm.readOnlyError("update_item")
	}
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, true)
	if err != nil {
		return nil, WriteItemOutput{}, err
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, WriteItemOutput{}, fmt.Errorf("key is required")
	}

	existing, err := zm.client.GetItemByKey(ctx, groupID, key)
	if err != nil {
		return nil, WriteItemOutput{}, fmt.Errorf("failed to load item %s in %s before update: %w", key, libraryDesc(groupID, libType), err)
	}
	if existing == nil {
		return nil, WriteItemOutput{}, fmt.Errorf("item %s not found in %s", key, libraryDesc(groupID, libType))
	}
	if in.ExpectedVersion > 0 && existing.Version != in.ExpectedVersion {
		return nil, WriteItemOutput{}, fmt.Errorf("version conflict for item %s: expected %d, current server version is %d; reload the item and retry", key, in.ExpectedVersion, existing.Version)
	}

	merged := existing.Data
	merged.Key = existing.Key
	merged.Version = existing.Version
	if merged.Tags == nil {
		merged.Tags = []model.ItemTag{}
	}
	if merged.Collections == nil {
		merged.Collections = []string{}
	}
	if merged.Relations == nil {
		merged.Relations = model.Relations{}
	}
	if merged.ExtraFields == nil {
		merged.ExtraFields = map[string]string{}
	}

	if in.Title != nil {
		merged.Title = *in.Title
	}
	if in.AbstractNote != nil {
		merged.AbstractNote = *in.AbstractNote
	}
	if in.Date != nil {
		merged.Date = *in.Date
	}
	if in.URL != nil {
		merged.Url = *in.URL
	}
	if in.ShortTitle != nil {
		merged.ShortTitle = *in.ShortTitle
	}
	if in.Extra != nil {
		merged.Extra = *in.Extra
	}
	if in.Note != nil {
		merged.Note = *in.Note
	}
	if in.ParentItem != nil {
		merged.ParentItem = *in.ParentItem
	}
	if in.Creators != nil {
		if err := validateItemCreators(merged.ItemType, *in.Creators); err != nil {
			return nil, WriteItemOutput{}, err
		}
		merged.Creators = *in.Creators
	}
	if in.Tags != nil {
		merged.Tags = *in.Tags
	}
	if in.Collections != nil {
		merged.Collections = *in.Collections
	}
	if in.Relations != nil {
		rel := make(model.Relations, len(in.Relations))
		for k, v := range in.Relations {
			rel[k] = model.ZoteroStringList(v)
		}
		merged.Relations = rel
	}
	if err := validateItemFields(merged.ItemType, in.Fields); err != nil {
		return nil, WriteItemOutput{}, err
	}
	for k, v := range in.Fields {
		if err := applyItemField(&merged, k, v); err != nil {
			return nil, WriteItemOutput{}, err
		}
	}
	for _, fieldName := range in.UnsetFields {
		clearItemField(&merged, fieldName)
	}

	// Do not pass existing.Version as If-Unmodified-Since-Version: that header
	// expects the library-wide Last-Modified-Version, while item-level locking
	// is enforced via merged.Version in the JSON payload.
	var lastMod int64
	updatedKey, err := zm.client.UpdateItem(ctx, groupID, &merged, &lastMod)
	if err != nil {
		return nil, WriteItemOutput{}, fmt.Errorf("failed to update item %s in %s: %w", key, libraryDesc(groupID, libType), err)
	}

	updated, _ := zm.client.GetItemByKey(ctx, groupID, updatedKey)
	updatedView, _ := toItemView(updated)
	return nil, WriteItemOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Key:                 updatedKey,
		LastModifiedVersion: lastMod,
		Item:                updatedView,
	}, nil
}

func (zm *ZoteroMCP) handleDeleteItem(ctx context.Context, _ *mcp.CallToolRequest, in DeleteObjectInput) (*mcp.CallToolResult, DeleteObjectOutput, error) {
	if zm.readOnly {
		return nil, DeleteObjectOutput{}, zm.readOnlyError("delete_item")
	}
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, true)
	if err != nil {
		return nil, DeleteObjectOutput{}, err
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, DeleteObjectOutput{}, fmt.Errorf("key is required")
	}

	existing, err := zm.client.GetItemByKey(ctx, groupID, key)
	if err != nil {
		return nil, DeleteObjectOutput{}, fmt.Errorf("failed to load item %s in %s before delete: %w", key, libraryDesc(groupID, libType), err)
	}
	if existing == nil {
		return nil, DeleteObjectOutput{}, fmt.Errorf("item %s not found in %s", key, libraryDesc(groupID, libType))
	}
	if in.ExpectedVersion > 0 && existing.Version != in.ExpectedVersion {
		return nil, DeleteObjectOutput{}, fmt.Errorf("version conflict for item %s: expected %d, current server version is %d", key, in.ExpectedVersion, existing.Version)
	}

	if err := zm.client.DeleteItem(ctx, groupID, key, existing.Version); err != nil {
		return nil, DeleteObjectOutput{}, fmt.Errorf("failed to delete item %s in %s: %w", key, libraryDesc(groupID, libType), err)
	}
	return nil, DeleteObjectOutput{
		GroupID:     groupID,
		LibraryType: libType,
		Key:         key,
		Deleted:     true,
	}, nil
}

func (zm *ZoteroMCP) handleCreateCollection(ctx context.Context, _ *mcp.CallToolRequest, in CreateCollectionInput) (*mcp.CallToolResult, WriteCollectionOutput, error) {
	if zm.readOnly {
		return nil, WriteCollectionOutput{}, zm.readOnlyError("create_collection")
	}
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, true)
	if err != nil {
		return nil, WriteCollectionOutput{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, WriteCollectionOutput{}, fmt.Errorf("name is required")
	}

	data := &model.CollectionData{
		Name:             name,
		ParentCollection: model.ParentCollection(strings.TrimSpace(in.ParentCollection)),
		Relations:        model.RelationList{},
	}
	var lastMod int64
	key, err := zm.client.UpdateCollection(ctx, groupID, data, &lastMod)
	if err != nil {
		return nil, WriteCollectionOutput{}, fmt.Errorf("failed to create collection in %s: %w", libraryDesc(groupID, libType), err)
	}

	created, _ := zm.client.GetCollectionByKey(ctx, groupID, key)
	return nil, WriteCollectionOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Key:                 key,
		LastModifiedVersion: lastMod,
		Collection:          toCollectionView(created),
	}, nil
}

func (zm *ZoteroMCP) handleUpdateCollection(ctx context.Context, _ *mcp.CallToolRequest, in UpdateCollectionInput) (*mcp.CallToolResult, WriteCollectionOutput, error) {
	if zm.readOnly {
		return nil, WriteCollectionOutput{}, zm.readOnlyError("update_collection")
	}
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, true)
	if err != nil {
		return nil, WriteCollectionOutput{}, err
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, WriteCollectionOutput{}, fmt.Errorf("key is required")
	}

	existing, err := zm.client.GetCollectionByKey(ctx, groupID, key)
	if err != nil {
		return nil, WriteCollectionOutput{}, fmt.Errorf("failed to load collection %s in %s before update: %w", key, libraryDesc(groupID, libType), err)
	}
	if existing == nil {
		return nil, WriteCollectionOutput{}, fmt.Errorf("collection %s not found in %s", key, libraryDesc(groupID, libType))
	}
	if in.ExpectedVersion > 0 && existing.Version != in.ExpectedVersion {
		return nil, WriteCollectionOutput{}, fmt.Errorf("version conflict for collection %s: expected %d, current server version is %d", key, in.ExpectedVersion, existing.Version)
	}

	merged := existing.Data
	merged.Key = existing.Key
	merged.Version = existing.Version
	if merged.Relations == nil {
		merged.Relations = model.RelationList{}
	}
	if in.Name != nil {
		merged.Name = strings.TrimSpace(*in.Name)
		if merged.Name == "" {
			return nil, WriteCollectionOutput{}, fmt.Errorf("name must not be empty")
		}
	}
	if in.ParentCollection != nil {
		merged.ParentCollection = model.ParentCollection(strings.TrimSpace(*in.ParentCollection))
	}

	// Do not pass existing.Version as If-Unmodified-Since-Version: that header
	// expects the library-wide Last-Modified-Version, while collection-level
	// locking is enforced via merged.Version in the JSON payload.
	var lastMod int64
	updatedKey, err := zm.client.UpdateCollection(ctx, groupID, &merged, &lastMod)
	if err != nil {
		return nil, WriteCollectionOutput{}, fmt.Errorf("failed to update collection %s in %s: %w", key, libraryDesc(groupID, libType), err)
	}

	updated, _ := zm.client.GetCollectionByKey(ctx, groupID, updatedKey)
	return nil, WriteCollectionOutput{
		GroupID:             groupID,
		LibraryType:         libType,
		Key:                 updatedKey,
		LastModifiedVersion: lastMod,
		Collection:          toCollectionView(updated),
	}, nil
}

func (zm *ZoteroMCP) handleDeleteCollection(ctx context.Context, _ *mcp.CallToolRequest, in DeleteObjectInput) (*mcp.CallToolResult, DeleteObjectOutput, error) {
	if zm.readOnly {
		return nil, DeleteObjectOutput{}, zm.readOnlyError("delete_collection")
	}
	groupID, libType, err := zm.resolveLibrary(in.GroupID, in.LibraryType, true)
	if err != nil {
		return nil, DeleteObjectOutput{}, err
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, DeleteObjectOutput{}, fmt.Errorf("key is required")
	}

	existing, err := zm.client.GetCollectionByKey(ctx, groupID, key)
	if err != nil {
		return nil, DeleteObjectOutput{}, fmt.Errorf("failed to load collection %s in %s before delete: %w", key, libraryDesc(groupID, libType), err)
	}
	if existing == nil {
		return nil, DeleteObjectOutput{}, fmt.Errorf("collection %s not found in %s", key, libraryDesc(groupID, libType))
	}
	if in.ExpectedVersion > 0 && existing.Version != in.ExpectedVersion {
		return nil, DeleteObjectOutput{}, fmt.Errorf("version conflict for collection %s: expected %d, current server version is %d", key, in.ExpectedVersion, existing.Version)
	}

	if err := zm.client.DeleteCollection(ctx, groupID, key, existing.Version); err != nil {
		return nil, DeleteObjectOutput{}, fmt.Errorf("failed to delete collection %s in %s: %w", key, libraryDesc(groupID, libType), err)
	}
	return nil, DeleteObjectOutput{
		GroupID:     groupID,
		LibraryType: libType,
		Key:         key,
		Deleted:     true,
	}, nil
}

func validateItemFields(itemType string, fields map[string]string) error {
	if len(fields) == 0 {
		return nil
	}
	validator := model.GetItemTypeValidator()
	for field := range fields {
		switch field {
		case "key", "version", "itemType", "dateAdded", "dateModified", "tags", "creators", "collections", "relations":
			return fmt.Errorf("field %q cannot be set via 'fields'; use the dedicated parameter", field)
		}
		if !validator.HasField(itemType, field) {
			return fmt.Errorf("field %q is not valid for itemType %q; call get_item_type_schema(itemType=%q) to inspect allowed fields", field, itemType, itemType)
		}
	}
	return nil
}

func validateItemCreators(itemType string, creators []model.ItemDataPerson) error {
	if len(creators) == 0 {
		return nil
	}
	validator := model.GetItemTypeValidator()
	allowed, _ := validator.GetCreatorTypes(itemType)
	for i, c := range creators {
		ct := strings.TrimSpace(c.CreatorType)
		if ct == "" {
			return fmt.Errorf("creators[%d].creatorType is required for itemType %q (allowed: %v); call get_item_type_schema(itemType=%q) for details", i, itemType, allowed, itemType)
		}
		if !validator.HasCreatorType(itemType, ct) {
			return fmt.Errorf("creatorType %q is not valid for itemType %q (allowed: %v); call get_item_type_schema(itemType=%q) for details", ct, itemType, allowed, itemType)
		}
	}
	return nil
}

func applyItemField(item *model.ItemGeneric, field, value string) error {
	switch field {
	case "title":
		item.Title = value
	case "abstractNote":
		item.AbstractNote = value
	case "date":
		item.Date = value
	case "url":
		item.Url = value
	case "extra":
		item.Extra = value
	case "shortTitle":
		item.ShortTitle = value
	case "note":
		item.Note = value
	case "parentItem":
		item.ParentItem = value
	case "linkMode":
		item.LinkMode = value
	case "contentType":
		item.ContentType = value
	case "charset":
		item.Charset = value
	case "filename":
		item.Filename = value
	case "md5":
		item.MD5 = value
	case "mtime":
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid integer for field mtime: %w", err)
		}
		item.MTime = parsed
	case "key", "version", "itemType", "dateAdded", "dateModified", "tags", "creators", "collections", "relations":
		return fmt.Errorf("field %q cannot be set via 'fields'; use the dedicated parameter", field)
	default:
		if item.ExtraFields == nil {
			item.ExtraFields = make(map[string]string)
		}
		if value == "" {
			delete(item.ExtraFields, field)
		} else {
			item.ExtraFields[field] = value
		}
	}
	return nil
}

func clearItemField(item *model.ItemGeneric, field string) {
	switch field {
	case "title":
		item.Title = ""
	case "abstractNote":
		item.AbstractNote = ""
	case "date":
		item.Date = ""
	case "url":
		item.Url = ""
	case "extra":
		item.Extra = ""
	case "shortTitle":
		item.ShortTitle = ""
	case "note":
		item.Note = ""
	case "parentItem":
		item.ParentItem = ""
	case "linkMode":
		item.LinkMode = ""
	case "contentType":
		item.ContentType = ""
	case "charset":
		item.Charset = ""
	case "filename":
		item.Filename = ""
	case "md5":
		item.MD5 = ""
	case "mtime":
		item.MTime = 0
	case "tags":
		item.Tags = []model.ItemTag{}
	case "creators":
		item.Creators = nil
	case "collections":
		item.Collections = []string{}
	case "relations":
		item.Relations = model.Relations{}
	default:
		if item.ExtraFields != nil {
			delete(item.ExtraFields, field)
		}
	}
}
