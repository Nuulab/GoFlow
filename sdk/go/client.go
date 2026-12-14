// Package goflow is the Go HTTP client for GoFlow.
package goflow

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

	"github.com/nuulab/goflow/pkg/core"
)

type Client struct {
	base, key string
	http      *http.Client
}
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("goflow HTTP %d: %s", e.Status, e.Message) }
func New(base, key string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid GoFlow base URL")
	}
	return &Client{strings.TrimRight(base, "/"), key, &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/"+strings.TrimLeft(path, "/"), &buf)
	if err != nil {
		return err
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var msg struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&msg) != nil || msg.Error == "" {
			msg.Error = resp.Status
		}
		return &Error{resp.StatusCode, msg.Error}
	}
	if out == nil || resp.StatusCode == 204 {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type Health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}
type Agent struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	MaxIterations int    `json:"max_iterations"`
}
type Webhook struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Target  string `json:"target"`
	Enabled bool   `json:"enabled"`
}
type Workflow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}
type GenerateRequest struct {
	Prompt          string             `json:"prompt,omitempty"`
	Model           string             `json:"model,omitempty"`
	System          string             `json:"system,omitempty"`
	Messages        []core.ChatMessage `json:"messages,omitempty"`
	ReasoningEffort string             `json:"reasoning_effort,omitempty"`
	PromptCache     string             `json:"prompt_cache,omitempty"`
	ThinkingBudget  *int               `json:"thinking_budget,omitempty"`
}
type Generation struct {
	Text   string          `json:"text"`
	Model  string          `json:"model"`
	Usage  core.Usage      `json:"usage"`
	Output json.RawMessage `json:"output"`
}

func (c *Client) Health(ctx context.Context) (v Health, err error) {
	err = c.Do(ctx, "GET", "health", nil, &v)
	return
}
func (c *Client) Ready(ctx context.Context) (v Health, err error) {
	err = c.Do(ctx, "GET", "ready", nil, &v)
	return
}
func (c *Client) Agents(ctx context.Context) ([]Agent, error) {
	var v struct{ Agents []Agent }
	err := c.Do(ctx, "GET", "api/agents", nil, &v)
	return v.Agents, err
}
func (c *Client) CreateAgent(ctx context.Context, id string) (v Agent, err error) {
	err = c.Do(ctx, "POST", "api/agents", map[string]string{"id": id}, &v)
	return
}
func (c *Client) Generate(ctx context.Context, in GenerateRequest) (v Generation, err error) {
	err = c.Do(ctx, "POST", "api/ai/generate", in, &v)
	return
}
func (c *Client) Workflows(ctx context.Context) (v []Workflow, err error) {
	err = c.Do(ctx, "GET", "api/workflows", nil, &v)
	return
}
func (c *Client) Webhooks(ctx context.Context) ([]Webhook, error) {
	var v struct{ Webhooks []Webhook }
	err := c.Do(ctx, "GET", "api/webhooks", nil, &v)
	return v.Webhooks, err
}
