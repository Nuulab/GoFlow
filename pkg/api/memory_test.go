package api_test

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/memory"
)

func TestMemoryRoutesAndTools(t *testing.T) {
	dir := t.TempDir()
	s := api.NewServer(api.Config{
		APIKey: "k",
		Memory: memory.New(memory.Config{Store: memory.NewInMemoryStore()}),
		MCP: &api.MCPConfig{
			UpstreamsFile: filepath.Join(dir, "mcp.json"),
			ToolsFile:     filepath.Join(dir, "tools.json"),
		},
	})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	defer s.Stop(context.Background())

	if code, _ := request(t, "POST", ts.URL+"/api/memory/memories", "", `{"text":"x","user_id":"u1"}`); code != 401 {
		t.Fatalf("memory API must require auth, got %d", code)
	}
	code, body := request(t, "POST", ts.URL+"/api/memory/memories", "k", `{"text":"Ada prefers dark mode","user_id":"u1"}`)
	if code != 200 && code != 201 {
		t.Fatalf("add: %d %s", code, body)
	}
	code, body = request(t, "POST", ts.URL+"/api/memory/search", "k", `{"query":"dark mode","user_id":"u1"}`)
	if code != 200 || !strings.Contains(body, "dark mode") {
		t.Fatalf("search: %d %s", code, body)
	}
	code, body = request(t, "GET", ts.URL+"/api/tools?q=memory+search", "k", "")
	if code != 200 || !strings.Contains(body, "memory.memory_search") {
		t.Fatalf("memory tools not in hub: %d %s", code, body)
	}

	c, err := mcp.Connect(context.Background(), mcp.ServerConfig{Name: "gf", URL: ts.URL + "/mcp", Headers: map[string]string{"Authorization": "Bearer k"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	res, err := c.CallTool(context.Background(), "call_tools", map[string]any{"calls": []map[string]any{
		{"tool": "memory.memory_search", "args": map[string]any{"query": "dark", "user_id": "u1"}},
	}})
	if err != nil || !strings.Contains(string(res.JSON()), "dark mode") {
		t.Fatalf("memory via MCP gateway: %v %s", err, res.JSON())
	}
}
