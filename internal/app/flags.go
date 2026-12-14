package app

import (
	"flag"
	"strconv"
	"strings"

	"github.com/nuulab/goflow/internal/config"
)

// ParseFlags defines the standalone server flags on fs, parses args and
// returns the config. Flags win over environment variables (read with getenv),
// which win over defaults. mode, when non-empty, fixes the mode and omits -mode.
func ParseFlags(fs *flag.FlagSet, args []string, getenv func(string) string, fixedMode string) (Config, error) {
	env := func(name, def string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return def
	}
	envInt := func(name string, def int) int {
		if v, err := strconv.Atoi(getenv(name)); err == nil {
			return v
		}
		return def
	}
	envBool := func(name string) bool {
		b, _ := strconv.ParseBool(getenv(name))
		return b
	}

	mode := &fixedMode
	if fixedMode == "" {
		mode = fs.String("mode", env("GOFLOW_MODE", ModeAll), "service mode: all, api, worker, scheduler (env GOFLOW_MODE)")
	}
	port := fs.Int("port", envInt("GOFLOW_PORT", 8080), "API port (env GOFLOW_PORT)")
	redis := fs.String("redis", env("GOFLOW_REDIS", ""), "Redis/DragonflyDB address; empty uses an in-memory queue (env GOFLOW_REDIS)")
	concurrency := fs.Int("concurrency", envInt("GOFLOW_WORKER_CONCURRENCY", 5), "worker goroutines (env GOFLOW_WORKER_CONCURRENCY)")
	verbose := fs.Bool("verbose", envBool("GOFLOW_VERBOSE"), "verbose logging")
	apiKey := fs.String("api-key", getenv("GOFLOW_API_KEY"), "require this bearer token on the API (env GOFLOW_API_KEY)")
	noMCP := fs.Bool("no-mcp", envBool("GOFLOW_NO_MCP"), "disable /mcp, /api/tools and /api/mcp")
	mcpMode := fs.String("mcp-mode", env("GOFLOW_MCP_MODE", "gateway"), "MCP tool presentation: gateway or direct (env GOFLOW_MCP_MODE)")
	manage := fs.Bool("mcp-manage-tools", envBool("GOFLOW_MCP_MANAGE_TOOLS"), "let MCP clients create, update and delete custom tools")
	scripts := fs.Bool("mcp-allow-script-tools", envBool("GOFLOW_MCP_ALLOW_SCRIPT_TOOLS"), "let MCP clients create script tools (needs -mcp-manage-tools)")
	readOnly := fs.Bool("mcp-read-only", envBool("GOFLOW_MCP_READ_ONLY"), "hide goflow tools that change state from MCP clients")
	noCode := fs.Bool("no-code-mode", envBool("GOFLOW_NO_CODE_MODE"), "disable run_code, POST /api/tools/run and script tools")
	allowedEnv := fs.String("tools-allowed-env", getenv("GOFLOW_TOOLS_ALLOWED_ENV"), "comma-separated env vars custom HTTP tools may read via {{env.NAME}} (env GOFLOW_TOOLS_ALLOWED_ENV)")
	privateNet := fs.Bool("tools-allow-private-network", envBool("GOFLOW_TOOLS_ALLOW_PRIVATE_NETWORK"), "let custom HTTP tools reach loopback/private addresses")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	return Config{
		Mode:        strings.ToLower(*mode),
		Port:        *port,
		Redis:       RedisConfig{Address: *redis, Password: getenv("GOFLOW_REDIS_PASSWORD"), Database: envInt("GOFLOW_REDIS_DATABASE", 0)},
		Concurrency: *concurrency,
		Verbose:     *verbose,
		APIKey:      strings.TrimSpace(*apiKey),
		LLM: LLMConfig{
			Provider: getenv("GOFLOW_LLM_PROVIDER"), BaseURL: getenv("GOFLOW_LLM_BASE_URL"), APIKey: getenv("GOFLOW_LLM_API_KEY"),
			Model: getenv("GOFLOW_LLM_MODEL"),
		},
		MCP: MCPOptions{
			Disabled:            *noMCP,
			Mode:                *mcpMode,
			ManageTools:         *manage,
			AllowScriptTools:    *scripts,
			ReadOnly:            *readOnly,
			DisableCodeMode:     *noCode,
			AllowedEnv:          config.SplitList(*allowedEnv),
			AllowPrivateNetwork: *privateNet,
		},
	}, nil
}

// Banner is printed by the server binaries on startup (to stderr).
const Banner = `
   ____       _____ _
  / ___| ___ |  ___| | _____      __
 | |  _ / _ \| |_  | |/ _ \ \ /\ / /
 | |_| | (_) |  _| | | (_) \ V  V /
  \____|\___/|_|   |_|\___/ \_/\_/

  AI Orchestration Framework

`
