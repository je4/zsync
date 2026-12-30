package storage

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/je4/zsync/v2/pkg/zotero/model"
)

var errEmptyItem = errors.New("item has no data")

func (s *Storage) itemFromRow(groupId int64, row pgx.Row) (*model.Item, error) {
	item := &model.Item{}
	var datastr sql.NullString
	var metastr sql.NullString
	var sync string
	var md5str sql.NullString
	var gitlab sql.NullTime
	if err := row.Scan(&(item.Key), &(item.Version), &datastr, &metastr, &(item.Trashed), &(item.Deleted), &sync, &md5str, &gitlab); err != nil {
		if IsEmptyResult(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot scan row: %w", err)
	}
	if md5str.Valid {
		item.MD5 = md5str.String
	}
	if gitlab.Valid {
		item.Gitlab = &gitlab.Time
	}
	item.Status = model.SyncStatusId[sync]
	item.Library.Id = groupId
	item.Library.Type = "group"
	if datastr.Valid {
		if err := json.Unmarshal([]byte(datastr.String), &(item.Data)); err != nil {
			return nil, fmt.Errorf("cannot unmarshal data %s: %w", datastr.String, err)
		}
		if item.Data.Collections == nil {
			item.Data.Collections = []string{}
		}
	} else {
		if item.Deleted || item.Status == model.SyncStatus_Incomplete {
			return nil, nil
		}
		return nil, fmt.Errorf("item has no data %v.%v: %w", groupId, item.Key, errEmptyItem)
	}
	if metastr.Valid {
		if err := json.Unmarshal([]byte(metastr.String), &(item.Meta)); err != nil {
			return nil, fmt.Errorf("cannot unmarshal meta %s: %w", metastr.String, err)
		}
	} else {
		item.Meta = model.ItemMeta{
			CreatedByUser:  model.User{},
			CreatorSummary: "",
			ParsedDate:     "",
			NumChildren:    0,
		}
	}
	item.Data.ItemDataBase.Key = item.Key
	item.Data.ItemDataBase.Version = item.Version

	return item, nil
}

// CreateItem inserts a new local item marked with sync status "new" and generates
// a Zotero key when empty. If an item with the same oldId already exists, it
// updates that record and marks it "modified".
func (s *Storage) CreateItem(ctx context.Context, groupId int64, itemData *model.ItemGeneric, itemMeta *model.ItemMeta, oldId string) (*model.Item, error) {
	if itemData.Key == "" {
		itemData.Key = model.CreateKey()
	}
	if itemMeta == nil {
		itemMeta = &model.ItemMeta{}
	}
	item := &model.Item{
		Key:     itemData.Key,
		Version: 0,
		Library: model.Library{
			Id:   groupId,
			Type: "group",
		},
		Meta:   *itemMeta,
		Data:   *itemData,
		OldId:  oldId,
		Status: model.SyncStatus_New,
	}
	jsonstr, err := json.Marshal(itemData)
	if err != nil {
		return nil, fmt.Errorf("cannot marshal item data %v: %w", itemData, err)
	}
	oid := sql.NullString{
		String: oldId,
		Valid:  true,
	}
	if oldId == "" {
		oid.Valid = false
	}
	params := pgx.NamedArgs{
		"key":     item.Key,
		"version": 0,
		"library": item.Library.Id,
		"sync":    "new",
		"data":    string(jsonstr),
		"oldid":   oid,
	}
	_, err = s.db.Exec(ctx, SQLInsertItem, params)
	if IsUniqueViolation(err, "items_oldid_constraint") {
		item2, err := s.GetItemByOldid(ctx, groupId, oldId)
		if err != nil {
			return nil, fmt.Errorf("cannot load item %v: %w", oldId, err)
		}
		item.Key = item2.Key
		item.Data.Key = item.Key
		item.Version = item2.Version
		item.Status = model.SyncStatus_Modified
		err = s.UpdateItem(ctx, groupId, item)
		if err != nil {
			return nil, fmt.Errorf("cannot update item %v: %w", oldId, err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLInsertItem, params, err)
	}

	return item, nil
}

// CreateEmptyItem inserts an incomplete placeholder row for an item discovered
// during two-phase synchronization.
func (s *Storage) CreateEmptyItem(ctx context.Context, groupId int64, itemId string, oldId string) error {
	oid := sql.NullString{
		String: oldId,
		Valid:  true,
	}
	if oldId == "" {
		oid.Valid = false
	}
	params := pgx.NamedArgs{
		"key":     itemId,
		"library": groupId,
		"sync":    "incomplete",
		"oldid":   oid,
	}
	_, err := s.db.Exec(ctx, SQLInsertEmptyItem, params)
	if err != nil {
		return fmt.Errorf("cannot execute %s: %v: %w", SQLInsertEmptyItem, params, err)
	}
	return nil
}

// GetItemVersion returns the stored version and sync status for an item.
// If no row exists, it inserts an incomplete placeholder and returns
// (0, SyncStatus_Incomplete, nil).
func (s *Storage) GetItemVersion(ctx context.Context, groupId int64, itemId string, oldId string) (int64, model.SyncStatus, error) {
	params := pgx.NamedArgs{
		"library": groupId,
		"key":     itemId,
	}
	var version int64
	var syncstr string
	var sync model.SyncStatus
	err := s.db.QueryRow(ctx, SQLGetItemVersion, params).Scan(&version, &syncstr)
	switch {
	case IsEmptyResult(err):
		if err := s.CreateEmptyItem(ctx, groupId, itemId, oldId); err != nil {
			return 0, model.SyncStatus_Incomplete, fmt.Errorf("cannot create new item: %w", err)
		}
		version = 0
		sync = model.SyncStatus_Incomplete
	case err != nil:
		return 0, model.SyncStatus_Incomplete, fmt.Errorf("cannot execute %s: %v: %w", SQLGetItemVersion, params, err)
	case err == nil:
		sync = model.SyncStatusId[syncstr]
	}
	return version, sync, nil
}

// GetItemsByKey fetches all items matching the provided keys in groupId,
// skipping incomplete/empty rows.
func (s *Storage) GetItemsByKey(ctx context.Context, groupId int64, objectKeys []string) ([]model.Item, error) {
	if len(objectKeys) == 0 {
		return []model.Item{}, nil
	}
	params := pgx.NamedArgs{
		"library": groupId,
		"keys":    objectKeys,
	}
	rows, err := s.db.Query(ctx, SQLGetItems, params)
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetItems, params, err)
	}
	defer rows.Close()

	result := []model.Item{}
	counter := 0
	for rows.Next() {
		counter++
		item, err := s.itemFromRow(groupId, rows)
		if err != nil {
			if errors.Is(err, errEmptyItem) {
				if s.Logger != nil {
					s.Logger.Warn().Err(err).Msgf("item #%v is empty. skipping", counter)
				}
				continue
			}
			return nil, fmt.Errorf("cannot scan row: %w", err)
		}
		if item == nil {
			continue
		}
		result = append(result, *item)
	}
	return result, nil
}

