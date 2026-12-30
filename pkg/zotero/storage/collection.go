package storage

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/je4/zsync/v2/pkg/zotero/model"
)

func (s *Storage) collectionFromRow(groupId int64, row pgx.Row) (*model.Collection, error) {
	coll := model.Collection{}
	var datastr sql.NullString
	var metastr sql.NullString
	var sync string
	var gitlab sql.NullTime
	if err := row.Scan(&coll.Key, &coll.Version, &datastr, &metastr, &coll.Deleted, &sync, &gitlab); err != nil {
		if IsEmptyResult(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot scan row: %w", err)
	}
	if gitlab.Valid {
		coll.Gitlab = &gitlab.Time
	}
	coll.Status = model.SyncStatusId[sync]
	if datastr.Valid {
		if err := json.Unmarshal([]byte(datastr.String), &coll.Data); err != nil {
			return nil, fmt.Errorf("cannot unmarshal data %s: %w", datastr.String, err)
		}
	} else {
		if coll.Deleted || coll.Status == model.SyncStatus_Incomplete {
			return nil, nil
		}
		return nil, fmt.Errorf("collection has no data %v.%v", groupId, coll.Key)
	}
	if metastr.Valid {
		if err := json.Unmarshal([]byte(metastr.String), &coll.Meta); err != nil {
			return nil, fmt.Errorf("cannot unmarshal meta %s: %w", metastr.String, err)
		}
	}
	if coll.Data.Name == "" {
		coll.Data.Name = coll.Key
	}
	coll.Library.Id = groupId
	coll.Library.Type = "group"

	return &coll, nil
}

// CreateCollection inserts a new local collection marked with sync status "new",
// generates a Zotero key when empty, and refreshes collection_name_hier.
func (s *Storage) CreateCollection(ctx context.Context, groupId int64, collectionData *model.CollectionData) (*model.Collection, error) {
	if collectionData.Key == "" {
		collectionData.Key = model.CreateKey()
	}
	coll := &model.Collection{
		Key:     collectionData.Key,
		Version: 0,
		Library: model.Library{
			Id:   groupId,
			Type: "group",
		},
		Meta: model.CollectionMeta{},
		Data: *collectionData,
	}
	jsonstr, err := json.Marshal(collectionData)
	if err != nil {
		return nil, fmt.Errorf("cannot marshal collection data %v: %w", collectionData, err)
	}
	params := pgx.NamedArgs{
		"key":     coll.Key,
		"version": 0,
		"library": coll.Library.Id,
		"sync":    "new",
		"data":    string(jsonstr),
	}
	_, err = s.db.Exec(ctx, SQLInsertCollection, params)
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLInsertCollection, params, err)
	}
	if err := s.RefreshCollectionNameHier(ctx); err != nil {
		return nil, err
	}

	return coll, nil
}

// RefreshCollectionNameHier refreshes the collection_name_hier materialized view.
func (s *Storage) RefreshCollectionNameHier(ctx context.Context) error {
	if s.Logger != nil {
		s.Logger.Info().Msgf("refreshing materialized view collection_name_hier")
	}
	if _, err := s.db.Exec(ctx, SQLRefreshCollectionNameHier); err != nil {
		return fmt.Errorf("cannot refresh materialized view collection_name_hier - %v: %w", SQLRefreshCollectionNameHier, err)
	}
	return nil
}

// CreateEmptyCollection inserts an incomplete placeholder row for a collection
// discovered during two-phase synchronization.
func (s *Storage) CreateEmptyCollection(ctx context.Context, groupId int64, collectionId string) error {
	params := pgx.NamedArgs{
		"key":     collectionId,
		"library": groupId,
		"sync":    model.SyncStatusString[model.SyncStatus_Incomplete],
	}
	_, err := s.db.Exec(ctx, SQLInsertEmptyCollection, params)
	if err != nil {
		return fmt.Errorf("cannot execute %s: %v: %w", SQLInsertEmptyCollection, params, err)
	}
	return nil
}

// GetCollectionVersion returns the stored version and sync status for a
// collection. If no row exists, it inserts an incomplete placeholder and returns
// (0, SyncStatus_Incomplete, nil).
func (s *Storage) GetCollectionVersion(ctx context.Context, groupId int64, collectionId string) (int64, model.SyncStatus, error) {
	params := pgx.NamedArgs{
		"library": groupId,
		"key":     collectionId,
	}
	var version int64
	var sync string
	var status model.SyncStatus
	err := s.db.QueryRow(ctx, SQLGetCollectionVersion, params).Scan(&version, &sync)
	switch {
	case IsEmptyResult(err):
		if err := s.CreateEmptyCollection(ctx, groupId, collectionId); err != nil {
			return 0, model.SyncStatus_Incomplete, fmt.Errorf("cannot create new collection: %w", err)
		}
		version = 0
		status = model.SyncStatus_Incomplete
	case err != nil:
		return 0, model.SyncStatus_Incomplete, fmt.Errorf("cannot execute %s: %v: %w", SQLGetCollectionVersion, params, err)
	case err == nil:
		status = model.SyncStatusId[sync]
	}
	return version, status, nil
}

