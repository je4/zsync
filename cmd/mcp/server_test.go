package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/je4/zsync/v2/pkg/zotero/client"
	"github.com/je4/zsync/v2/pkg/zotero/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mockZotero struct {
	mu          sync.Mutex
	server      *httptest.Server
	version     int64
	items       map[string]model.Item
	collections map[string]model.Collection
	lastPost    []map[string]any
}

func newMockZotero(t *testing.T) *mockZotero {
	t.Helper()
	mz := &mockZotero{
		version:     10,
		items:       make(map[string]model.Item),
		collections: make(map[string]model.Collection),
	}
	mz.items["ITEM0001"] = model.Item{
		Key:     "ITEM0001",
		Version: 5,
		Library: model.Library{Type: "group", Id: 123, Name: "Test Group"},
		Data: model.ItemGeneric{
			ItemDataBase: model.ItemDataBase{
				Key:         "ITEM0001",
				Version:     5,
				ItemType:    "journalArticle",
				Tags:        []model.ItemTag{{Tag: "existing-tag"}},
				Collections: []string{"COLL0001"},
				Relations:   model.Relations{},
				Creators: []model.ItemDataPerson{
					{CreatorType: "author", FirstName: "Ada", LastName: "Lovelace"},
				},
			},
			Title:       "Original Title",
			Date:        "2024",
			Extra:       "keep me",
			ExtraFields: map[string]string{"DOI": "10.1000/test"},
		},
	}
	mz.collections["COLL0001"] = model.Collection{
		Key:     "COLL0001",
		Version: 3,
		Library: model.Library{Type: "group", Id: 123, Name: "Test Group"},
		Data: model.CollectionData{
			Key:              "COLL0001",
			Name:             "Initial Collection",
			Version:          3,
			Relations:        model.RelationList{},
			ParentCollection: "",
		},
	}
	mz.collections["COLL0002"] = model.Collection{
		Key:     "COLL0002",
		Version: 4,
		Library: model.Library{Type: "group", Id: 123, Name: "Test Group"},
		Data: model.CollectionData{
			Key:              "COLL0002",
			Name:             "Child Collection",
			Version:          4,
			Relations:        model.RelationList{},
			ParentCollection: "COLL0001",
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/keys/current", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, map[string]any{
			"key":      "test-key",
			"userID":   42,
			"username": "tester",
		})
	})
	mux.HandleFunc("/users/42/groups", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, []model.Group{
			{Id: 123, Version: mz.version, Data: model.GroupData{Id: 123, Name: "Test Group", Type: "Private"}},
		})
	})
	mux.HandleFunc("/groups/123/items", func(w http.ResponseWriter, r *http.Request) {
		mz.mu.Lock()
		defer mz.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			list := make([]model.Item, 0, len(mz.items))
			q := strings.ToLower(r.URL.Query().Get("q"))
			for _, it := range mz.items {
				if q != "" && !strings.Contains(strings.ToLower(it.Data.Title), q) {
					continue
				}
				list = append(list, it)
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Total-Results", "1")
			w.Header().Set("Last-Modified-Version", "10")
			_ = json.MarshalWrite(w, list)
		case http.MethodPost:
			if imsv := r.Header.Get("If-Unmodified-Since-Version"); imsv != "" {
				if imsv != strconv.FormatInt(mz.version, 10) {
					http.Error(w, fmt.Sprintf("Library has been modified since specified version (expected %s, found %d)", imsv, mz.version), http.StatusPreconditionFailed)
					return
				}
			}
			var payload []map[string]any
			if err := json.UnmarshalRead(r.Body, &payload); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mz.lastPost = payload
			mz.version++
			respSuccess := map[string]string{}
			for i, entry := range payload {
				idx := string(rune('0' + i))
				key, _ := entry["key"].(string)
				if key == "" {
					key = "NEWITEM1"
				}
				raw, _ := json.Marshal(entry)
				var data model.ItemGeneric
				_ = json.Unmarshal(raw, &data)
				data.Key = key
				data.Version = mz.version
				mz.items[key] = model.Item{
					Key:     key,
					Version: mz.version,
					Library: model.Library{Type: "group", Id: 123, Name: "Test Group"},
					Data:    data,
				}
				respSuccess[idx] = key
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Last-Modified-Version", "11")
			_ = json.MarshalWrite(w, model.ItemCollectionCreateResult{
				Success: respSuccess,
			})
		}
	})
	mux.HandleFunc("/groups/123/items/", func(w http.ResponseWriter, r *http.Request) {
		mz.mu.Lock()
		defer mz.mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/groups/123/items/")
		it, ok := mz.items[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodDelete {
			delete(mz.items, key)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, it)
	})
	mux.HandleFunc("/groups/123/collections", func(w http.ResponseWriter, r *http.Request) {
		mz.mu.Lock()
		defer mz.mu.Unlock()
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		list := make([]model.Collection, 0, len(mz.collections))
		for _, k := range []string{"COLL0001", "COLL0002"} {
			if c, ok := mz.collections[k]; ok {
				list = append(list, c)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Total-Results", "2")
		w.Header().Set("Last-Modified-Version", "10")
		_ = json.MarshalWrite(w, list)
	})
	mux.HandleFunc("/groups/123/collections/", func(w http.ResponseWriter, r *http.Request) {
		mz.mu.Lock()
		defer mz.mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/groups/123/collections/")
		c, ok := mz.collections[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, c)
	})

	mz.server = httptest.NewServer(mux)
	t.Cleanup(mz.server.Close)
	return mz
}

func connectMCPClient(t *testing.T, endpoint string, authToken string) *mcp.ClientSession {
	t.Helper()
	httpClient := &http.Client{}
	if authToken != "" {
		httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.Header.Set("Authorization", "Bearer "+authToken)
			return http.DefaultTransport.RoundTrip(clone)
		})
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("failed to connect MCP client: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestMCPServerEndToEnd(t *testing.T) {
	mz := newMockZotero(t)
	zotClient, err := client.NewClient(context.Background(), mz.server.URL, "test-key", nil)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	cfg := defaultConfig()
	cfg.DefaultGroupID = 123
	cfg.Stateless = true

	zotMCP := NewZoteroMCP(zotClient, cfg.DefaultGroupID, false, nil)
	httpSrv := httptest.NewServer(newHTTPHandler(cfg, zotMCP.NewMCPServer("test")))
	t.Cleanup(httpSrv.Close)

	session := connectMCPClient(t, httpSrv.URL+"/mcp", "")

	// 1. List tools and verify every tool has a clear description.
	toolsRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(toolsRes.Tools) < 15 {
		t.Fatalf("expected at least 15 tools, got %d", len(toolsRes.Tools))
	}
	for _, tool := range toolsRes.Tools {
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("tool %q has empty description", tool.Name)
		}
	}

	// 2. Call list_groups.
	groupsRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_groups",
		Arguments: map[string]any{},
	})
	if err != nil || groupsRes.IsError {
		t.Fatalf("list_groups failed: res=%v err=%v", groupsRes, err)
	}

	// 3. Call search_items using default group ID.
	searchRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "search_items",
		Arguments: map[string]any{"q": "original", "limit": 10},
	})
	if err != nil || searchRes.IsError {
		t.Fatalf("search_items failed: res=%v err=%v", searchRes, err)
	}

	// 4. Call update_item and verify Load-Merge-Save preserves untouched fields.
	updateRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "update_item",
		Arguments: map[string]any{
			"key":             "ITEM0001",
			"expectedVersion": 5,
			"title":           "Updated Title",
			"unsetFields":     []string{"DOI"},
		},
	})
	if err != nil || updateRes.IsError {
		t.Fatalf("update_item failed: res=%v err=%v", updateRes, err)
	}

	mz.mu.Lock()
	updated := mz.items["ITEM0001"]
	mz.mu.Unlock()
	if updated.Data.Title != "Updated Title" {
		t.Errorf("expected updated title, got %q", updated.Data.Title)
	}
	if updated.Data.Extra != "keep me" {
		t.Errorf("expected Extra field to be preserved, got %q", updated.Data.Extra)
	}
	if len(updated.Data.Tags) != 1 || updated.Data.Tags[0].Tag != "existing-tag" {
		t.Errorf("expected existing tags to be preserved, got %+v", updated.Data.Tags)
	}
	if updated.Data.ExtraFields != nil && updated.Data.ExtraFields["DOI"] != "" {
		t.Errorf("expected DOI to be cleared via unsetFields, got %q", updated.Data.ExtraFields["DOI"])
	}

	// 5. Verify optimistic locking rejects stale expectedVersion.
	conflictRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "update_item",
		Arguments: map[string]any{
			"key":             "ITEM0001",
			"expectedVersion": 5,
			"title":           "Should Fail",
		},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error on version conflict: %v", err)
	}
	if !conflictRes.IsError {
		t.Fatalf("expected IsError=true on version conflict")
	}

	// 6. Verify create_item validates itemType and creates item.
	createRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_item",
		Arguments: map[string]any{
			"itemType": "book",
			"title":    "New Book",
			"fields":   map[string]any{"publisher": "Example Press"},
		},
	})
	if err != nil || createRes.IsError {
		t.Fatalf("create_item failed: res=%v err=%v", createRes, err)
	}

	// 7. Verify list_item_types works and returns schemaVersion.
	typesRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_item_types",
		Arguments: map[string]any{},
	})
	if err != nil || typesRes.IsError {
		t.Fatalf("list_item_types failed: res=%v err=%v", typesRes, err)
	}
	typesJSON, err := json.Marshal(typesRes.StructuredContent)
	if err != nil {
		t.Fatalf("failed to marshal list_item_types output: %v", err)
	}
	var typesOut ListItemTypesOutput
	if err := json.Unmarshal(typesJSON, &typesOut); err != nil {
		t.Fatalf("failed to unmarshal list_item_types output: %v", err)
	}
	if typesOut.SchemaVersion <= 0 {
		t.Errorf("expected positive schemaVersion in list_item_types, got %d", typesOut.SchemaVersion)
	}

	// 8. Verify get_item_type_schema returns fields (with baseField) and creatorTypes (with primary).
	schemaRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "get_item_type_schema",
		Arguments: map[string]any{"itemType": "artwork"},
	})
	if err != nil || schemaRes.IsError {
		t.Fatalf("get_item_type_schema failed: res=%v err=%v", schemaRes, err)
	}
	schemaJSON, err := json.Marshal(schemaRes.StructuredContent)
	if err != nil {
		t.Fatalf("failed to marshal get_item_type_schema output: %v", err)
	}
	var schemaOut ItemTypeSchemaOutput
	if err := json.Unmarshal(schemaJSON, &schemaOut); err != nil {
		t.Fatalf("failed to unmarshal get_item_type_schema output: %v", err)
	}
	if schemaOut.ItemType != "artwork" || schemaOut.SchemaVersion <= 0 {
		t.Errorf("unexpected get_item_type_schema output: %+v", schemaOut)
	}
	foundMedium := false
	for _, f := range schemaOut.Fields {
		if f.Field == "artworkMedium" && f.BaseField == "medium" {
			foundMedium = true
		}
	}
	if !foundMedium {
		t.Errorf("expected artworkMedium -> medium baseField in artwork schema")
	}
	foundArtist := false
	for _, ct := range schemaOut.CreatorTypes {
		if ct.CreatorType == "artist" && ct.Primary {
			foundArtist = true
		}
	}
	if !foundArtist {
		t.Errorf("expected primary creatorType 'artist' in artwork schema")
	}

	// Unknown itemType should return IsError=true.
	badSchemaRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "get_item_type_schema",
		Arguments: map[string]any{"itemType": "doesNotExist"},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error for unknown itemType schema: %v", err)
	}
	if !badSchemaRes.IsError {
		t.Fatalf("expected IsError=true for unknown itemType in get_item_type_schema")
	}

	// 9. Verify MCP schema resources (overview + template).
	overviewRes, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: schemaItemTypesResourceURI,
	})
	if err != nil || len(overviewRes.Contents) == 0 {
		t.Fatalf("failed to read %s: res=%v err=%v", schemaItemTypesResourceURI, overviewRes, err)
	}
	if !strings.Contains(overviewRes.Contents[0].Text, `"artwork"`) {
		t.Errorf("expected overview resource to mention artwork, got %s", overviewRes.Contents[0].Text)
	}

	detailRes, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "zotero://schema/item-types/artwork",
	})
	if err != nil || len(detailRes.Contents) == 0 {
		t.Fatalf("failed to read artwork schema resource: res=%v err=%v", detailRes, err)
	}
	var detailOut ItemTypeSchemaOutput
	if err := json.Unmarshal([]byte(detailRes.Contents[0].Text), &detailOut); err != nil {
		t.Fatalf("failed to unmarshal artwork schema resource: %v", err)
	}
	if detailOut.ItemType != "artwork" || len(detailOut.Fields) == 0 {
		t.Errorf("unexpected artwork resource content: %+v", detailOut)
	}

	// 10. Verify create_item and update_item reject invalid fields and creatorTypes.
	badFieldCreate, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_item",
		Arguments: map[string]any{
			"itemType": "book",
			"title":    "Bad Field Book",
			"fields":   map[string]any{"notARealField": "value"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error on invalid create field: %v", err)
	}
	if !badFieldCreate.IsError {
		t.Fatalf("expected IsError=true for invalid field in create_item")
	}

	badCreatorCreate, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_item",
		Arguments: map[string]any{
			"itemType": "book",
			"title":    "Bad Creator Book",
			"creators": []map[string]any{
				{"creatorType": "programmer", "firstName": "Grace", "lastName": "Hopper"},
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error on invalid create creatorType: %v", err)
	}
	if !badCreatorCreate.IsError {
		t.Fatalf("expected IsError=true for invalid creatorType in create_item")
	}

	badFieldUpdate, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "update_item",
		Arguments: map[string]any{
			"key":    "ITEM0001",
			"fields": map[string]any{"notARealField": "value"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error on invalid update field: %v", err)
	}
	if !badFieldUpdate.IsError {
		t.Fatalf("expected IsError=true for invalid field in update_item")
	}
	badCreatorUpdate, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "update_item",
		Arguments: map[string]any{
			"key": "ITEM0001",
			"creators": []map[string]any{
				{"creatorType": "artist", "firstName": "Ada", "lastName": "Lovelace"},
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected protocol error on invalid update creatorType: %v", err)
	}
	if !badCreatorUpdate.IsError {
		t.Fatalf("expected IsError=true for invalid creatorType in update_item")
	}

	// Verify list_collections and get_collection pass MCP output schema validation
	// when Zotero returns parentCollection: false for top-level collections.
	listCollRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_collections",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("list_collections returned error: %v", err)
	}
	if listCollRes.IsError {
		t.Fatalf("list_collections returned IsError=true: %s", extractText(listCollRes))
	}
	var listCollOut ListCollectionsOutput
	if raw, err := json.Marshal(listCollRes.StructuredContent); err != nil {
		t.Fatalf("marshal list_collections structured content failed: %v", err)
	} else if err := json.Unmarshal(raw, &listCollOut); err != nil {
		t.Fatalf("unmarshal list_collections output failed: %v", err)
	}
	if len(listCollOut.Collections) != 2 {
		t.Fatalf("expected 2 collections, got %d", len(listCollOut.Collections))
	}
	if listCollOut.Collections[0].Data.ParentCollection != "" {
		t.Fatalf("expected empty string parentCollection for top-level collection, got %q", listCollOut.Collections[0].Data.ParentCollection)
	}
	if listCollOut.Collections[1].Data.ParentCollection != "COLL0001" {
		t.Fatalf("expected parentCollection COLL0001 for child collection, got %q", listCollOut.Collections[1].Data.ParentCollection)
	}

	topCollRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_collections",
		Arguments: map[string]any{"topOnly": true},
	})
	if err != nil || topCollRes.IsError {
		t.Fatalf("list_collections(topOnly=true) failed: err=%v isError=%v text=%s", err, topCollRes != nil && topCollRes.IsError, extractText(topCollRes))
	}
	var topCollOut ListCollectionsOutput
	if raw, err := json.Marshal(topCollRes.StructuredContent); err != nil {
		t.Fatalf("marshal topOnly list_collections failed: %v", err)
	} else if err := json.Unmarshal(raw, &topCollOut); err != nil {
		t.Fatalf("unmarshal topOnly list_collections failed: %v", err)
	}
	if len(topCollOut.Collections) != 1 || topCollOut.Collections[0].Key != "COLL0001" {
		t.Fatalf("expected only top-level collection COLL0001, got %+v", topCollOut.Collections)
	}

	getCollRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "get_collection",
		Arguments: map[string]any{"key": "COLL0001"},
	})
	if err != nil || getCollRes.IsError {
		t.Fatalf("get_collection(COLL0001) failed: err=%v isError=%v text=%s", err, getCollRes != nil && getCollRes.IsError, extractText(getCollRes))
	}
	var getCollOut GetCollectionOutput
	if raw, err := json.Marshal(getCollRes.StructuredContent); err != nil {
		t.Fatalf("marshal get_collection failed: %v", err)
	} else if err := json.Unmarshal(raw, &getCollOut); err != nil {
		t.Fatalf("unmarshal get_collection failed: %v", err)
	}
	if getCollOut.Collection == nil || getCollOut.Collection.Data.ParentCollection != "" {
		t.Fatalf("expected top-level get_collection parentCollection to be empty string, got %+v", getCollOut.Collection)
	}
}