// GetItemVersions returns a map of item keys to versions newer than
// sinceVersion filtered by trashed state, plus the highest observed version.
func (s *Storage) GetItemVersions(ctx context.Context, groupId int64, sinceVersion int64, trashed bool) (map[string]int64, int64, error) {
	params := pgx.NamedArgs{
		"library":      groupId,
		"sinceVersion": sinceVersion,
		"trashed":      trashed,
	}
	rows, err := s.db.Query(ctx, SQLGetItemVersions, params)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot execute %s: %v: %w", SQLGetItemVersions, params, err)
	}
	defer rows.Close()

	objects := map[string]int64{}
	var lastModifiedVersion int64 = sinceVersion
	for rows.Next() {
		var key string
		var version int64
		if err := rows.Scan(&key, &version); err != nil {
			return nil, 0, fmt.Errorf("cannot scan row: %w", err)
		}
		objects[key] = version
		if version > lastModifiedVersion {
			lastModifiedVersion = version
		}
	}
	return objects, lastModifiedVersion, nil
}

// GetItemByKey retrieves a single item by group ID and Zotero key.
func (s *Storage) GetItemByKey(ctx context.Context, groupId int64, key string) (*model.Item, error) {
	params := pgx.NamedArgs{
		"library": groupId,
		"key":     key,
	}
	item, err := s.itemFromRow(groupId, s.db.QueryRow(ctx, SQLGetItemByKey, params))
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetItemByKey, params, err)
	}

	return item, nil
}

// GetItemByOldid retrieves a single item by group ID and external legacy ID (oldId).
func (s *Storage) GetItemByOldid(ctx context.Context, groupId int64, oldid string) (*model.Item, error) {
	params := pgx.NamedArgs{
		"library": groupId,
		"oldid":   oldid,
	}
	item, err := s.itemFromRow(groupId, s.db.QueryRow(ctx, SQLGetItemByOldid, params))
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetItemByOldid, params, err)
	}

	return item, nil
}