// GetCollectionsByKey fetches all collections matching the provided keys in groupId.
func (s *Storage) GetCollectionsByKey(ctx context.Context, groupId int64, objectKeys []string) ([]model.Collection, error) {
	if len(objectKeys) == 0 {
		return []model.Collection{}, nil
	}
	params := pgx.NamedArgs{
		"library": groupId,
		"keys":    objectKeys,
	}
	rows, err := s.db.Query(ctx, SQLGetCollections, params)
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetCollections, params, err)
	}
	defer rows.Close()

	result := []model.Collection{}
	for rows.Next() {
		coll, err := s.collectionFromRow(groupId, rows)
		if err != nil {
			return nil, fmt.Errorf("cannot scan row: %w", err)
		}
		if coll == nil {
			continue
		}
		result = append(result, *coll)
	}
	return result, nil
}

// GetCollectionVersions returns a map of collection keys to versions newer than
// sinceVersion along with the highest observed version.
func (s *Storage) GetCollectionVersions(ctx context.Context, groupId int64, sinceVersion int64) (map[string]int64, int64, error) {
	params := pgx.NamedArgs{
		"library":      groupId,
		"sinceVersion": sinceVersion,
	}
	rows, err := s.db.Query(ctx, SQLGetCollectionVersions, params)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot execute %s: %v: %w", SQLGetCollectionVersions, params, err)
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

// GetCollectionByKey retrieves a single collection by group ID and key.
// It returns (nil, nil) when no row exists or the row is incomplete/deleted without data.
func (s *Storage) GetCollectionByKey(ctx context.Context, groupId int64, key string) (*model.Collection, error) {
	params := pgx.NamedArgs{
		"library": groupId,
		"key":     key,
	}
	coll, err := s.collectionFromRow(groupId, s.db.QueryRow(ctx, SQLGetCollectionByKey, params))
	if err != nil {
		return nil, fmt.Errorf("cannot get collection: %v - %v: %w", SQLGetCollectionByKey, params, err)
	}

	return coll, nil
}

// GetCollectionByName resolves a collection by name and optional parent key
// using the collection_name_hier materialized view.
func (s *Storage) GetCollectionByName(ctx context.Context, groupId int64, name string, parentKey string) (*model.Collection, error) {
	var sqlstr string
	params := pgx.NamedArgs{
		"library": groupId,
		"name":    name,
	}
	if parentKey != "" {
		sqlstr = SQLGetCollectionByName
		params["parent"] = parentKey
	} else {
		sqlstr = SQLGetCollectionByNameTop
	}
	coll, err := s.collectionFromRow(groupId, s.db.QueryRow(ctx, sqlstr, params))
	if err != nil {
		return nil, fmt.Errorf("cannot get collection: %v - %v: %w", sqlstr, params, err)
	}

	return coll, nil
}

// UpdateCollection persists a collection's version, sync status, JSON data,
// metadata, and deletion flag.
func (s *Storage) UpdateCollection(ctx context.Context, groupId int64, collection *model.Collection) error {
	if s.Logger != nil {
		s.Logger.Info().Msgf("Updating Collection [#%s]", collection.Key)
	}
	data, err := json.Marshal(collection.Data)
	if err != nil {
		return fmt.Errorf("cannot marshal data %v: %w", collection.Data, err)
	}
	meta, err := json.Marshal(collection.Meta)
	if err != nil {
		return fmt.Errorf("cannot marshal meta %v: %w", collection.Meta, err)
	}
	params := pgx.NamedArgs{
		"version": collection.Version,
		"sync":    model.SyncStatusString[collection.Status],
		"data":    data,
		"meta":    meta,
		"deleted": collection.Deleted,
		"library": groupId,
		"key":     collection.Key,
	}
	_, err = s.db.Exec(ctx, SQLUpdateCollection, params)
	if err != nil {
		return fmt.Errorf("cannot execute %s: %v: %w", SQLUpdateCollection, params, err)
	}
	return nil
}

// DeleteCollection soft-deletes a collection and marks it as modified so the
// deletion can be synchronized upstream.
func (s *Storage) DeleteCollection(ctx context.Context, groupId int64, key string) error {
	params := pgx.NamedArgs{
		"sync":    model.SyncStatusString[model.SyncStatus_Modified],
		"library": groupId,
		"key":     key,
	}
	if _, err := s.db.Exec(ctx, SQLDeleteCollection, params); err != nil {
		return fmt.Errorf("error executing %s: %v: %w", SQLDeleteCollection, params, err)
	}
	return nil
}

// DeleteCollections marks all given collections as deleted in a single statement.
// It returns the number of affected rows.
func (s *Storage) DeleteCollections(ctx context.Context, groupId int64, keys []string) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	params := pgx.NamedArgs{
		"sync":    model.SyncStatusString[model.SyncStatus_Modified],
		"library": groupId,
		"keys":    keys,
	}
	tag, err := s.db.Exec(ctx, SQLDeleteCollections, params)
	if err != nil {
		return 0, fmt.Errorf("error executing %s: %v: %w", SQLDeleteCollections, params, err)
	}
	return tag.RowsAffected(), nil
}

