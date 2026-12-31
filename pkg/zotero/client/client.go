package client

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/info"
	"github.com/je4/zsync/v2/pkg/zotero/model"
)

// Client accesses Zotero's Web API or a compatible local Zotero endpoint.
// It also stores the server identity and current authorization key used by
// requests.
type Client struct {
	baseUrl    *url.URL
	apiKey     string
	ServerId   string
	httpClient *http.Client
	Logger     zLogger.ZLogger
	CurrentKey *model.ApiKey
}

type requestOptions struct {
	query    url.Values
	headers  http.Header
	jsonBody any
	formData url.Values
	rawBody  []byte
}

type apiResponse struct {
	raw    *http.Response
	status int
	header http.Header
	body   []byte
}

// NewClient parses endpoint, initializes the HTTP client, and optionally loads
// metadata for apiKey.
func NewClient(ctx context.Context, endpoint string, apiKey string, logger zLogger.ZLogger) (*Client, error) {
	burl, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("cannot parse url %s: %w", endpoint, err)
	}

	c := &Client{
		baseUrl: burl,
		apiKey:  apiKey,
		Logger:  logger,
	}

	if err := c.Init(ctx); err != nil {
		return nil, fmt.Errorf("cannot init client: %w", err)
	}

	return c, nil
}

// Init configures the underlying HTTP client and discovers the server/key
// metadata needed for subsequent requests.
func (c *Client) Init(ctx context.Context) (err error) {
	c.httpClient = &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			return nil
		},
	}
	if c.apiKey != "" {
		c.CurrentKey, err = c.getCurrentKey(ctx)
		if err != nil {
			if c.Logger != nil {
				c.Logger.Warn().Msgf("Failed to retrieve current key (%v), falling back to server id detection", err)
			}
			_, _ = c.DetectServerId(ctx)
			if c.CurrentKey == nil {
				c.CurrentKey = &model.ApiKey{
					UserId:   0,
					Username: "",
				}
			}
			err = nil
		}
	} else {
		_, _ = c.DetectServerId(ctx)
		if c.CurrentKey == nil {
			c.CurrentKey = &model.ApiKey{
				UserId:   0,
				Username: "",
			}
		}
	}

	return
}

// GetBaseUrl returns the parsed base URL of the Zotero API endpoint.
func (c *Client) GetBaseUrl() *url.URL {
	return c.baseUrl
}

// GetApiKey returns the API key or local authorization token currently configured.
func (c *Client) GetApiKey() string {
	return c.apiKey
}

// SetApiKey updates the API key used on subsequent requests.
func (c *Client) SetApiKey(apiKey string) {
	c.apiKey = apiKey
}

// SetServerId stores the Zotero-Server-ID header value used on subsequent requests.
func (c *Client) SetServerId(serverId string) {
	c.ServerId = serverId
}

// GetServerId returns the detected or configured Zotero server identifier.
func (c *Client) GetServerId() string {
	return c.ServerId
}

// GetCurrentKey returns the metadata associated with the active API key.
func (c *Client) GetCurrentKey() *model.ApiKey {
	return c.CurrentKey
}

// SetCurrentKey replaces the cached API key metadata.
func (c *Client) SetCurrentKey(key *model.ApiKey) {
	c.CurrentKey = key
}

// GetHTTPClient exposes the underlying *http.Client for advanced configuration
// or custom requests.
func (c *Client) GetHTTPClient() *http.Client {
	return c.httpClient
}

// libraryPrefix returns the Zotero API path prefix for the target library.
// Positive groupId targets /groups/<groupId>. A groupId <= 0 targets the
// personal user library (/users/<userId> when authenticated against the cloud
// API, or /users/0 for the local Zotero API).
func (c *Client) libraryPrefix(groupId int64) string {
	if groupId > 0 {
		return fmt.Sprintf("/groups/%v", groupId)
	}
	if c.CurrentKey != nil && c.CurrentKey.UserId != 0 {
		return fmt.Sprintf("/users/%v", c.CurrentKey.UserId)
	}
	return "/users/0"
}

