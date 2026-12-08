// Package github is GoFlow Factory's GitHub adapter: the calls the factory
// makes as a GitHub App (or on a token) for pull requests, the QA receipt's
// check run, commit statuses, merges pinned to the exact head SHA, one
// summary comment per review round, rulesets, and webhook verification.
//
// It covers App authentication with an RS256 JWT and installation tokens
// cached until five minutes before expiry, webhook signature checks on the
// raw body with X-Hub-Signature-256, the check run that carries the receipt,
// merges that never force and rulesets. It never submits an approving
// review: that is a person's act.
//
// Authentication is a TokenSource: an App installation (AppAuth), a static
// personal access token (StaticToken), or a pkg/connect connector
// (FromConnect). The package does not depend on the factory root.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/connect"
)

// Defaults.
const (
	DefaultAPIURL = "https://api.github.com"
	APIVersion    = "2022-11-28"
	userAgent     = "goflow-factory"
)

// TokenSource returns a GitHub token for one call. It has the same shape as
// pkg/connect's Manager.TokenSource and pkg/factory's GitHubClient.Token.
type TokenSource func(ctx context.Context) (string, error)

// StaticToken returns a TokenSource for a fixed token (a personal access
// token or a fine-grained token).
func StaticToken(token string) TokenSource {
	return func(context.Context) (string, error) {
		if token == "" {
			return "", errors.New("github: empty token")
		}
		return token, nil
	}
}

// FromConnect returns a TokenSource backed by a pkg/connect connector, so a
// Connect-managed GitHub installation or OAuth grant supplies the token.
func FromConnect(m *connect.Manager, connectorRef string, req connect.TokenRequest) TokenSource {
	return TokenSource(m.TokenSource(connectorRef, req))
}

// Client is a GitHub REST (and small GraphQL) client.
type Client struct {
	BaseURL string // default DefaultAPIURL
	Token   TokenSource
	HTTP    *http.Client
}

// New returns a Client on token.
func New(token TokenSource) *Client {
	return &Client{Token: token}
}

// APIError is a non-2xx answer from GitHub.
type APIError struct {
	Status     int
	Message    string
	RetryAfter time.Duration // from Retry-After, or X-RateLimit-Reset on a 403/429 rate limit
	Method     string
	Path       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("github: %s %s: %d %s", e.Method, e.Path, e.Status, e.Message)
}

// Retryable reports whether the call may be retried (408, 425, 429, 500,
// 502, 503, 504, and a rate-limited 403).
func (e *APIError) Retryable() bool {
	switch e.Status {
	case 408, 425, 429, 500, 502, 503, 504:
		return true
	case 403:
		return e.RetryAfter > 0
	}
	return false
}

// IsRetryable reports whether err is a retryable GitHub answer or a network
// error.
func IsRetryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Retryable()
	}
	var ne interface{ Timeout() bool }
	return errors.As(err, &ne)
}

// IsNotFound reports a 404.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func (c *Client) base() string {
	if c.BaseURL == "" {
		return DefaultAPIURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// do sends one request. path is relative to BaseURL ("/repos/o/r/pulls").
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	if c.Token == nil {
		return errors.New("github: client has no token source")
	}
	token, err := c.Token(ctx)
	if err != nil {
		return fmt.Errorf("github token: %w", err)
	}
	_, err = doJSON(ctx, c.httpClient(), method, c.base()+path, "Bearer "+token, body, out)
	if ae, ok := err.(*APIError); ok {
		ae.Path = path
	}
	return err
}

func doJSON(ctx context.Context, hc *http.Client, method, u, auth string, body, out any) (http.Header, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", APIVersion)
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return resp.Header, err
	}
	if resp.StatusCode/100 != 2 {
		return resp.Header, apiError(method, resp, data)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.Header, fmt.Errorf("github: decode %s: %w", method, err)
		}
	}
	return resp.Header, nil
}

func apiError(method string, resp *http.Response, data []byte) *APIError {
	e := &APIError{Status: resp.StatusCode, Method: method}
	var body struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &body) == nil && body.Message != "" {
		e.Message = body.Message
	} else {
		e.Message = strings.TrimSpace(string(data))
		if len(e.Message) > 300 {
			e.Message = e.Message[:300]
		}
	}
	if s := resp.Header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			e.RetryAfter = time.Duration(n) * time.Second
		}
	} else if (resp.StatusCode == 403 || resp.StatusCode == 429) && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if d := time.Until(time.Unix(reset, 0)); d > 0 {
				e.RetryAfter = d
			} else {
				e.RetryAfter = time.Second
			}
		}
	}
	return e
}

func repoPath(owner, repo string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

/* ───────────────────────── GraphQL ───────────────────────── */

// GraphQL runs one GraphQL query against BaseURL/graphql (GitHub Enterprise:
// BaseURL is https://host/api/v3 and GraphQL lives at /api/graphql, so set
// GraphQLURL there).
func (c *Client) GraphQL(ctx context.Context, query string, vars map[string]any, out any) error {
	if c.Token == nil {
		return errors.New("github: client has no token source")
	}
	token, err := c.Token(ctx)
	if err != nil {
		return fmt.Errorf("github token: %w", err)
	}
	u := c.base() + "/graphql"
	if strings.HasSuffix(c.base(), "/api/v3") {
		u = strings.TrimSuffix(c.base(), "/v3") + "/graphql"
	}
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if _, err := doJSON(ctx, c.httpClient(), http.MethodPost, u, "Bearer "+token,
		map[string]any{"query": query, "variables": vars}, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		msgs := make([]string, len(resp.Errors))
		for i, e := range resp.Errors {
			msgs[i] = e.Message
		}
		return fmt.Errorf("github graphql: %s", strings.Join(msgs, "; "))
	}
	if out != nil {
		return json.Unmarshal(resp.Data, out)
	}
	return nil
}
