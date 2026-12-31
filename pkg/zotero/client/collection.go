package client

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/je4/zsync/v2/pkg/zotero/model"
)

// GetCollectionVersions fetches a map of collection keys to versions modified
// after sinceVersion for the given group, along with the library's
// Last-Modified-Version header.
func (c *Client) GetCollectionVersions(ctx context.Context, groupId int64, sinceVersion int64) (map[string]int64, int64, error) {
	endpoint := fmt.Sprintf("%s/collections", c.libraryPrefix(groupId))
	q := url.Values{}
	q.Set("since", strconv.FormatInt(sinceVersion, 10))
	q.Set("format", "versions")
	return fetchPaginatedMap[string, int64](ctx, c, endpoint, 500, q)
}

// GetCollectionsByKey fetches up to 50 collections by key from the specified
// group, validating that each returned object belongs to that group. It returns
// the collections and the Last-Modified-Version header.
func (c *Client) GetCollectionsByKey(ctx context.Context, groupId int64, objectKeys []string) ([]model.Collection, int64, error) {
	if len(objectKeys) == 0 {
		return []model.Collection{}, 0, errors.New("no objectKeys")
	}
	if len(objectKeys) > 50 {
		return nil, 0, errors.New("too many objectKeys (max. 50)")
	}

	endpoint := fmt.Sprintf("%s/collections", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	q := url.Values{}
	q.Set("collectionKey", strings.Join(objectKeys, ","))

	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
		query:   q,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("cannot get collections from %s: %w", endpoint, err)
	}
	collections := []model.Collection{}
	if err := json.Unmarshal(resp.body, &collections); err != nil {
		return nil, 0, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	limv := resp.header.Get("Last-Modified-Version")
	lastModifiedVersion, err := strconv.ParseInt(limv, 10, 64)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot convert 'Last-Modified-Version' - %v: %w", limv, err)
	}

	c.CheckBackoff(resp.header)
	result := []model.Collection{}
	for _, coll := range collections {
		if groupId > 0 {
			if strings.ToLower(coll.Library.Type) != "group" {
				return nil, 0, fmt.Errorf("unknown library type %v for collection %v", coll.Library.Type, coll.Key)
			}
			if coll.Library.Id != groupId {
				return nil, 0, fmt.Errorf("wrong library id %v for collection %v - current Group is %v", coll.Library.Id, coll.Key, groupId)
			}
		} else {
			if strings.ToLower(coll.Library.Type) != "user" {
				return nil, 0, fmt.Errorf("unexpected library type %v for user collection %v", coll.Library.Type, coll.Key)
			}
			if c.CurrentKey != nil && c.CurrentKey.UserId != 0 && coll.Library.Id != c.CurrentKey.UserId {
				return nil, 0, fmt.Errorf("wrong user library id %v for collection %v - current user is %v", coll.Library.Id, coll.Key, c.CurrentKey.UserId)
			}
		}
		result = append(result, coll)
	}
	return result, lastModifiedVersion, nil
}

// GetCollectionByKey retrieves a single collection by key. It returns (nil, nil)
// when the server responds with HTTP 404.
func (c *Client) GetCollectionByKey(ctx context.Context, groupId int64, key string) (*model.Collection, error) {
	endpoint := fmt.Sprintf("%s/collections/%v", c.libraryPrefix(groupId), key)
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get collection %s from %s: %w", key, endpoint, err)
	}
	if resp.status == http.StatusNotFound {
		return nil, nil
	}
	coll := &model.Collection{}
	if err := json.Unmarshal(resp.body, coll); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	c.CheckBackoff(resp.header)
	return coll, nil
}