func extractText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestReadOnlyAndBearerAuth(t *testing.T) {
	mz := newMockZotero(t)
	zotClient, err := client.NewClient(context.Background(), mz.server.URL, "test-key", nil)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	cfg := defaultConfig()
	if !cfg.ReadOnly {
		t.Fatalf("expected defaultConfig().ReadOnly to be true")
	}
	cfg.Stateless = true
	cfg.AuthToken = "secret-token"

	zotMCP := NewZoteroMCP(zotClient, 123, cfg.ReadOnly, nil)
	httpSrv := httptest.NewServer(newHTTPHandler(cfg, zotMCP.NewMCPServer("test")))
	t.Cleanup(httpSrv.Close)

	// Unauthenticated request must return 401.
	resp, err := http.Post(httpSrv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("unauthenticated POST failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", resp.StatusCode)
	}

	// Healthz must remain accessible without Bearer token.
	hResp, err := http.Get(httpSrv.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz failed: %v", err)
	}
	_ = hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /healthz, got %d", hResp.StatusCode)
	}

	// Authenticated client should see write/delete tools marked as read-only disabled, and calling them must fail.
	session := connectMCPClient(t, httpSrv.URL+"/mcp", "secret-token")
	toolsRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	writeTools := map[string]bool{
		"create_item":       false,
		"update_item":       false,
		"delete_item":       false,
		"create_collection": false,
		"update_collection": false,
		"delete_collection": false,
	}
	for _, tool := range toolsRes.Tools {
		if _, ok := writeTools[tool.Name]; ok {
			writeTools[tool.Name] = true
			if !strings.Contains(tool.Description, "READ-ONLY MODE") {
				t.Errorf("write/delete tool %q description should announce read-only mode, got: %q", tool.Name, tool.Description)
			}
		}
	}
	for name, seen := range writeTools {
		if !seen {
			t.Errorf("expected write/delete tool %q to be registered in read-only mode so it can report itself as disabled", name)
		}
	}

	callCases := []struct {
		name string
		args map[string]any
	}{
		{"create_item", map[string]any{"itemType": "journalArticle", "title": "Blocked"}},
		{"update_item", map[string]any{"key": "ABCD1234", "title": "Blocked"}},
		{"delete_item", map[string]any{"key": "ABCD1234"}},
		{"create_collection", map[string]any{"name": "Blocked"}},
		{"update_collection", map[string]any{"key": "COLL0001", "name": "Blocked"}},
		{"delete_collection", map[string]any{"key": "COLL0001"}},
	}
	for _, tc := range callCases {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      tc.name,
			Arguments: tc.args,
		})
		if err != nil {
			t.Fatalf("CallTool(%s) returned transport error: %v", tc.name, err)
		}
		if !res.IsError {
			t.Errorf("expected CallTool(%s) to return IsError=true in read-only mode", tc.name)
		}
		if text := extractText(res); !strings.Contains(strings.ToLower(text), "read-only mode") || !strings.Contains(text, tc.name) {
			t.Errorf("expected %s error message to mention read-only mode and tool name, got: %q", tc.name, text)
		}
	}
}

