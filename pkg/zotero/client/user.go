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

// GetUserGroupVersions returns a map of group IDs to their latest library
// versions for the given API key (falling back to the client's current key or
// user ID 0 for local API access).
func (c *Client) GetUserGroupVersions(ctx context.Context, key *model.ApiKey) (map[int64]int64, error) {
	var endpoint string
	if key != nil && key.UserId != 0 {
		endpoint = fmt.Sprintf("/users/%v/groups", key.UserId)
	} else if c.CurrentKey != nil && c.CurrentKey.UserId != 0 {
		endpoint = fmt.Sprintf("/users/%v/groups", c.CurrentKey.UserId)
	} else {
		endpoint = "/users/0/groups"
	}
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	q := url.Values{}
	q.Set("format", "versions")
	resp, err := c.doRequest(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
		query:   q,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get group versions from %s: %w", endpoint, err)
	}
	if resp.status >= 400 {
		return nil, fmt.Errorf("cannot get user group versions from %s: status %d - %s", endpoint, resp.status, string(resp.body))
	}
	groups := map[string]int64{}
	if err := json.Unmarshal(resp.body, &groups); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	res := make(map[int64]int64)
	for gId, version := range groups {
		id, err := strconv.ParseInt(gId, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cannot parse %s: %w", gId, err)
		}
		res[id] = version
	}
	return res, nil
}

// GetGroup retrieves metadata for a single Zotero group and initializes its
// description metadata map. It returns (nil, nil) on HTTP 404.
func (c *Client) GetGroup(ctx context.Context, groupId int64) (*model.Group, error) {
	endpoint := fmt.Sprintf("/groups/%v", groupId)
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get group %d from %s: %w", groupId, endpoint, err)
	}
	if resp.status == http.StatusNotFound {
		return nil, nil
	}
	if resp.status >= 400 {
		return nil, fmt.Errorf("failed to get group from %s with status %d: %s", endpoint, resp.status, string(resp.body))
	}
	group := &model.Group{}
	if err := json.Unmarshal(resp.body, group); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	group.Init()
	c.CheckBackoff(resp.header)
	return group, nil
}

// GetGroups retrieves all groups accessible to the client's current user and
// initializes each group's description metadata map.
func (c *Client) GetGroups(ctx context.Context) ([]*model.Group, error) {
	var endpoint string
	if c.CurrentKey != nil && c.CurrentKey.UserId != 0 {
		endpoint = fmt.Sprintf("/users/%v/groups", c.CurrentKey.UserId)
	} else {
		endpoint = "/users/0/groups"
	}
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequestWithRetry(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get groups from %s: %w", endpoint, err)
	}
	if resp.status >= 400 {
		return nil, fmt.Errorf("failed to get groups from %s with status %d: %s", endpoint, resp.status, string(resp.body))
	}
	var groups []*model.Group
	if err := json.Unmarshal(resp.body, &groups); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	for _, g := range groups {
		g.Init()
	}
	c.CheckBackoff(resp.header)
	return groups, nil
}