// GetCollectionsQuery queries group collections with arbitrary Zotero API query
// parameters and returns both the decoded slice and the raw HTTP response.
func (c *Client) GetCollectionsQuery(ctx context.Context, groupId int64, queryParams map[string]string) ([]model.Collection, *http.Response, error) {
	endpoint := fmt.Sprintf("%s/collections", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	q := url.Values{}
	for k, v := range queryParams {
		q.Set(k, v)
	}
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
		query:   q,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("cannot get collections from %s: %w", endpoint, err)
	}
	c.CheckBackoff(resp.header)
	collections := []model.Collection{}
	if err := json.Unmarshal(resp.body, &collections); err != nil {
		return nil, resp.raw, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	return collections, resp.raw, nil
}

// CreateCollections creates one or more collections in the group via POST
// /groups/<groupId>/collections and returns Zotero's batch result map.
func (c *Client) CreateCollections(ctx context.Context, groupId int64, collections []model.CollectionData) (*model.ItemCollectionCreateResult, error) {
	endpoint := fmt.Sprintf("%s/collections", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequestWithRetry(ctx, http.MethodPost, endpoint, requestOptions{
		headers:  headers,
		jsonBody: collections,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot post collections to %s: %w", endpoint, err)
	}
	c.CheckBackoff(resp.header)
	if resp.status >= 400 {
		return nil, fmt.Errorf("create collections failed with status %d: %s", resp.status, string(resp.body))
	}

	result := &model.ItemCollectionCreateResult{}
	if err := json.Unmarshal(resp.body, result); err != nil {
		return nil, fmt.Errorf("cannot unmarshal create collections result: %s: %w", string(resp.body), err)
	}
	return result, nil
}

// UpdateCollection creates or updates a single collection using the
// If-Unmodified-Since-Version precondition header when lastModifiedVersion is
// positive. On HTTP 412 it refreshes the version from the response and retries.
// It returns the resulting Zotero collection key.
func (c *Client) UpdateCollection(ctx context.Context, groupId int64, collection *model.CollectionData, lastModifiedVersion *int64) (string, error) {
	endpoint := fmt.Sprintf("%s/collections", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", endpoint)
	}
	sendData := *collection
	if sendData.Version == 0 {
		sendData.Key = ""
	}
	collections := []model.CollectionData{sendData}
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	if lastModifiedVersion != nil && *lastModifiedVersion > 0 {
		headers.Set("If-Unmodified-Since-Version", fmt.Sprintf("%v", *lastModifiedVersion))
	}

	var resp *apiResponse
	var err error
	for {
		resp, err = c.doRequest(ctx, http.MethodPost, endpoint, requestOptions{
			headers:  headers,
			jsonBody: collections,
		})
		if err != nil {
			return "", fmt.Errorf("update collection %v with %s: %w", collection.Key, endpoint, err)
		}
		if resp.status == http.StatusPreconditionFailed && lastModifiedVersion != nil {
			if lmv, lErr := strconv.ParseInt(resp.header.Get("Last-Modified-Version"), 10, 64); lErr == nil && lmv > 0 {
				*lastModifiedVersion = lmv
				headers.Set("If-Unmodified-Since-Version", fmt.Sprintf("%v", *lastModifiedVersion))
				continue
			}
		}
		if !c.CheckRetry(resp.header) {
			break
		}
	}
	c.CheckBackoff(resp.header)
	if resp.status >= 400 {
		return "", fmt.Errorf("update collection failed with status %d: %s", resp.status, string(resp.body))
	}

	result := &model.ItemCollectionCreateResult{}
	if err := json.Unmarshal(resp.body, result); err != nil {
		return "", fmt.Errorf("cannot unmarshal result %s: %w", string(resp.body), err)
	}
	if lastModifiedVersion != nil {
		if h, err := strconv.ParseInt(resp.header.Get("Last-Modified-Version"), 10, 64); err == nil && h > *lastModifiedVersion {
			*lastModifiedVersion = h
		}
	}
	successKey, err := result.CheckSuccess(0)
	if err != nil {
		return "", fmt.Errorf("could not update collection #%v.%v: %w", groupId, collection.Key, err)
	}
	return successKey, nil
}

// DeleteCollection deletes a collection from the group using
// If-Unmodified-Since-Version when lastModifiedVersion is positive.
func (c *Client) DeleteCollection(ctx context.Context, groupId int64, collectionKey string, lastModifiedVersion int64) error {
	endpoint := fmt.Sprintf("%s/collections/%v", c.libraryPrefix(groupId), collectionKey)
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: DELETE %s", endpoint)
	}
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	if lastModifiedVersion > 0 {
		headers.Set("If-Unmodified-Since-Version", fmt.Sprintf("%v", lastModifiedVersion))
	}

	resp, err := c.doRequestWithRetry(ctx, http.MethodDelete, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return fmt.Errorf("delete collection %v with %s: %w", collectionKey, endpoint, err)
	}
	c.CheckBackoff(resp.header)
	switch resp.status {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusConflict:
		return fmt.Errorf("delete: Conflict: the target library #%v is locked", groupId)
	case http.StatusPreconditionFailed:
		return fmt.Errorf("delete: Precondition failed: The item #%v.%v has changed since retrieval", groupId, collectionKey)
	case http.StatusPreconditionRequired:
		return errors.New("delete: Precondition required: If-Unmodified-Since-Version was not provided.")
	default:
		return fmt.Errorf("delete collection failed with status code %d", resp.status)
	}
}
