package client

import (
	"context"
	"fmt"
	"net/url"
	"strconv"

	"github.com/je4/zsync/v2/pkg/zotero/model"
)

// GetTags returns all tags of the group that changed since sinceVersion,
// together with the group's last modified version.
func (c *Client) GetTags(ctx context.Context, groupId int64, sinceVersion int64) ([]model.Tag, int64, error) {
	endpoint := fmt.Sprintf("%s/tags", c.libraryPrefix(groupId))
	q := url.Values{}
	if sinceVersion > 0 {
		q.Set("since", strconv.FormatInt(sinceVersion, 10))
	}
	return fetchPaginatedSlices[model.Tag](ctx, c, endpoint, 100, q)
}
