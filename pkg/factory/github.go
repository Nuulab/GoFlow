package factory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Defaults for GitHub.
const (
	DefaultGitHubAPIURL = "https://api.github.com"
	DefaultGitHubGitURL = "https://github.com"
	// QAGateContext is the commit status context the receipt is reported under.
	QAGateContext = "goflow/qa-gate"
)

// GitHubClient is a small GitHub REST client for the calls the factory makes:
// pull requests, commit statuses, comments and merges.
type GitHubClient struct {
	BaseURL string
	Token   func(ctx context.Context) (string, error)
	HTTP    *http.Client
}

// GitHubError is a non-2xx answer from GitHub.
type GitHubError struct {
	Status  int
	Message string
}

func (e *GitHubError) Error() string {
	return fmt.Sprintf("github: %d %s", e.Status, e.Message)
}

func (c *GitHubClient) do(ctx context.Context, method, path string, body, out any) error {
	token, err := c.Token(ctx)
	if err != nil {
		return fmt.Errorf("github token: %w", err)
	}
	if token == "" {
		return fmt.Errorf("github: no token configured (set GITHUB_TOKEN or a connector)")
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultGitHubAPIURL
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "goflow-factory")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(data))
		}
		return &GitHubError{Status: resp.StatusCode, Message: e.Message}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

type ghPull struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	Head    struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
}

func repoPath(owner, name string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}

// EnsurePullRequest opens a pull request from head into base, or updates the
// open one for head, and returns it.
func (c *GitHubClient) EnsurePullRequest(ctx context.Context, owner, name, head, base, title, body string) (*PullRequest, error) {
	var open []ghPull
	q := url.Values{"head": {owner + ":" + head}, "state": {"open"}}
	if err := c.do(ctx, http.MethodGet, repoPath(owner, name)+"/pulls?"+q.Encode(), nil, &open); err != nil {
		return nil, err
	}
	if len(open) > 0 {
		pr := open[0]
		var upd ghPull
		if err := c.do(ctx, http.MethodPatch, fmt.Sprintf("%s/pulls/%d", repoPath(owner, name), pr.Number),
			map[string]any{"title": title, "body": body}, &upd); err != nil {
			return nil, err
		}
		return &PullRequest{Number: pr.Number, URL: pr.HTMLURL}, nil
	}
	var created ghPull
	if err := c.do(ctx, http.MethodPost, repoPath(owner, name)+"/pulls",
		map[string]any{"title": title, "head": head, "base": base, "body": body}, &created); err != nil {
		return nil, err
	}
	return &PullRequest{Number: created.Number, URL: created.HTMLURL}, nil
}

// SetStatus posts a commit status (state: pending, success, failure, error).
func (c *GitHubClient) SetStatus(ctx context.Context, owner, name, sha, state, description, targetURL string) error {
	if len(description) > 140 {
		description = description[:137] + "..."
	}
	body := map[string]any{"state": state, "context": QAGateContext, "description": description}
	if targetURL != "" {
		body["target_url"] = targetURL
	}
	return c.do(ctx, http.MethodPost, repoPath(owner, name)+"/statuses/"+url.PathEscape(sha), body, nil)
}

// Comment posts a comment on a pull request.
func (c *GitHubClient) Comment(ctx context.Context, owner, name string, number int, body string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repoPath(owner, name), number),
		map[string]any{"body": body}, nil)
}

// Merge merges a pull request at exactly sha: GitHub refuses (409) when the
// head moved, so what merges is what the receipt covers. It never forces.
func (c *GitHubClient) Merge(ctx context.Context, owner, name string, number int, sha, title, message string) (string, error) {
	var out struct {
		SHA     string `json:"sha"`
		Merged  bool   `json:"merged"`
		Message string `json:"message"`
	}
	err := c.do(ctx, http.MethodPut, fmt.Sprintf("%s/pulls/%d/merge", repoPath(owner, name), number), map[string]any{
		"sha": sha, "merge_method": "merge", "commit_title": title, "commit_message": message,
	}, &out)
	if err != nil {
		return "", err
	}
	if !out.Merged {
		return "", fmt.Errorf("github: pull request %d not merged: %s", number, out.Message)
	}
	return out.SHA, nil
}
