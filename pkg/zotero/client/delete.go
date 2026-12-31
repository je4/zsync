package client

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/je4/zsync/v2/pkg/zotero/model"
)

// GetDeleted returns the keys of all objects deleted from the given group since
// sinceVersion. A group without any deletions yields an empty, non-nil result.
func (c *Client) GetDeleted(ctx context.Context, groupId int64, sinceVersion int64) (*model.Delete, error) {
	endpoint := fmt.Sprintf("%s/deleted", c.libraryPrefix(groupId))
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	q := url.Values{}
	q.Set("since", strconv.FormatInt(sinceVersion, 10))
	resp, err := c.doRequest(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
		query:   q,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get deleted from %s: %w", endpoint, err)
	}
	if resp.status == http.StatusNotFound {
		return emptyDelete(), nil
	}
	if resp.status >= 400 {
		return nil, fmt.Errorf("failed to get deleted from %s with status %d: %s", endpoint, resp.status, string(resp.body))
	}
	del := emptyDelete()
	if err := json.Unmarshal(resp.body, del); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	c.CheckBackoff(resp.header)

	return del, nil
}

func emptyDelete() *model.Delete {
	return &model.Delete{
		Collections: []string{},
		Searches:    []string{},
		Items:       []string{},
		Tags:        []string{},
	}
}
