package client

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
)

// fetchPaginated executes a paginated GET loop and invokes merge for each decoded
// page, returning the updated Last-Modified-Version header value.
func fetchPaginated[Page any](
	ctx context.Context,
	c *Client,
	endpoint string,
	limit int64,
	query url.Values,
	merge func(page Page, pageStart, pageLimit, totalResult int64, hasTotal bool) (done bool),
) (int64, error) {
	var lastModifiedVersion int64
	var start int64

	headers := http.Header{}
	headers.Set("Accept", "application/json")

	for {
		if c.Logger != nil {
			c.Logger.Info().Msgf("rest call: %s [%v, %v]", endpoint, start, limit)
		}

		q := url.Values{}
		maps.Copy(q, query)
		q.Set("limit", strconv.FormatInt(limit, 10))
		q.Set("start", strconv.FormatInt(start, 10))

		resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
			headers: headers,
			query:   q,
		})
		if err != nil {
			return 0, fmt.Errorf("cannot get data from %s: %w", endpoint, err)
		}

		var page Page
		if err := json.Unmarshal(resp.body, &page); err != nil {
			return 0, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
		}

		var totalResult int64
		var hasTotal bool
		if resp.header != nil {
			if limv := resp.header.Get("Last-Modified-Version"); limv != "" {
				if h, err := strconv.ParseInt(limv, 10, 64); err == nil && h > lastModifiedVersion {
					lastModifiedVersion = h
				}
			}
			if totalResultStr := resp.header.Get("Total-Results"); totalResultStr != "" {
				if tr, err := strconv.ParseInt(totalResultStr, 10, 64); err == nil {
					totalResult = tr
					hasTotal = true
				}
			}
		}

		done := merge(page, start, limit, totalResult, hasTotal)
		c.CheckBackoff(resp.header)
		if done {
			break
		}
		start += limit
	}

	return lastModifiedVersion, nil
}

// fetchPaginatedSlices retrieves paginated JSON items as a slice of type T.
func fetchPaginatedSlices[T any](
	ctx context.Context,
	c *Client,
	endpoint string,
	limit int64,
	query url.Values,
) ([]T, int64, error) {
	var totalItems []T
	lastModifiedVersion, err := fetchPaginated(ctx, c, endpoint, limit, query, func(pageItems []T, _, pageLimit, totalResult int64, hasTotal bool) bool {
		if len(pageItems) == 0 {
			return true
		}
		totalItems = append(totalItems, pageItems...)
		if hasTotal {
			return int64(len(totalItems)) >= totalResult
		}
		return int64(len(pageItems)) < pageLimit
	})
	if err != nil {
		return nil, 0, err
	}
	return totalItems, lastModifiedVersion, nil
}

// fetchPaginatedMap retrieves paginated JSON items as a map[K]V.
func fetchPaginatedMap[K comparable, V any](
	ctx context.Context,
	c *Client,
	endpoint string,
	limit int64,
	query url.Values,
) (map[K]V, int64, error) {
	totalObjects := make(map[K]V)
	lastModifiedVersion, err := fetchPaginated(ctx, c, endpoint, limit, query, func(pageObjects map[K]V, pageStart, pageLimit, totalResult int64, hasTotal bool) bool {
		maps.Copy(totalObjects, pageObjects)
		if hasTotal {
			return int64(len(totalObjects)) >= totalResult || totalResult <= pageStart+pageLimit
		}
		return int64(len(pageObjects)) < pageLimit
	})
	if err != nil {
		return nil, 0, err
	}
	return totalObjects, lastModifiedVersion, nil
}