// IterateCollections invokes f for each non-deleted collection in groupId,
// optionally restricted to records modified after the given timestamp.
func (s *Storage) IterateCollections(ctx context.Context, groupId int64, after *time.Time, f func(coll *model.Collection) error) error {
	var sqlstr0, sqlstr string
	params := pgx.NamedArgs{
		"library": groupId,
	}
	if after != nil {
		sqlstr0 = SQLIterateCollectionsAfterCount
		sqlstr = SQLIterateCollectionsAfter
		params["after"] = after.Format("2006-01-02 15:04:05")
	} else {
		sqlstr0 = SQLIterateCollectionsCount
		sqlstr = SQLIterateCollections
	}
	return s.iterateCollections(ctx, groupId, sqlstr0, sqlstr, params, f)
}

// IterateCollectionsAll invokes f for every collection in groupId (including
// deleted rows), optionally restricted to records modified after the given timestamp.
func (s *Storage) IterateCollectionsAll(ctx context.Context, groupId int64, after *time.Time, f func(coll *model.Collection) error) error {
	var sqlstr0, sqlstr string
	params := pgx.NamedArgs{
		"library": groupId,
	}
	if after != nil {
		sqlstr0 = SQLIterateCollectionsAllAfterCount
		sqlstr = SQLIterateCollectionsAllAfter
		params["after"] = after.Format("2006-01-02 15:04:05")
	} else {
		sqlstr0 = SQLIterateCollectionsAllCount
		sqlstr = SQLIterateCollectionsAll
	}
	return s.iterateCollections(ctx, groupId, sqlstr0, sqlstr, params, f)
}

func (s *Storage) iterateCollections(ctx context.Context, groupId int64, countSql, sqlstr string, params pgx.NamedArgs, f func(coll *model.Collection) error) error {
	var num int64
	if err := s.db.QueryRow(ctx, countSql, params).Scan(&num); err != nil {
		return fmt.Errorf("cannot execute %s: %w", countSql, err)
	}
	if s.Logger != nil {
		s.Logger.Info().Msgf("%v collections found", num)
	}
	rows, err := s.db.Query(ctx, sqlstr, params)
	if err != nil {
		return fmt.Errorf("cannot execute %s: %w", sqlstr, err)
	}
	defer rows.Close()

	for rows.Next() {
		coll, err := s.collectionFromRow(groupId, rows)
		if err != nil {
			return fmt.Errorf("cannot get collection: %w", err)
		}
		if coll == nil {
			continue
		}
		if err := f(coll); err != nil {
			return fmt.Errorf("error in callback for %v: %w", coll.Key, err)
		}
	}
	return nil
}

// GetModifiedCollections returns all collections in groupId with sync status
// "new" or "modified" queued for upload to Zotero.
func (s *Storage) GetModifiedCollections(ctx context.Context, groupId int64) ([]*model.Collection, error) {
	params := pgx.NamedArgs{
		"library":      groupId,
		"syncNew":      "new",
		"syncModified": "modified",
	}
	rows, err := s.db.Query(ctx, SQLGetModifiedCollections, params)
	if err != nil {
		return nil, fmt.Errorf("cannot execute %s: %v: %w", SQLGetModifiedCollections, params, err)
	}
	defer rows.Close()

	colls := []*model.Collection{}
	for rows.Next() {
		coll, err := s.collectionFromRow(groupId, rows)
		if err != nil {
			return nil, fmt.Errorf("cannot scan row: %w", err)
		}
		if coll == nil {
			continue
		}
		colls = append(colls, coll)
	}
	return colls, nil
}

// UpdateCollectionsGitlabTimestamp advances the backup timestamp for collections
// in groupId, optionally filtered to rows backed up on or after gitlab.
func (s *Storage) UpdateCollectionsGitlabTimestamp(ctx context.Context, groupId int64, now time.Time, gitlab *time.Time) error {
	var sqlstr string
	params := pgx.NamedArgs{
		"now":     now.Format("2006-01-02 15:04:05"),
		"library": groupId,
	}
	if gitlab != nil {
		sqlstr = SQLUpdateCollectionsGitlabTimestampWithFilter
		params["gitlab"] = gitlab.Format("2006-01-02 15:04:05")
	} else {
		sqlstr = SQLUpdateCollectionsGitlabTimestamp
	}
	if _, err := s.db.Exec(ctx, sqlstr, params); err != nil {
		return fmt.Errorf("cannot execute %v - %v: %w", sqlstr, params, err)
	}
	return nil
}