func TestConfigReadOnlyDefaultAndOverride(t *testing.T) {
	if !defaultConfig().ReadOnly {
		t.Fatalf("expected defaultConfig().ReadOnly to be true")
	}

	dir := t.TempDir()

	// Omitting read_only must keep the server in read-only mode.
	emptyCfgPath := filepath.Join(dir, "default.toml")
	if err := os.WriteFile(emptyCfgPath, []byte("service = \"zotero-mcp\"\n"), 0600); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	cfgDefault, err := LoadConfig(emptyCfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(default.toml) failed: %v", err)
	}
	if !cfgDefault.ReadOnly {
		t.Fatalf("expected ReadOnly=true when read_only is omitted from config")
	}

	// Explicitly setting read_only = false enables RW mode.
	rwCfgPath := filepath.Join(dir, "rw.toml")
	if err := os.WriteFile(rwCfgPath, []byte("read_only = false\n"), 0600); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	cfgRW, err := LoadConfig(rwCfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(rw.toml) failed: %v", err)
	}
	if cfgRW.ReadOnly {
		t.Fatalf("expected ReadOnly=false when read_only = false is set in config")
	}
}

func TestConfigTransportValidation(t *testing.T) {
	if got := defaultConfig().Transport; got != "http" {
		t.Fatalf("expected default transport %q, got %q", "http", got)
	}

	dir := t.TempDir()
	stdioCfgPath := filepath.Join(dir, "stdio.toml")
	if err := os.WriteFile(stdioCfgPath, []byte("transport = \" STDIO \"\ntls = true\n"), 0600); err != nil {
		t.Fatalf("failed to write stdio config: %v", err)
	}
	cfgStdio, err := LoadConfig(stdioCfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(stdio.toml) failed: %v", err)
	}
	if cfgStdio.Transport != "stdio" {
		t.Fatalf("expected normalized transport %q, got %q", "stdio", cfgStdio.Transport)
	}
	if err := cfgStdio.Validate(); err != nil {
		t.Fatalf("expected stdio config to ignore missing TLS cert/key, got error: %v", err)
	}

	invalidCfg := defaultConfig()
	invalidCfg.Transport = "grpc"
	if err := invalidCfg.Validate(); err == nil {
		t.Fatalf("expected Validate() to reject unsupported transport")
	}
}