// UpdateItem persists an item's JSON data, metadata, trashed/deleted flags,
// sync status, and MD5 checksum. When item.Version is 0, the existing stored
// version column is preserved.
func (s *Storage) UpdateItem(ctx context.Context, groupId int64, item *model.Item) error {
	if s.Logger != nil {
		s.Logger.Info().Msgf("updating item [#%s]", item.Key)
	}
	var md5val sql.NullString
	if item.MD5 == "" {
		if item.Data.ItemType == "attachment" {
			md5val.String = item.Data.MD5
			md5val.Valid = true
		}
	} else {
		md5val.String = item.MD5
		md5val.Valid = true
	}
	md5val.Valid = md5val.String != ""

	data, err := json.Marshal(item.Data)
	if err != nil {
		return fmt.Errorf("cannot marshal data %v: %w", item.Data, err)
	}
	meta, err := json.Marshal(item.Meta)
	if err != nil {
		return fmt.Errorf("cannot marshal meta %v: %w", item.Meta, err)
	}
	var sqlstr string
	params := pgx.NamedArgs{
		"data":    string(data),
		"meta":    string(meta),
		"trashed": item.Trashed,
		"deleted": item.Deleted,
		"sync":    model.SyncStatusString[item.Status],
		"md5":     md5val,
		"library": groupId,
		"key":     item.Key,
	}
	if item.Version > 0 {
		sqlstr = SQLUpdateItem
		params["version"] = item.Version
	} else {
		sqlstr = SQLUpdateItemVersion0
	}
	_, err = s.db.Exec(ctx, sqlstr, params)
	if err != nil {
		return fmt.Errorf("cannot execute %s: %v: %w", sqlstr, params, err)
	}
	return nil
}

// DeleteItem soft-deletes a single item and marks it as modified for upstream sync.
func (s *Storage) DeleteItem(ctx context.Context, groupId int64, key string) error {
	params := pgx.NamedArgs{
		"sync":    model.SyncStatusString[model.SyncStatus_Modified],
		"key":     key,
		"library": groupId,
	}
	if _, err := s.db.Exec(ctx, SQLDeleteItem, params); err != nil {
		return fmt.Errorf("error executing %s: %v: %w", SQLDeleteItem, params, err)
	}
	return nil
}

// DeleteItems marks all given items as deleted in a single statement.
// It returns the number of affected rows.
func (s *Storage) DeleteItems(ctx context.Context, groupId int64, keys []string) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	params := pgx.NamedArgs{
		"sync":    model.SyncStatusString[model.SyncStatus_Modified],
		"keys":    keys,
		"library": groupId,
	}
	tag, err := s.db.Exec(ctx, SQLDeleteItems, params)
	if err != nil {
		return 0, fmt.Errorf("error executing %s: %v: %w", SQLDeleteItems, params, err)
	}
	return tag.RowsAffected(), nil
}

// GetChildren returns all non-trashed, non-deleted child items (e.g., notes or
// attachments) belonging to parent key using the item_type_hier table/view.
func (s *Storage) GetChildren(ctx context.Context, groupId int64, key string) ([]model.Item, error) {
	if s.Logger != nil {
		s.Logger.Info().Msgf("get children of item [#%s]", key)
	}
	params := pgx.NamedArgs{
		"library": groupId,
		"parent":  key,
	}
	rows, err := s.db.Query(ctx, SQLGetChildren, params)
	if err != nil {
		if IsEmptyResult(err) {
			return []model.Item{}, nil
		}
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetChildren, params, err)
	}
	defer rows.Close()
	items := []model.Item{}
	for rows.Next() {
		i, err := s.itemFromRow(groupId, rows)
		if err != nil {
			return nil, fmt.Errorf("cannot scan result row: %w", err)
		}
		if i == nil {
			continue
		}
		items = append(items, *i)
	}

	return items, nil
}

// DeleteItemRecursive soft-deletes all descendant items of key before
// soft-deleting key itself.
func (s *Storage) DeleteItemRecursive(ctx context.Context, groupId int64, key string) error {
	if s.Logger != nil {
		s.Logger.Info().Msgf("recursively deleting item [#%s]", key)
	}
	children, err := s.GetChildren(ctx, groupId, key)
	if err != nil {
		return fmt.Errorf("cannot get children of #%v: %w", key, err)
	}
	for _, c := range children {
		if err := s.DeleteItemRecursive(ctx, groupId, c.Key); err != nil {
			return fmt.Errorf("cannot delete child #%v of #%v: %w", c.Key, key, err)
		}
	}
	return s.DeleteItem(ctx, groupId, key)
}

