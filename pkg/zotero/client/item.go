package client

import (
	"context"
	"crypto/md5"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/je4/zsync/v2/info"
	"github.com/je4/zsync/v2/pkg/zotero/model"
)

// GetItemVersions fetches a map of item keys to versions modified after
// sinceVersion. When trashed is true it queries /items/trash instead of /items.
func (c *Client) GetItemVersions(ctx context.Context, groupId int64, sinceVersion int64, trashed bool) (map[string]int64, int64, error) {
	var endpoint string
	if trashed {
		endpoint = fmt.Sprintf("%s/items/trash", c.libraryPrefix(groupId))
	} else {
		endpoint = fmt.Sprintf("%s/items", c.libraryPrefix(groupId))
	}

	q := url.Values{}
	q.Set("since", strconv.FormatInt(sinceVersion, 10))
	q.Set("format", "versions")
	return fetchPaginatedMap[string, int64](ctx, c, endpoint, 500, q)
}

// GetItemsByKey fetches up to 50 items by key from the group, including trashed
// items, and normalizes nil Collections slices to empty slices.
func (c *Client) GetItemsByKey(ctx context.Context, groupId int64, objectKeys []string) ([]model.Item, error) {
	if len(objectKeys) == 0 {
		return []model.Item{}, nil
	}
	if len(objectKeys) > 50 {
		return nil, errors.New("too many objectKeys (max. 50)")
	}

	endpoint := fmt.Sprintf("%s/items", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	q := url.Values{}
	q.Set("itemKey", strings.Join(objectKeys, ","))
	q.Set("includeTrashed", "1")
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
		query:   q,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get items from %s: %w", endpoint, err)
	}
	if c.Logger != nil {
		c.Logger.Debug().Msgf("status: #%v ", resp.status)
	}
	items := []model.Item{}
	if err := json.Unmarshal(resp.body, &items); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	c.CheckBackoff(resp.header)
	return normalizeItems(items), nil
}

// GetItemsTrashByKey fetches up to 50 trashed items by key from the group.
// A 404 response is treated as an empty result.
func (c *Client) GetItemsTrashByKey(ctx context.Context, groupId int64, objectKeys []string) ([]model.Item, error) {
	if len(objectKeys) == 0 {
		return []model.Item{}, nil
	}
	if len(objectKeys) > 50 {
		return nil, errors.New("too many objectKeys (max. 50)")
	}

	endpoint := fmt.Sprintf("%s/items/trash", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	q := url.Values{}
	q.Set("itemKey", strings.Join(objectKeys, ","))
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
		query:   q,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get items from %s: %w", endpoint, err)
	}
	if c.Logger != nil {
		c.Logger.Debug().Msgf("status: #%v ", resp.status)
	}
	if resp.status == http.StatusNotFound {
		return []model.Item{}, nil
	}
	if resp.status >= 400 {
		return nil, fmt.Errorf("failed to get items from %s with status %d: %s", endpoint, resp.status, string(resp.body))
	}
	items := []model.Item{}
	if err := json.Unmarshal(resp.body, &items); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	c.CheckBackoff(resp.header)
	return normalizeItems(items), nil
}

// GetItemByKey retrieves a single item by key. It returns (nil, nil) when the
// server responds with HTTP 404.
func (c *Client) GetItemByKey(ctx context.Context, groupId int64, key string) (*model.Item, error) {
	endpoint := fmt.Sprintf("%s/items/%v", c.libraryPrefix(groupId), key)
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get item %s from %s: %w", key, endpoint, err)
	}
	if resp.status == http.StatusNotFound {
		return nil, nil
	}
	item := &model.Item{}
	if err := json.Unmarshal(resp.body, item); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	c.CheckBackoff(resp.header)
	if item.Data.Collections == nil {
		item.Data.Collections = []string{}
	}
	return item, nil
}

// GetItemsQuery queries library items with arbitrary Zotero API query parameters
// and returns the normalized items together with the raw HTTP response.
func (c *Client) GetItemsQuery(ctx context.Context, groupId int64, queryParams map[string]string) ([]model.Item, *http.Response, error) {
	endpoint := fmt.Sprintf("%s/items", c.libraryPrefix(groupId))
	return c.getItemsFromEndpoint(ctx, endpoint, queryParams)
}

// GetCollectionItemsQuery queries items belonging to a specific collection
// via <prefix>/collections/<collectionKey>/items (Zotero API v3 does not
// support a ?collection= query parameter on /items).
func (c *Client) GetCollectionItemsQuery(ctx context.Context, groupId int64, collectionKey string, queryParams map[string]string) ([]model.Item, *http.Response, error) {
	collectionKey = strings.TrimSpace(collectionKey)
	if collectionKey == "" {
		return nil, nil, errors.New("collectionKey is required")
	}
	endpoint := fmt.Sprintf("%s/collections/%s/items", c.libraryPrefix(groupId), url.PathEscape(collectionKey))
	return c.getItemsFromEndpoint(ctx, endpoint, queryParams)
}