func TestStdioHelperProcess(t *testing.T) {
	if os.Getenv("ZOTERO_MCP_STDIO_HELPER") != "1" {
		return
	}
	endpoint := os.Getenv("ZOTERO_MCP_TEST_ENDPOINT")
	zotClient, err := client.NewClient(context.Background(), endpoint, "test-key", nil)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	zotMCP := NewZoteroMCP(zotClient, 123, true, nil)
	if err := zotMCP.NewMCPServer("test").Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		t.Fatalf("StdioTransport Run failed: %v", err)
	}
}

func TestMCPServerStdioTransport(t *testing.T) {
	mz := newMockZotero(t)

	cmd := exec.Command(os.Args[0], "-test.run=TestStdioHelperProcess")
	cmd.Env = append(os.Environ(),
		"ZOTERO_MCP_STDIO_HELPER=1",
		"ZOTERO_MCP_TEST_ENDPOINT="+mz.server.URL,
	)

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-stdio-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("stdio Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	toolsRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools over stdio failed: %v", err)
	}
	hasListGroups := false
	hasCreateItem := false
	for _, tool := range toolsRes.Tools {
		switch tool.Name {
		case "list_groups":
			hasListGroups = true
		case "create_item":
			hasCreateItem = true
			if !strings.Contains(tool.Description, "READ-ONLY MODE") {
				t.Errorf("write tool %q description should announce read-only mode over stdio, got: %q", tool.Name, tool.Description)
			}
		case "update_item", "delete_item", "create_collection", "update_collection", "delete_collection":
			if !strings.Contains(tool.Description, "READ-ONLY MODE") {
				t.Errorf("write/delete tool %q description should announce read-only mode over stdio, got: %q", tool.Name, tool.Description)
			}
		}
	}
	if !hasListGroups {
		t.Fatalf("expected list_groups tool to be available over stdio")
	}
	if !hasCreateItem {
		t.Fatalf("expected create_item tool to be registered over stdio in read-only mode so it can report itself as disabled")
	}

	writeRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "create_item",
		Arguments: map[string]any{"itemType": "book", "title": "Blocked"},
	})
	if err != nil {
		t.Fatalf("CallTool(create_item) over stdio returned transport error: %v", err)
	}
	if !writeRes.IsError || !strings.Contains(strings.ToLower(extractText(writeRes)), "read-only mode") {
		t.Fatalf("expected create_item over stdio to report read-only mode error, got IsError=%v text=%q", writeRes.IsError, extractText(writeRes))
	}

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_groups",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(list_groups) over stdio failed: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected list_groups over stdio to succeed")
	}
}