// IterateItems invokes f for each non-deleted item in groupId, optionally
// filtered to records modified after the given timestamp.
func (s *Storage) IterateItems(ctx context.Context, groupId int64, after *time.Time, f func(item *model.Item) error) error {
	var sqlstr0, sqlstr string
	params := pgx.NamedArgs{
		"library": groupId,
	}
	if after != nil {
		sqlstr0 = SQLIterateItemsAfterCount
		sqlstr = SQLIterateItemsAfter
		params["after"] = after.Format("2006-01-02 15:04:05")
	} else {
		sqlstr0 = SQLIterateItemsCount
		sqlstr = SQLIterateItems
	}
	return s.iterateItems(ctx, groupId, sqlstr0, sqlstr, params, f)
}

// IterateItemsAll invokes f for every item in groupId (including deleted rows),
// optionally filtered to records modified after the given timestamp.
func (s *Storage) IterateItemsAll(ctx context.Context, groupId int64, after *time.Time, f func(item *model.Item) error) error {
	var sqlstr0, sqlstr string
	params := pgx.NamedArgs{
		"library": groupId,
	}
	if after != nil {
		sqlstr0 = SQLIterateItemsAllAfterCount
		sqlstr = SQLIterateItemsAllAfter
		params["after"] = after.Format("2006-01-02 15:04:05")
	} else {
		sqlstr0 = SQLIterateItemsAllCount
		sqlstr = SQLIterateItemsAll
	}
	return s.iterateItems(ctx, groupId, sqlstr0, sqlstr, params, f)
}

func (s *Storage) iterateItems(ctx context.Context, groupId int64, countSql, sqlstr string, params pgx.NamedArgs, f func(item *model.Item) error) error {
	var num int64
	if err := s.db.QueryRow(ctx, countSql, params).Scan(&num); err != nil {
		return fmt.Errorf("cannot execute %s: %w", countSql, err)
	}
	if s.Logger != nil {
		s.Logger.Info().Msgf("%v items found", num)
	}
	rows, err := s.db.Query(ctx, sqlstr, params)
	if err != nil {
		return fmt.Errorf("cannot execute %s: %w", sqlstr, err)
	}
	defer rows.Close()

	for rows.Next() {
		item, err := s.itemFromRow(groupId, rows)
		if err != nil {
			return fmt.Errorf("cannot get item: %w", err)
		}
		if item == nil {
			continue
		}
		if err := f(item); err != nil {
			return fmt.Errorf("error in callback for %v: %w", item.Key, err)
		}
	}
	return nil
}

// GetModifiedItems returns all items in groupId with sync status "new" or
// "modified" queued for upload to Zotero.
func (s *Storage) GetModifiedItems(ctx context.Context, groupId int64) ([]*model.Item, error) {
	params := pgx.NamedArgs{
		"library":      groupId,
		"syncNew":      "new",
		"syncModified": "modified",
	}
	rows, err := s.db.Query(ctx, SQLGetModifiedItems, params)
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetModifiedItems, params, err)
	}
	defer rows.Close()

	items := []*model.Item{}
	for rows.Next() {
		item, err := s.itemFromRow(groupId, rows)
		if err != nil {
			return nil, fmt.Errorf("cannot scan row: %w", err)
		}
		if item == nil {
			continue
		}
		items = append(items, item)
	}
	return items, nil
}

// RefreshItemTypeHier invokes the PostgreSQL refresh_item_type_hier() function.
func (s *Storage) RefreshItemTypeHier(ctx context.Context) error {
	if s.Logger != nil {
		s.Logger.Info().Msgf("refreshing materialized view item_type_hier")
	}
	if _, err := s.db.Exec(ctx, SQLRefreshItemTypeHier); err != nil {
		return fmt.Errorf("cannot refresh materialized view item_type_hier - %v: %w", SQLRefreshItemTypeHier, err)
	}
	return nil
}

// UpdateItemsGitlabTimestamp advances the backup timestamp for items in groupId,
// optionally filtered to rows backed up on or after gitlab.
func (s *Storage) UpdateItemsGitlabTimestamp(ctx context.Context, groupId int64, now time.Time, gitlab *time.Time) error {
	var sqlstr string
	params := pgx.NamedArgs{
		"now":     now.Format("2006-01-02 15:04:05"),
		"library": groupId,
	}
	if gitlab != nil {
		sqlstr = SQLUpdateItemsGitlabTimestampWithFilter
		params["gitlab"] = gitlab.Format("2006-01-02 15:04:05")
	} else {
		sqlstr = SQLUpdateItemsGitlabTimestamp
	}
	if _, err := s.db.Exec(ctx, sqlstr, params); err != nil {
		return fmt.Errorf("cannot execute %v - %v: %w", sqlstr, params, err)
	}
	return nil
}