func (c *Client) getItemsFromEndpoint(ctx context.Context, endpoint string, queryParams map[string]string) ([]model.Item, *http.Response, error) {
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
		return nil, nil, fmt.Errorf("cannot get items from %s: %w", endpoint, err)
	}
	c.CheckBackoff(resp.header)
	items := []model.Item{}
	if err := json.Unmarshal(resp.body, &items); err != nil {
		return nil, resp.raw, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	return normalizeItems(items), resp.raw, nil
}

// normalizeItems makes sure that the optional collections list is never nil,
// so callers can append to it without a nil check.
func normalizeItems(items []model.Item) []model.Item {
	for i := range items {
		if items[i].Data.Collections == nil {
			items[i].Data.Collections = []string{}
		}
	}
	return items
}

// CreateItems creates a batch of items using If-Unmodified-Since-Version when
// lastModifiedVersion is positive. On HTTP 412 it updates lastModifiedVersion
// from the response header and retries.
func (c *Client) CreateItems(ctx context.Context, groupId int64, items []model.ItemGeneric, lastModifiedVersion *int64) (*model.ItemCollectionCreateResult, error) {
	endpoint := fmt.Sprintf("%s/items", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", endpoint)
	}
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
			jsonBody: items,
		})
		if err != nil {
			return nil, fmt.Errorf("create items with %s: %w", endpoint, err)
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
		return nil, fmt.Errorf("create items failed with status %d: %s", resp.status, string(resp.body))
	}
	result := &model.ItemCollectionCreateResult{}
	if err := json.Unmarshal(resp.body, result); err != nil {
		return nil, fmt.Errorf("cannot unmarshal result %s: %w", string(resp.body), err)
	}
	if lastModifiedVersion != nil {
		if h, err := strconv.ParseInt(resp.header.Get("Last-Modified-Version"), 10, 64); err == nil && h > *lastModifiedVersion {
			*lastModifiedVersion = h
		}
	}
	return result, nil
}

// UpdateItem creates or updates a single item using If-Unmodified-Since-Version
// when lastModifiedVersion is positive. On HTTP 412 it refreshes the version
// and retries. It returns the resulting Zotero item key.
func (c *Client) UpdateItem(ctx context.Context, groupId int64, item *model.ItemGeneric, lastModifiedVersion *int64) (string, error) {
	endpoint := fmt.Sprintf("%s/items", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", endpoint)
	}
	sendData := *item
	if sendData.Version == 0 {
		sendData.Key = ""
	}
	items := []model.ItemGeneric{sendData}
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
			jsonBody: items,
		})
		if err != nil {
			return "", fmt.Errorf("update item %v with %s: %w", item.Key, endpoint, err)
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
		return "", fmt.Errorf("update item failed with status %d: %s", resp.status, string(resp.body))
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
		return "", fmt.Errorf("could not update item #%v.%v: %w", groupId, item.Key, err)
	}
	return successKey, nil
}

// DeleteItem deletes a single item from the group using
// If-Unmodified-Since-Version when lastModifiedVersion is positive.
func (c *Client) DeleteItem(ctx context.Context, groupId int64, itemKey string, lastModifiedVersion int64) error {
	endpoint := fmt.Sprintf("%s/items/%v", c.libraryPrefix(groupId), itemKey)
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
		return fmt.Errorf("delete item %v with %s: %w", itemKey, endpoint, err)
	}
	c.CheckBackoff(resp.header)
	switch resp.status {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusConflict:
		return fmt.Errorf("delete: Conflict: the target library #%v is locked", groupId)
	case http.StatusPreconditionFailed:
		return fmt.Errorf("delete: Precondition failed: The item #%v.%v has changed since retrieval", groupId, itemKey)
	case http.StatusPreconditionRequired:
		return errors.New("delete: Precondition required: If-Unmodified-Since-Version was not provided.")
	default:
		return fmt.Errorf("delete item failed with status code %d", resp.status)
	}
}

// DownloadAttachment downloads the binary file for an attachment item and
// returns its bytes, MIME content type, and MD5 checksum (from ETag or computed).
func (c *Client) DownloadAttachment(ctx context.Context, groupId int64, itemKey string) ([]byte, string, string, error) {
	endpoint := fmt.Sprintf("%s/items/%s/file", c.libraryPrefix(groupId), itemKey)
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return nil, "", "", fmt.Errorf("cannot get attachment from %s: %w", endpoint, err)
	}
	body := resp.body
	contentType := resp.header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	md5str := resp.header.Get("ETag")
	md5str = strings.Trim(md5str, "\"")
	if md5str == "" {
		md5sink := md5.New()
		md5str = fmt.Sprintf("%x", md5sink.Sum(body))
	}
	c.CheckBackoff(resp.header)
	return body, contentType, md5str, nil
}