func TestReadDotEnvValue(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := strings.Join([]string{
		"# comment",
		"OTHER=ignored",
		`export ZOTERO_API_KEY="abc-123"`,
		"",
	}, "\n")
	if err := os.WriteFile(envPath, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write .env: %v", err)
	}

	got := readDotEnvValue("ZOTERO_API_KEY", filepath.Join(dir, "missing.env"), envPath)
	if got != "abc-123" {
		t.Fatalf("expected ZOTERO_API_KEY=%q, got %q", "abc-123", got)
	}

	// Single-quoted value and fallback across config-relative candidates.
	cfgDir := filepath.Join(dir, "configs")
	if err := os.Mkdir(cfgDir, 0700); err != nil {
		t.Fatalf("failed to create configs dir: %v", err)
	}
	cfgFile := filepath.Join(cfgDir, "zoteromcp.toml")
	candidates := dotEnvCandidates(cfgFile)
	if len(candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %d", len(candidates))
	}
	if got := readDotEnvValue("ZOTERO_API_KEY", candidates[1:]...); got != "abc-123" {
		t.Fatalf("expected parent .env lookup to return %q, got %q", "abc-123", got)
	}
}

func TestLocalZoteroMCPConfig(t *testing.T) {
	cfgPath := filepath.Join("..", "..", "configs", "zoteromcp.toml")
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		t.Skip("configs/zoteromcp.toml not present")
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(%s) failed: %v", cfgPath, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}
	if cfg.Transport != "stdio" {
		t.Fatalf("expected transport %q, got %q", "stdio", cfg.Transport)
	}
	if !cfg.ReadOnly {
		t.Fatalf("expected read_only=true")
	}
	if cfg.Apikey != "" {
		t.Fatalf("expected apikey to remain empty in config (loaded from .env / ZOTERO_API_KEY)")
	}
}

