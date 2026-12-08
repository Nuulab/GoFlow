package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	gomcp "github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/mcp/customtools"
	"github.com/nuulab/goflow/pkg/mcp/goflowtools"
	"github.com/nuulab/goflow/pkg/mcp/platform"
	"github.com/nuulab/goflow/pkg/mcp/toolhub"
	"github.com/nuulab/goflow/pkg/memory/memtools"
	"github.com/nuulab/goflow/pkg/tools"
)

// MCPConfig enables the MCP endpoint (/mcp), the tool API (/api/tools),
// custom tool management (/api/tools/definitions) and upstream MCP server
// management (/api/mcp/servers).
type MCPConfig struct {
	// Mode is platform.ModeGateway (default) or platform.ModeDirect.
	Mode platform.Mode
	// UpstreamsFile persists upstream MCP servers. Default ".goflow/mcp.json".
	UpstreamsFile string
	// ToolsFile persists custom tool definitions. Default ".goflow/tools.json".
	ToolsFile string
	// CustomTools configures custom-tool guardrails (env and host allow-lists, private network).
	CustomTools customtools.Options
	// ManageTools exposes create/update/delete custom-tool tools over MCP.
	ManageTools bool
	// AllowScriptTools lets MCP clients create script tools (requires ManageTools).
	AllowScriptTools bool
	// DisableCodeMode turns off run_code, POST /api/tools/run and script tools.
	DisableCodeMode bool
	// ReadOnly hides goflow tools that change state from MCP clients.
	ReadOnly bool
}

// Platform returns the MCP tool platform once the handler has been built.
func (s *Server) Platform() *platform.Platform { return s.mcpPlatform }

// registerMCPRoutes builds the tool platform and mounts its routes.
func (s *Server) registerMCPRoutes(mux *http.ServeMux, self http.Handler) {
	cfg := s.mcpConfig
	if cfg == nil {
		return
	}
	upstreams := orDefault(cfg.UpstreamsFile, ".goflow/mcp.json")
	store, err := customtools.OpenStore(orDefault(cfg.ToolsFile, ".goflow/tools.json"))
	if err != nil {
		log.Printf("goflow: custom tools disabled: %v", err)
		store = nil
	}
	registries := map[string]*tools.Registry{}
	if s.registry != nil && len(s.registry.List()) > 0 {
		registries["server"] = s.registry
	}
	p, err := platform.New(context.Background(), platform.Config{
		GoFlow: goflowtools.Config{
			BaseURL:    "http://goflow.internal",
			APIKey:     s.apiKey,
			HTTPClient: goflowtools.InProcess(self),
			ReadOnly:   cfg.ReadOnly,
		},
		Registries:          registries,
		UpstreamsFile:       upstreams,
		CustomTools:         store,
		CustomOptions:       cfg.CustomTools,
		Mode:                cfg.Mode,
		DisableCode:         cfg.DisableCodeMode,
		ManageTools:         cfg.ManageTools,
		AllowScriptMgmt:     cfg.AllowScriptTools,
		ConnectInBackground: true,
		OnUpstreamError: func(name string, err error) {
			log.Printf("goflow: MCP server %q unavailable: %v", name, err)
		},
		Name:    "goflow",
		Version: gomcp.Version,
	})
	if err != nil {
		log.Printf("goflow: MCP disabled: %v", err)
		return
	}
	mcpServer, err := p.NewMCPServer(context.Background())
	if err != nil {
		log.Printf("goflow: MCP disabled: %v", err)
		return
	}
	s.mcpPlatform = p
	if s.memory != nil {
		if err := p.Hub.Add(memtools.New(s.memory, memtools.Config{})); err != nil {
			log.Printf("goflow: memory tools disabled: %v", err)
		}
	}

	mux.Handle("/mcp", mcpServer.Handler(nil))

	toolAPI := http.StripPrefix("/api", toolhub.Handler(p.Hub, p.Runner()))
	mux.HandleFunc("/api/tools", s.corsMiddleware(toolAPI.ServeHTTP))
	mux.HandleFunc("/api/tools/", s.corsMiddleware(toolAPI.ServeHTTP))
	if p.Custom != nil {
		defs := http.StripPrefix("/api/tools", customtools.Handler(p.Custom))
		mux.HandleFunc("/api/tools/definitions", s.corsMiddleware(defs.ServeHTTP))
		mux.HandleFunc("/api/tools/definitions/", s.corsMiddleware(defs.ServeHTTP))
	}
	mux.HandleFunc("/api/mcp/servers", s.corsMiddleware(s.handleMCPServers))
	mux.HandleFunc("/api/mcp/servers/", s.corsMiddleware(s.handleMCPServer))
}

// handleMCPServers lists (GET) or attaches (POST) upstream MCP servers.
func (s *Server) handleMCPServers(w http.ResponseWriter, r *http.Request) {
	p := s.mcpPlatform
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"servers": p.Upstreams(r.Context())})
	case http.MethodPost:
		var cfg gomcp.ServerConfig
		if err := decodeServerConfig(http.MaxBytesReader(w, r.Body, 64<<10), &cfg); err != nil {
			writeError(w, http.StatusBadRequest, "invalid server config: "+err.Error())
			return
		}
		if err := cfg.Validate(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := p.AddUpstream(r.Context(), cfg); err != nil {
			status := http.StatusBadGateway
			if strings.Contains(err.Error(), "already exists") {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
			return
		}
		for _, u := range p.Upstreams(r.Context()) {
			if u.Config.Name == cfg.Name {
				writeJSON(w, http.StatusCreated, u)
				return
			}
		}
		writeJSON(w, http.StatusCreated, map[string]string{"name": cfg.Name})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleMCPServer detaches an upstream MCP server: DELETE /api/mcp/servers/{name}.
func (s *Server) handleMCPServer(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/mcp/servers/")
	if r.Method != http.MethodDelete || name == "" || strings.Contains(name, "/") {
		writeError(w, http.StatusMethodNotAllowed, "use DELETE /api/mcp/servers/{name}")
		return
	}
	if !s.mcpPlatform.RemoveUpstream(name) {
		writeError(w, http.StatusNotFound, "mcp server not found: "+name)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed", "name": name})
}

// serverConfigFields are the JSON keys POST /api/mcp/servers accepts. The
// API is strict so typos fail loudly; config files stay lenient.
var serverConfigFields = map[string]bool{
	"name": true, "command": true, "args": true, "env": true, "dir": true,
	"url": true, "headers": true, "timeout": true,
}

func decodeServerConfig(r io.Reader, cfg *gomcp.ServerConfig) error {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return err
	}
	for k := range raw {
		if !serverConfigFields[k] {
			return fmt.Errorf("json: unknown field %q", k)
		}
	}
	data, _ := json.Marshal(raw)
	return json.Unmarshal(data, cfg)
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
