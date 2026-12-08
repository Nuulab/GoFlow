package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/mcp/customtools"
)

func newMCPServer(t *testing.T) (*httptest.Server, *api.Server) {
	t.Helper()
	dir := t.TempDir()
	s := api.NewServer(api.Config{
		APIKey: "secret-key",
		MCP: &api.MCPConfig{
			UpstreamsFile: filepath.Join(dir, "mcp.json"),
			ToolsFile:     filepath.Join(dir, "tools.json"),
			ManageTools:   true,
			CustomTools:   customtools.Options{AllowPrivateNetwork: true},
		},
	})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = s.Stop(context.Background())
	})
	return ts, s
}

func request(t *testing.T, method, url, key, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewBufferString(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestAPIKeyAuth(t *testing.T) {
	ts, _ := newMCPServer(t)
	if code, _ := request(t, "GET", ts.URL+"/health", "", ""); code != 200 {
		t.Fatalf("/health must stay public, got %d", code)
	}
	if code, body := request(t, "GET", ts.URL+"/api/agents", "", ""); code != 401 || !strings.Contains(body, "unauthorized") {
		t.Fatalf("missing key: %d %s", code, body)
	}
	if code, _ := request(t, "GET", ts.URL+"/api/agents", "wrong", ""); code != 401 {
		t.Fatalf("wrong key: %d", code)
	}
	if code, _ := request(t, "GET", ts.URL+"/api/agents", "secret-key", ""); code != 200 {
		t.Fatalf("valid key: %d", code)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/api/agents", nil)
	req.Header.Set("X-API-Key", "secret-key")
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 200 {
		t.Fatalf("X-API-Key header: %d", resp.StatusCode)
	}
	if code, _ := request(t, "OPTIONS", ts.URL+"/api/agents", "", ""); code != http.StatusNoContent {
		t.Fatalf("CORS preflight must not require auth: %d", code)
	}
}

func TestToolAPIAndCustomTools(t *testing.T) {
	ts, _ := newMCPServer(t)
	code, body := request(t, "GET", ts.URL+"/api/tools?q=queue+stats", "secret-key", "")
	if code != 200 || !strings.Contains(body, "goflow.queue_stats") {
		t.Fatalf("search: %d %s", code, body)
	}
	code, body = request(t, "POST", ts.URL+"/api/tools/goflow.health/call", "secret-key", `{}`)
	if code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("in-process call to /health: %d %s", code, body)
	}

	def := `{"name":"server_health","description":"Health of this server","kind":"http","http":{"url":"` + ts.URL + `/health","select":["status"]}}`
	if code, body := request(t, "POST", ts.URL+"/api/tools/definitions", "secret-key", def); code != 201 {
		t.Fatalf("create definition: %d %s", code, body)
	}
	code, body = request(t, "POST", ts.URL+"/api/tools/batch", "secret-key",
		`{"calls":[{"id":"a","tool":"custom.server_health"},{"id":"b","tool":"goflow.agents_list"}]}`)
	if code != 200 || !strings.Contains(body, `"output":"ok"`) {
		t.Fatalf("batch: %d %s", code, body)
	}
	code, body = request(t, "POST", ts.URL+"/api/tools/run", "secret-key",
		`{"code":"const h = await tools.custom.server_health(); return h + '!'"}`)
	if code != 200 || !strings.Contains(body, `"result":"ok!"`) {
		t.Fatalf("run: %d %s", code, body)
	}
}

func TestMCPEndpointAndUpstreams(t *testing.T) {
	ts, _ := newMCPServer(t)
	ctx := context.Background()

	if _, err := mcp.Connect(ctx, mcp.ServerConfig{Name: "gf", URL: ts.URL + "/mcp"}); err == nil {
		t.Fatal("/mcp must require the API key")
	}
	c, err := mcp.Connect(ctx, mcp.ServerConfig{Name: "gf", URL: ts.URL + "/mcp", Headers: map[string]string{"Authorization": "Bearer secret-key"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	list, _ := c.ListTools(ctx, false)
	names := map[string]bool{}
	for _, tl := range list {
		names[tl.Name] = true
	}
	for _, want := range []string{"search_tools", "describe_tools", "call_tools", "run_code", "create_custom_tool"} {
		if !names[want] {
			t.Errorf("missing MCP tool %s (have %v)", want, names)
		}
	}
	res, err := c.CallTool(ctx, "call_tools", map[string]any{"calls": []map[string]any{
		{"tool": "goflow.health", "select": []string{"status"}},
	}})
	if err != nil || !strings.Contains(string(res.JSON()), `"output":"ok"`) {
		t.Fatalf("call_tools via /mcp: %v %s", err, res.JSON())
	}

	// Attach an upstream MCP server over REST, then reach its tools through the gateway.
	up := mcp.NewServer("dice", "1", nil)
	mcp.AddTool(up, "roll", "Roll a die", func(context.Context, struct{}) (map[string]int, error) { return map[string]int{"value": 4}, nil })
	upstream := httptest.NewServer(up.Handler(nil))
	defer upstream.Close()

	code, body := request(t, "POST", ts.URL+"/api/mcp/servers", "secret-key", `{"name":"dice","url":"`+upstream.URL+`"}`)
	if code != 201 {
		t.Fatalf("attach upstream: %d %s", code, body)
	}
	if code, body := request(t, "POST", ts.URL+"/api/mcp/servers", "secret-key", `{"name":"typo","url":"`+upstream.URL+`","timout":"5s"}`); code != 400 || !strings.Contains(body, "timout") {
		t.Fatalf("unknown field: %d %s", code, body)
	}
	if code, body := request(t, "POST", ts.URL+"/api/mcp/servers", "secret-key", `{"name":"slow","url":"`+upstream.URL+`","timeout":"nope"}`); code != 400 {
		t.Fatalf("bad timeout: %d %s", code, body)
	}
	if code, _ := request(t, "POST", ts.URL+"/api/mcp/servers", "secret-key", `{"name":"dice","url":"`+upstream.URL+`"}`); code != 409 {
		t.Fatalf("duplicate upstream: %d", code)
	}
	res, err = c.CallTool(ctx, "call_tools", map[string]any{"calls": []map[string]any{{"tool": "dice.roll"}}})
	if err != nil || !strings.Contains(string(res.JSON()), `"value":4`) {
		t.Fatalf("upstream tool via gateway: %v %s", err, res.JSON())
	}
	code, body = request(t, "GET", ts.URL+"/api/mcp/servers", "secret-key", "")
	var listed struct {
		Servers []struct {
			Tools int `json:"tools"`
		} `json:"servers"`
	}
	_ = json.Unmarshal([]byte(body), &listed)
	if code != 200 || len(listed.Servers) != 1 || listed.Servers[0].Tools != 1 {
		t.Fatalf("list upstreams: %d %s", code, body)
	}
	if code, _ := request(t, "DELETE", ts.URL+"/api/mcp/servers/dice", "secret-key", ""); code != 200 {
		t.Fatalf("remove upstream: %d", code)
	}
	if code, _ := request(t, "DELETE", ts.URL+"/api/mcp/servers/dice", "secret-key", ""); code != 404 {
		t.Fatalf("remove missing upstream: %d", code)
	}
}