func TestInitZoteroClientDetectAPIKey(t *testing.T) {
	if !isDetectAPIKey("detect") || !isDetectAPIKey(" DETECT ") {
		t.Fatalf("expected isDetectAPIKey to match case-insensitively with trimming")
	}
	if isDetectAPIKey("") || isDetectAPIKey("real-key") {
		t.Fatalf("expected isDetectAPIKey to return false for empty or real keys")
	}

	var (
		gotServerID  string
		gotAppName   string
		gotAPIKey    string
		calledKeys   bool
		rejectAuth   bool
		expectedKey  = "local-detected-key-32chars123456"
		expectedSrv  = "local-srv-123"
		expectedName = "zotero-mcp-test"
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Zotero-Server-ID", expectedSrv)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/keys/current", func(w http.ResponseWriter, _ *http.Request) {
		calledKeys = true
		http.Error(w, "should not call /keys/current in detect mode", http.StatusNotFound)
	})
	mux.HandleFunc("/local/authorize", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if rejectAuth {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		gotServerID = r.Header.Get("Zotero-Server-ID")
		var body map[string]any
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if v, ok := body["appName"].(string); ok {
			gotAppName = v
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, map[string]any{
			"key":      expectedKey,
			"remember": true,
		})
	})
	mux.HandleFunc("/users/0/groups", func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get("Zotero-API-Key")
		w.Header().Set("Content-Type", "application/json")
		_ = json.MarshalWrite(w, []model.Group{})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfg := defaultConfig()
	cfg.Service = expectedName
	cfg.Endpoint = srv.URL
	cfg.Apikey = " DETECT "

	zotClient, err := initZoteroClient(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("initZoteroClient(detect) failed: %v", err)
	}
	if calledKeys {
		t.Fatalf("expected /keys/current not to be called when apikey is detect")
	}
	if gotServerID != expectedSrv {
		t.Fatalf("expected Zotero-Server-ID %q, got %q", expectedSrv, gotServerID)
	}
	if gotAppName != expectedName {
		t.Fatalf("expected appName %q, got %q", expectedName, gotAppName)
	}
	if _, err := zotClient.GetGroups(context.Background()); err != nil {
		t.Fatalf("GetGroups failed: %v", err)
	}
	if gotAPIKey != expectedKey {
		t.Fatalf("expected Zotero-API-Key header %q, got %q", expectedKey, gotAPIKey)
	}

	rejectAuth = true
	if _, err := initZoteroClient(context.Background(), cfg, nil); err == nil {
		t.Fatalf("expected initZoteroClient(detect) to fail when /local/authorize returns 403")
	}
}

func TestPersonalUserLibraryLocalAndCloud(t *testing.T) {
	connectSession := func(t *testing.T, endpoint, apiKey string, readOnly bool) *mcp.ClientSession {
		t.Helper()
		zotClient, err := client.NewClient(context.Background(), endpoint, apiKey, nil)
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		zm := NewZoteroMCP(zotClient, 0, readOnly, nil)
		httpSrv := httptest.NewServer(newHTTPHandler(defaultConfig(), zm.NewMCPServer("test")))
		t.Cleanup(httpSrv.Close)

		mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
		session, err := mcpClient.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint: httpSrv.URL + "/mcp",
		}, nil)
		if err != nil {
			t.Fatalf("MCP connect failed: %v", err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}

	t.Run("local user library uses /users/0", func(t *testing.T) {
		mux := http.NewServeMux()
		mux.HandleFunc("/users/0/groups", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, []model.Group{})
		})
		mux.HandleFunc("/users/0/collections", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Total-Results", "1")
			w.Header().Set("Last-Modified-Version", "7")
			_ = json.MarshalWrite(w, []model.Collection{{
				Key:     "D7N9WR56",
				Version: 7,
				Library: model.Library{Type: "user", Id: 0, Name: "My Library"},
				Data: model.CollectionData{
					Key:              "D7N9WR56",
					Name:             "export 21.3.2018, 16:11:04",
					Relations:        model.RelationList{},
					ParentCollection: "",
				},
			}})
		})
		mux.HandleFunc("/users/0/items", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "collection search must use /collections/<key>/items, not /items?collection=", http.StatusBadRequest)
		})
		mux.HandleFunc("/users/0/collections/D7N9WR56/items", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("collection") {
				http.Error(w, "unexpected collection query parameter", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Total-Results", "1")
			w.Header().Set("Last-Modified-Version", "7")
			_ = json.MarshalWrite(w, []model.Item{{
				Key:     "USERIT01",
				Version: 3,
				Library: model.Library{Type: "user", Id: 0, Name: "My Library"},
				Data: model.ItemGeneric{
					Key:      "USERIT01",
					Version:  3,
					ItemType: "book",
					Title:    "Local Personal Book",
				},
			}})
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)

		session := connectSession(t, srv.URL, "", true)

		groupsRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_groups"})
		if err != nil || groupsRes.IsError {
			t.Fatalf("list_groups failed: err=%v text=%s", err, extractText(groupsRes))
		}
		var groupsOut ListGroupsOutput
		raw, _ := json.Marshal(groupsRes.StructuredContent)
		if err := json.Unmarshal(raw, &groupsOut); err != nil {
			t.Fatalf("unmarshal list_groups failed: %v", err)
		}
		if groupsOut.UserLibrary == nil || !groupsOut.UserLibrary.IsLocal || !groupsOut.UserLibrary.Readable || groupsOut.UserLibrary.Writable {
			t.Fatalf("unexpected local userLibrary info: %+v", groupsOut.UserLibrary)
		}

		collRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "list_collections",
			Arguments: map[string]any{"libraryType": "user", "topOnly": true},
		})
		if err != nil || collRes.IsError {
			t.Fatalf("list_collections(user) failed: err=%v text=%s", err, extractText(collRes))
		}
		var collOut ListCollectionsOutput
		raw, _ = json.Marshal(collRes.StructuredContent)
		if err := json.Unmarshal(raw, &collOut); err != nil {
			t.Fatalf("unmarshal list_collections failed: %v", err)
		}
		if collOut.LibraryType != "user" || collOut.GroupID != 0 || len(collOut.Collections) != 1 || collOut.Collections[0].Key != "D7N9WR56" {
			t.Fatalf("unexpected user collections output: %+v", collOut)
		}

		searchRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "search_items",
			Arguments: map[string]any{"libraryType": "user", "collection": "D7N9WR56"},
		})
		if err != nil || searchRes.IsError {
			t.Fatalf("search_items(user) failed: err=%v text=%s", err, extractText(searchRes))
		}
		var searchOut SearchItemsOutput
		raw, _ = json.Marshal(searchRes.StructuredContent)
		if err := json.Unmarshal(raw, &searchOut); err != nil {
			t.Fatalf("unmarshal search_items failed: %v", err)
		}
		if searchOut.LibraryType != "user" || searchOut.GroupID != 0 || len(searchOut.Items) != 1 || searchOut.Items[0].Key != "USERIT01" {
			t.Fatalf("unexpected user items output: %+v", searchOut)
		}
	})

	t.Run("cloud user library uses /users/<userId> and checks permissions", func(t *testing.T) {
		var allowRead, allowWrite bool
		var hitUserZero, hitUser42 bool

		mux := http.NewServeMux()
		mux.HandleFunc("/keys/current", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]any{
				"userID":   42,
				"username": "clouduser",
				"access": map[string]any{
					"user": map[string]any{
						"library": allowRead,
						"write":   allowWrite,
					},
				},
			})
		})
		mux.HandleFunc("/users/42/groups", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, []model.Group{{Id: 123, Version: 1, Data: model.GroupData{Name: "Cloud Group"}}})
		})
		mux.HandleFunc("/users/0/", func(w http.ResponseWriter, _ *http.Request) {
			hitUserZero = true
			http.Error(w, "cloud must never call /users/0", http.StatusBadRequest)
		})
		mux.HandleFunc("/users/42/collections", func(w http.ResponseWriter, _ *http.Request) {
			hitUser42 = true
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Total-Results", "1")
			w.Header().Set("Last-Modified-Version", "9")
			_ = json.MarshalWrite(w, []model.Collection{{
				Key:     "CLOUDC01",
				Version: 9,
				Library: model.Library{Type: "user", Id: 42, Name: "Cloud Library"},
				Data: model.CollectionData{
					Key:              "CLOUDC01",
					Name:             "Cloud Personal",
					Relations:        model.RelationList{},
					ParentCollection: "",
				},
			}})
		})
		mux.HandleFunc("/groups/123/items", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Total-Results", "0")
			w.Header().Set("Last-Modified-Version", "1")
			_ = json.MarshalWrite(w, []model.Item{})
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)

		// Case 1: Cloud key WITHOUT user library permission. Groups still work.
		allowRead, allowWrite = false, false
		noPermSession := connectSession(t, srv.URL, "cloud-key", false)

		groupsRes, err := noPermSession.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_groups"})
		if err != nil || groupsRes.IsError {
			t.Fatalf("cloud list_groups failed: err=%v text=%s", err, extractText(groupsRes))
		}
		var groupsOut ListGroupsOutput
		raw, _ := json.Marshal(groupsRes.StructuredContent)
		if err := json.Unmarshal(raw, &groupsOut); err != nil {
			t.Fatalf("unmarshal cloud list_groups failed: %v", err)
		}
		if groupsOut.UserLibrary == nil || groupsOut.UserLibrary.IsLocal || groupsOut.UserLibrary.UserID != 42 || groupsOut.UserLibrary.Readable || groupsOut.UserLibrary.Writable {
			t.Fatalf("unexpected cloud no-perm userLibrary info: %+v", groupsOut.UserLibrary)
		}
		deniedRes, err := noPermSession.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "list_collections",
			Arguments: map[string]any{"libraryType": "user"},
		})
		if err != nil || !deniedRes.IsError || !strings.Contains(extractText(deniedRes), "missing user library read permission") {
			t.Fatalf("expected missing read permission error, got err=%v isError=%v text=%s", err, deniedRes != nil && deniedRes.IsError, extractText(deniedRes))
		}
		groupSearchRes, err := noPermSession.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "search_items",
			Arguments: map[string]any{"groupId": 123},
		})
		if err != nil || groupSearchRes.IsError {
			t.Fatalf("cloud group search_items should still work: err=%v text=%s", err, extractText(groupSearchRes))
		}

		// Case 2: Cloud key WITH user library read permission, NO write permission.
		allowRead, allowWrite = true, false
		readOnlyCloudSession := connectSession(t, srv.URL, "cloud-key", false)

		collRes, err := readOnlyCloudSession.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "list_collections",
			Arguments: map[string]any{"libraryType": "user"},
		})
		if err != nil || collRes.IsError {
			t.Fatalf("cloud list_collections(user) failed: err=%v text=%s", err, extractText(collRes))
		}
		if !hitUser42 {
			t.Fatalf("expected cloud request to hit /users/42/collections")
		}
		if hitUserZero {
			t.Fatalf("cloud request must never hit /users/0/")
		}
		writeDeniedRes, err := readOnlyCloudSession.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "create_item",
			Arguments: map[string]any{"libraryType": "user", "itemType": "book", "title": "Nope"},
		})
		if err != nil || !writeDeniedRes.IsError || !strings.Contains(extractText(writeDeniedRes), "missing user library write permission") {
			t.Fatalf("expected missing write permission error, got err=%v isError=%v text=%s", err, writeDeniedRes != nil && writeDeniedRes.IsError, extractText(writeDeniedRes))
		}
	})
}

