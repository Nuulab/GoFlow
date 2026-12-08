// Package mcp is a compatibility layer for GoFlow's original MCP client.
//
// Deprecated: use github.com/nuulab/goflow/pkg/mcp, which implements the full
// protocol (initialize handshake, pagination, stdio and Streamable HTTP) on the
// official MCP Go SDK, and adds MCP servers, the tool hub and code mode. This
// package now delegates to it; the non-standard WebSocket transport was removed.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	gomcp "github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/tools"
)

// Client connects to an MCP server and exposes its tools.
type Client struct {
	cfg   Config
	mu    sync.RWMutex
	inner *gomcp.Client
	tools []Tool
}

// Tool represents an MCP tool.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"inputSchema"`
}

// Config configures an MCP client.
type Config struct {
	Name      string
	Transport TransportConfig
}

// TransportConfig specifies transport settings.
type TransportConfig struct {
	// Type is "http" (Streamable HTTP, also accepted as "sse") or "stdio".
	Type    string
	URL     string
	Headers map[string]string
	Timeout time.Duration
	// Command and Args start a stdio server (Type "stdio").
	Command string
	Args    []string
	Env     map[string]string
}

// New validates the configuration. Call Connect to open the session.
func New(cfg Config) (*Client, error) {
	switch strings.ToLower(cfg.Transport.Type) {
	case "http", "sse", "streamable-http", "":
		if cfg.Transport.URL == "" {
			return nil, errors.New("mcp: URL is required for http transport")
		}
	case "stdio":
		if cfg.Transport.Command == "" {
			return nil, errors.New("mcp: Command is required for stdio transport")
		}
	case "ws", "websocket":
		return nil, errors.New("mcp: the WebSocket transport is not part of the MCP specification; use http or stdio")
	default:
		return nil, fmt.Errorf("mcp: unsupported transport %q", cfg.Transport.Type)
	}
	if cfg.Name == "" {
		cfg.Name = "mcp"
	}
	return &Client{cfg: cfg}, nil
}

// Connect performs the MCP initialize handshake and loads the tool list.
func (c *Client) Connect(ctx context.Context) error {
	t := c.cfg.Transport
	sc := gomcp.ServerConfig{Name: c.cfg.Name, Timeout: t.Timeout}
	if strings.EqualFold(t.Type, "stdio") {
		sc.Command, sc.Args, sc.Env = t.Command, t.Args, t.Env
	} else {
		sc.URL, sc.Headers = t.URL, t.Headers
	}
	inner, err := gomcp.Connect(ctx, sc)
	if err != nil {
		return err
	}
	list, err := inner.ListTools(ctx, true)
	if err != nil {
		_ = inner.Close()
		return err
	}
	out := make([]Tool, len(list))
	for i, tl := range list {
		schema, _ := json.Marshal(tl.InputSchema)
		out[i] = Tool{Name: tl.Name, Description: tl.Description, Parameters: schema}
	}
	c.mu.Lock()
	c.inner, c.tools = inner, out
	c.mu.Unlock()
	return nil
}

// Tools returns the tools loaded by Connect.
func (c *Client) Tools() []Tool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]Tool(nil), c.tools...)
}

// Call invokes a tool and returns its text (or JSON-encoded structured) result.
func (c *Client) Call(ctx context.Context, toolName string, args any) (string, error) {
	c.mu.RLock()
	inner := c.inner
	c.mu.RUnlock()
	if inner == nil {
		return "", errors.New("mcp: not connected; call Connect first")
	}
	res, err := inner.CallTool(ctx, toolName, args)
	if err != nil {
		return "", err
	}
	if res.IsError {
		return "", errors.New(res.Text)
	}
	if res.Text != "" {
		return res.Text, nil
	}
	return string(res.JSON()), nil
}

// Close ends the session.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inner == nil {
		return nil
	}
	err := c.inner.Close()
	c.inner = nil
	return err
}

// Name returns the client's name.
func (c *Client) Name() string { return c.cfg.Name }

// ToGoFlowTool wraps an MCP tool for use with GoFlow agents.
func (c *Client) ToGoFlowTool(mcpTool Tool) *GoFlowTool {
	return &GoFlowTool{
		name:        c.cfg.Name + "." + mcpTool.Name,
		description: mcpTool.Description,
		client:      c,
		mcpName:     mcpTool.Name,
	}
}

// RegisterTools adds every loaded tool to a GoFlow registry as "<name>_<tool>".
func (c *Client) RegisterTools(reg *tools.Registry) error {
	for _, t := range c.Tools() {
		if err := reg.Register(c.ToGoFlowTool(t).Tool()); err != nil {
			return err
		}
	}
	return nil
}

// GoFlowTool wraps an MCP tool for use with GoFlow agents.
type GoFlowTool struct {
	name        string
	description string
	client      *Client
	mcpName     string
}

func (t *GoFlowTool) Name() string        { return t.name }
func (t *GoFlowTool) Description() string { return t.description }

// Execute calls the tool with a JSON object input (non-JSON input is sent as {"input": ...}).
func (t *GoFlowTool) Execute(ctx context.Context, input string) (string, error) {
	var args any
	if err := json.Unmarshal([]byte(input), &args); err != nil {
		args = map[string]any{"input": input}
	}
	return t.client.Call(ctx, t.mcpName, args)
}

// Tool converts the wrapper into a *tools.Tool for a GoFlow registry. Dots in
// the name are replaced with underscores, which every LLM provider accepts.
func (t *GoFlowTool) Tool() *tools.Tool {
	return &tools.Tool{
		Name:        strings.ReplaceAll(t.name, ".", "_"),
		Description: t.description,
		Parameters:  tools.Schema{Type: "object", Properties: map[string]tools.Property{}},
		Execute:     t.Execute,
	}
}