func (c *Client) buildURL(endpoint string, query url.Values) (string, error) {
	base := strings.TrimRight(c.baseUrl.String(), "/")
	var raw string
	if endpoint == "" {
		raw = c.baseUrl.String()
	} else if strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
		raw = endpoint
	} else {
		if !strings.HasPrefix(endpoint, "/") {
			endpoint = "/" + endpoint
		}
		raw = base + endpoint
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if len(query) > 0 {
		q := u.Query()
		for k, vals := range query {
			for _, v := range vals {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func (c *Client) doRequest(ctx context.Context, method, endpoint string, opts requestOptions) (*apiResponse, error) {
	targetURL, err := c.buildURL(endpoint, opts.query)
	if err != nil {
		return nil, fmt.Errorf("cannot build request url for %s: %w", endpoint, err)
	}

	var bodyBytes []byte
	var contentType string
	switch {
	case opts.jsonBody != nil:
		bodyBytes, err = json.Marshal(opts.jsonBody)
		if err != nil {
			return nil, fmt.Errorf("cannot marshal request body for %s: %w", endpoint, err)
		}
		contentType = "application/json"
	case opts.formData != nil:
		bodyBytes = []byte(opts.formData.Encode())
		contentType = "application/x-www-form-urlencoded"
	case len(opts.rawBody) > 0:
		bodyBytes = opts.rawBody
	}

	var bodyReader io.Reader
	if bodyBytes != nil {
		bodyReader = bytes.NewReader(bodyBytes)
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("cannot create request for %s: %w", endpoint, err)
	}
	if bodyBytes != nil {
		req.ContentLength = int64(len(bodyBytes))
	}
	req.Header.Set("User-Agent", info.GetUserAgent())
	req.Header.Set("Zotero-API-Version", "3")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Zotero-API-Key", c.apiKey)
	}
	if c.ServerId != "" {
		req.Header.Set("Zotero-Server-ID", c.ServerId)
	}
	for k, vals := range opts.headers {
		req.Header.Del(k)
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}

	httpClient := c.httpClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("cannot read response body from %s: %w", endpoint, err)
	}

	return &apiResponse{
		raw:    resp,
		status: resp.StatusCode,
		header: resp.Header,
		body:   respBody,
	}, nil
}

func (c *Client) doRequestWithRetry(ctx context.Context, method, endpoint string, opts requestOptions) (*apiResponse, error) {
	for {
		resp, err := c.doRequest(ctx, method, endpoint, opts)
		if err != nil {
			return nil, err
		}
		if !c.CheckRetry(resp.header) {
			return resp, nil
		}
	}
}

// DetectServerId obtains and stores Zotero's server identifier from response
// headers.
func (c *Client) DetectServerId(ctx context.Context) (string, error) {
	resp, err := c.doRequest(ctx, http.MethodGet, "/", requestOptions{})
	if err != nil || resp.header.Get("Zotero-Server-ID") == "" {
		resp, err = c.doRequest(ctx, http.MethodGet, "", requestOptions{})
	}
	if err != nil {
		return "", fmt.Errorf("cannot detect server id: %w", err)
	}
	serverId := resp.header.Get("Zotero-Server-ID")
	if serverId == "" {
		serverId = resp.header.Get("zotero-server-id")
	}
	if serverId != "" {
		c.SetServerId(serverId)
	}
	return serverId, nil
}

// AuthorizeLocal requests authorization from a locally running Zotero desktop instance
// via POST /local/authorize or POST /keys.
//
// The handshake triggers an interactive permission popup in the Zotero Desktop
// application, so the caller should pass a ctx with a generous timeout.
//
// NOTE: Zotero Cloud API keys (created on zotero.org/settings/keys) are validated only
// by the central Zotero Cloud servers and are NOT recognized by the local embedded HTTP server.
// To perform write operations against the local Zotero instance (localhost:23119), a local
// authorization handshake must be initiated, which returns a local API token.
func (c *Client) AuthorizeLocal(ctx context.Context, appName string) (string, error) {
	if appName == "" {
		appName = "ZSync"
	}
	if c.ServerId == "" {
		_, _ = c.DetectServerId(ctx)
	}

	authEndpoints := []string{"/local/authorize", "/keys"}
	var lastErr error

	for _, endpoint := range authEndpoints {
		if c.Logger != nil {
			c.Logger.Info().Msgf("local auth call: POST %s (app: %s, serverId: %s)", endpoint, appName, c.ServerId)
		}

		headers := http.Header{}
		headers.Set("Accept", "application/json")
		headers.Set("Content-Type", "application/json")
		if c.ServerId != "" {
			headers.Set("Zotero-Server-ID", c.ServerId)
		}

		resp, err := c.doRequest(ctx, http.MethodPost, endpoint, requestOptions{
			headers: headers,
			jsonBody: map[string]any{
				"appName":     appName,
				"application": appName,
				"library":     "1",
				"files":       "1",
				"notes":       "1",
				"write":       "1",
			},
		})
		if err != nil {
			if c.Logger != nil {
				c.Logger.Warn().Msgf("local auth request failed at %s: %v", endpoint, err)
			}
			lastErr = fmt.Errorf("failed to post to %s: %w", endpoint, err)
			continue
		}
		if c.Logger != nil {
			c.Logger.Debug().Msgf("local auth response status for %s: %d", endpoint, resp.status)
		}
		if resp.status == http.StatusNotFound {
			lastErr = fmt.Errorf("local authorization endpoint %s returned 404: %s", endpoint, string(resp.body))
			continue
		}
		if resp.status != http.StatusOK {
			if c.Logger != nil {
				c.Logger.Warn().Msgf("local auth rejected with HTTP %d at %s: %s", resp.status, endpoint, string(resp.body))
			}
			return "", fmt.Errorf("local authorization failed at %s with status %d: %s", endpoint, resp.status, string(resp.body))
		}

		var authResp model.LocalAuthResponse
		if err := json.Unmarshal(resp.body, &authResp); err != nil {
			return "", fmt.Errorf("cannot unmarshal local auth response from %s: %s: %w", endpoint, string(resp.body), err)
		}

		if authResp.Key != "" {
			c.SetApiKey(authResp.Key)
			if c.CurrentKey == nil {
				c.CurrentKey = &model.ApiKey{
					UserId:   0,
					Username: "",
				}
			}
		}

		return authResp.Key, nil
	}

	return "", lastErr
}

func (c *Client) getCurrentKey(ctx context.Context) (*model.ApiKey, error) {
	endpoint := "/keys/current"
	if c.Logger != nil {
		c.Logger.Info().Msgf("rest call: %s", endpoint)
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := c.doRequest(ctx, http.MethodGet, endpoint, requestOptions{
		headers: headers,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot get current key from %s: %w", endpoint, err)
	}
	if resp.status != http.StatusOK {
		return nil, fmt.Errorf("failed to get current key from %s: status %d (%s)", endpoint, resp.status, string(resp.body))
	}
	key := &model.ApiKey{}
	if err := json.Unmarshal(resp.body, key); err != nil {
		return nil, fmt.Errorf("cannot unmarshal %s: %w", string(resp.body), err)
	}
	return key, nil
}

/*
*
Clients accessing the Zotero API should be prepared to handle two forms of rate limiting: backoff requests and hard limiting.
If the API servers are overloaded, the API may include a Backoff: <seconds> HTTP header in responses, indicating that the client should perform the minimum number of requests necessary to maintain data consistency and then refrain from making further requests for the number of seconds indicated. Backoff can be included in any response, including successful ones.
If a client has made too many requests within a given time period, the API may return 429 Too Many Requests with a Retry-After: <seconds> header. Clients receiving a 429 should wait the number of seconds indicated in the header before retrying the request.
Retry-After can also be included with 503 Service Unavailable responses when the server is undergoing maintenance.
*/
// CheckRetry waits for a Retry-After response header and reports whether the
// caller should retry the request.
func (c *Client) CheckRetry(header http.Header) bool {
	if header == nil {
		return false
	}
	retryAfterStr := strings.TrimSpace(header.Get("Retry-After"))
	if retryAfterStr == "" {
		return false
	}
	var retryAfter int64
	if val, err := strconv.ParseInt(retryAfterStr, 10, 64); err == nil {
		retryAfter = val
	} else if t, err := http.ParseTime(retryAfterStr); err == nil {
		diff := time.Until(t)
		if diff > 0 {
			retryAfter = int64(diff / time.Second)
			if diff%time.Second > 0 {
				retryAfter++
			}
		} else {
			retryAfter = 0
		}
	}

	if retryAfter > 0 {
		if c.Logger != nil {
			c.Logger.Info().Msgf("Sleeping %v seconds (RetryAfter)", retryAfter)
		}
		time.Sleep(time.Duration(retryAfter) * time.Second)
		return true
	}
	return false
}

// CheckBackoff waits for Zotero's Backoff response header.
func (c *Client) CheckBackoff(header http.Header) bool {
	if header == nil {
		return false
	}
	backoffStr := strings.TrimSpace(header.Get("Backoff"))
	if backoffStr == "" {
		return false
	}
	var backoff int64
	if val, err := strconv.ParseInt(backoffStr, 10, 64); err == nil {
		backoff = val
	}
	if backoff > 0 {
		if c.Logger != nil {
			c.Logger.Info().Msgf("Sleeping %v seconds (Backoff)", backoff)
		}
		time.Sleep(time.Duration(backoff) * time.Second)
		return true
	}
	return false
}