func TestResolveConfig(t *testing.T) {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		want := filepath.Join(home, ".zoteromcp", "zoteromcp.toml")
		if got := defaultConfigPath(); got != want {
			t.Fatalf("defaultConfigPath() = %q, want %q", got, want)
		}
	}

	tmpDir := t.TempDir()
	defaultPath := filepath.Join(tmpDir, "default.toml")
	explicitPath := filepath.Join(tmpDir, "explicit.toml")

	// Fallback to built-in defaults when default file is missing.
	cfg, used, err := resolveConfig("", defaultPath)
	if err != nil {
		t.Fatalf("unexpected error for missing default config: %v", err)
	}
	if used != "" {
		t.Fatalf("expected empty usedCfgFile on fallback, got %q", used)
	}
	if cfg != defaultConfig() {
		t.Fatalf("expected defaultConfig() on fallback, got %+v", cfg)
	}

	// Load default file when present.
	if err := os.WriteFile(defaultPath, []byte("transport = \"stdio\"\nread_only = false\n"), 0600); err != nil {
		t.Fatalf("write default config failed: %v", err)
	}
	cfg, used, err = resolveConfig("", defaultPath)
	if err != nil {
		t.Fatalf("unexpected error loading default config: %v", err)
	}
	if used != defaultPath {
		t.Fatalf("expected usedCfgFile=%q, got %q", defaultPath, used)
	}
	if cfg.Transport != "stdio" || cfg.ReadOnly {
		t.Fatalf("unexpected default file config: %+v", cfg)
	}

	// Explicit path overrides default path.
	if err := os.WriteFile(explicitPath, []byte("listen = \"127.0.0.1:9090\"\n"), 0600); err != nil {
		t.Fatalf("write explicit config failed: %v", err)
	}
	cfg, used, err = resolveConfig(explicitPath, defaultPath)
	if err != nil {
		t.Fatalf("unexpected error loading explicit config: %v", err)
	}
	if used != explicitPath {
		t.Fatalf("expected usedCfgFile=%q, got %q", explicitPath, used)
	}
	if cfg.Listen != "127.0.0.1:9090" || !cfg.ReadOnly {
		t.Fatalf("unexpected explicit file config: %+v", cfg)
	}

	// Missing explicit path must still fail.
	if _, _, err := resolveConfig(filepath.Join(tmpDir, "missing.toml"), defaultPath); err == nil {
		t.Fatalf("expected error for missing explicit config")
	}
}