// UploadAttachment executes Zotero's three-stage file upload protocol:
//  1. Request upload authorization (returns "exists" if the file is already stored).
//  2. POST the file payload (with optional prefix/suffix) to the returned storage URL.
//  3. Register the completed upload key with Zotero.
//
// It returns the MD5 hash of the uploaded payload.
func (c *Client) UploadAttachment(ctx context.Context, groupId int64, itemKey string, data []byte, filename string, contentType string, mtime int64, md5Hash string) (string, error) {
	if md5Hash == "" {
		md5sink := md5.New()
		md5Hash = fmt.Sprintf("%x", md5sink.Sum(data))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	endpoint := fmt.Sprintf("%s/items/%v/file", c.libraryPrefix(groupId), itemKey)
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", endpoint)
	}

	authHeaders := http.Header{}
	authHeaders.Set("If-None-Match", "*")
	form := url.Values{}
	form.Set("md5", md5Hash)
	form.Set("filename", filename)
	form.Set("filesize", fmt.Sprintf("%v", len(data)))
	form.Set("mtime", fmt.Sprintf("%v", mtime))

	authAttempts := 0
	var resp *apiResponse
	var err error
	for {
		authAttempts++
		resp, err = c.doRequest(ctx, http.MethodPost, endpoint, requestOptions{
			headers:  authHeaders,
			formData: form,
		})
		if err != nil {
			return "", fmt.Errorf("upload attachment auth for item %v with %s: %w", itemKey, endpoint, err)
		}
		if resp.status == http.StatusTooManyRequests && authAttempts < 5 {
			if c.CheckRetry(resp.header) {
				continue
			}
		}
		if !c.CheckRetry(resp.header) {
			break
		}
	}
	c.CheckBackoff(resp.header)
	switch resp.status {
	case http.StatusOK:
	case http.StatusForbidden:
		return "", fmt.Errorf("file editing denied for item %v with %s", itemKey, endpoint)
	case http.StatusPreconditionFailed:
		return "", fmt.Errorf("file precondition failed. please solve conflict for item %v with %s", itemKey, endpoint)
	case http.StatusRequestEntityTooLarge:
		return "", fmt.Errorf("file too large. please upgrade storage for item %v with %s", itemKey, endpoint)
	case http.StatusPreconditionRequired:
		return "", fmt.Errorf("file precondition required. If-Match or If-None-Match was not provided for item %v with %s", itemKey, endpoint)
	case http.StatusTooManyRequests:
		return "", fmt.Errorf("file too many requests. Too many unfinished uploads for item %v with %s", itemKey, endpoint)
	default:
		return "", fmt.Errorf("file unknown error #%v for item %v with %s", resp.raw.Status, itemKey, endpoint)
	}

	var result map[string]string
	if err = json.Unmarshal(resp.body, &result); err != nil {
		return "", fmt.Errorf("cannot unmarshal result %s: %w", string(resp.body), err)
	}
	if _, ok := result["exists"]; ok {
		// already there
		return md5Hash, nil
	}

	/**
	Upload file (Amazon S3 e.a.)
	*/
	uploadUrl, ok := result["url"]
	if !ok {
		return "", fmt.Errorf("no url in upload authorization %v", string(resp.body))
	}
	resultContentType, ok := result["contentType"]
	if !ok {
		resultContentType = contentType
	}
	prefix := result["prefix"]
	suffix := result["suffix"]
	uploadKey, ok := result["uploadKey"]
	if !ok {
		return "", fmt.Errorf("no uploadKey in upload authorization %v", string(resp.body))
	}

	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", uploadUrl)
	}
	uploadPayload := append([]byte(prefix), append(data, []byte(suffix)...)...)
	uploadReq, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadUrl, strings.NewReader(string(uploadPayload)))
	if err != nil {
		return "", fmt.Errorf("error creating upload request for %v: %w", uploadUrl, err)
	}
	uploadReq.Header.Set("User-Agent", info.GetUserAgent())
	uploadReq.Header.Set("Content-Type", resultContentType)
	uploadReq.ContentLength = int64(len(uploadPayload))
	uploadResp, err := http.DefaultClient.Do(uploadReq)
	if err != nil {
		return "", fmt.Errorf("error uploading file to %v: %w", uploadUrl, err)
	}
	defer uploadResp.Body.Close()
	if uploadResp.StatusCode != http.StatusCreated && uploadResp.StatusCode != http.StatusOK && uploadResp.StatusCode != http.StatusNoContent {
		return "", fmt.Errorf("error uploading file with status %v", uploadResp.Status)
	}

	/**
	register upload
	*/
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: POST %s", endpoint)
	}
	regHeaders := http.Header{}
	regHeaders.Set("If-None-Match", "*")
	regForm := url.Values{}
	regForm.Set("upload", uploadKey)
	resp, err = c.doRequestWithRetry(ctx, http.MethodPost, endpoint, requestOptions{
		headers:  regHeaders,
		formData: regForm,
	})
	if err != nil {
		return "", fmt.Errorf("cannot register upload %v: %w", endpoint, err)
	}
	c.CheckBackoff(resp.header)
	switch resp.status {
	case http.StatusOK, http.StatusNoContent:
	case http.StatusPreconditionFailed:
		return "", fmt.Errorf("Precondition failed - The file has changed remotely since retrieval for item %v.%v", groupId, itemKey)
	default:
		return "", fmt.Errorf("register upload failed with status %v", resp.status)
	}
	return md5Hash, nil
}
