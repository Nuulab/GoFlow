package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/nuulab/goflow/internal/config"
	"github.com/nuulab/goflow/pkg/llm/openai"
	gomcp "github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/mcp/customtools"
	"github.com/nuulab/goflow/pkg/mcp/goflowtools"
	"github.com/nuulab/goflow/pkg/mcp/platform"
	"github.com/nuulab/goflow/pkg/mcp/scaffold"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func init() {
	rootCmd.AddCommand(mcpCmd)
	mcpCmd.AddCommand(mcpServeCmd, mcpNewCmd, mcpAddCmd, mcpListCmd, mcpRemoveCmd, mcpConfigCmd)

	f := mcpServeCmd.Flags()
	f.String("mode", "gateway", "tool presentation: gateway (search/describe/call_tools/run_code) or direct (one MCP tool per hub tool)")
	f.Bool("read-only", false, "hide goflow tools that change state")
	f.Bool("no-code", false, "disable run_code and script tools")
	f.Bool("manage-tools", false, "add create/update/delete custom tool tools")
	f.Bool("allow-script-tools", false, "let the model create script tools (needs --manage-tools)")
	// Shadows the global --config: here it is the upstream MCP servers file.
	f.String("config", ".goflow/mcp.json", `upstream MCP servers file ({"servers": [...]} or Claude-style {"mcpServers": {...}})`)
	f.String("tools-file", ".goflow/tools.json", "custom tool definitions store")
	f.String("tools-allowed-env", "", "comma-separated env vars custom HTTP tools may read (env GOFLOW_TOOLS_ALLOWED_ENV)")
	f.Bool("tools-allow-private-network", false, "let custom HTTP tools reach loopback/private addresses")

	mcpNewCmd.Flags().String("module", "", "Go module path (default: the name)")
	mcpNewCmd.Flags().String("description", "", "server description")
	mcpNewCmd.Flags().String("dir", "", "output directory (default: ./<name>)")

	mcpAddCmd.Flags().String("command", "", "command that starts a stdio MCP server, e.g. npx")
	mcpAddCmd.Flags().StringSlice("args", nil, "command arguments, comma-separated, e.g. -y,@modelcontextprotocol/server-github")
	mcpAddCmd.Flags().String("url", "", "Streamable HTTP MCP server URL")
	mcpAddCmd.Flags().StringArray("env", nil, "environment variable for the command, K=V (repeatable)")
	mcpAddCmd.Flags().StringArray("header", nil, "HTTP header for the URL, K=V (repeatable)")

	mcpListCmd.Flags().Bool("json", false, "print the raw JSON response")
}

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Model Context Protocol: serve GoFlow to AI clients, attach and build MCP servers",
	Long: `Model Context Protocol commands.

  serve   stdio MCP server for Claude Desktop/Code, Cursor and Codex
  new     scaffold an MCP server in Go
  add     attach an upstream MCP server to a GoFlow server
  list    list attached MCP servers
  remove  detach an MCP server
  config  print client configuration snippets

serve talks to the GoFlow server at --url / GOFLOW_URL (default
http://localhost:8080) with --api-key / GOFLOW_API_KEY.`,
}

/* ───────────────────────── serve ───────────────────────── */

var mcpServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve GoFlow over MCP on stdio",
	Long: `Run an MCP server on stdin/stdout for local AI clients. Its "goflow" tools
call the GoFlow server's REST API; upstream MCP servers from --config and
custom tools from --tools-file join the same tool hub.

Only MCP protocol messages are written to stdout; logs go to stderr.`,
	Example: `  claude mcp add goflow -e GOFLOW_URL=http://localhost:8080 -e GOFLOW_API_KEY=$GOFLOW_API_KEY -- goflow mcp serve
  goflow mcp serve --read-only --mode direct`,
	Args: cobra.NoArgs,
	RunE: serveRunE,
}

// serveRunE runs the stdio MCP server.
func serveRunE(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p, err := buildServePlatform(ctx, cmd, viper.GetViper(), os.Stderr)
	if err != nil {
		return err
	}
	defer p.Close()
	srv, err := p.NewMCPServer(ctx)
	if err != nil {
		return err
	}
	if err := srv.ServeStdio(ctx); err != nil && !isCleanDisconnect(err) {
		return err
	}
	return nil
}

// isCleanDisconnect reports whether ServeStdio ended because the client
// closed stdin or the process was interrupted. The SDK reports a closed stdin
// as "server is closing: EOF" without wrapping io.EOF.
func isCleanDisconnect(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) ||
		strings.HasSuffix(err.Error(), ": EOF") || err.Error() == "EOF"
}

// serveOptions are the resolved `goflow mcp serve` settings.
type serveOptions struct {
	URL, APIKey         string
	Mode                platform.Mode
	ReadOnly, NoCode    bool
	ManageTools         bool
	AllowScriptTools    bool
	UpstreamsFile       string
	ToolsFile           string
	AllowedEnv          []string
	AllowPrivateNetwork bool
}

// flagOrConfig returns the flag value when set on the command line, otherwise
// the goflow.yaml/env value for key, otherwise the flag default.
func flagOrConfig(cmd *cobra.Command, v *viper.Viper, flag, key string) string {
	f := cmd.Flags().Lookup(flag)
	if f.Changed || key == "" || !v.IsSet(key) {
		return f.Value.String()
	}
	return v.GetString(key)
}

func flagOrConfigBool(cmd *cobra.Command, v *viper.Viper, flag, key string) bool {
	return flagOrConfig(cmd, v, flag, key) == "true"
}

func resolveServeOptions(cmd *cobra.Command, v *viper.Viper) (serveOptions, error) {
	o := serveOptions{
		URL:                 strings.TrimRight(v.GetString("api.url"), "/"),
		APIKey:              strings.TrimSpace(v.GetString("api.key")),
		Mode:                platform.Mode(strings.ToLower(flagOrConfig(cmd, v, "mode", "mcp.mode"))),
		ReadOnly:            flagOrConfigBool(cmd, v, "read-only", "mcp.read_only"),
		NoCode:              flagOrConfigBool(cmd, v, "no-code", ""),
		ManageTools:         flagOrConfigBool(cmd, v, "manage-tools", "mcp.manage_tools"),
		AllowScriptTools:    flagOrConfigBool(cmd, v, "allow-script-tools", "mcp.allow_script_tools"),
		UpstreamsFile:       flagOrConfig(cmd, v, "config", "mcp.upstreams_file"),
		ToolsFile:           flagOrConfig(cmd, v, "tools-file", "mcp.tools_file"),
		AllowedEnv:          config.SplitList(flagOrConfig(cmd, v, "tools-allowed-env", "tools.allowed_env")),
		AllowPrivateNetwork: flagOrConfigBool(cmd, v, "tools-allow-private-network", "tools.allow_private_network"),
	}
	if !cmd.Flags().Changed("no-code") && v.IsSet("mcp.code_mode") && !v.GetBool("mcp.code_mode") {
		o.NoCode = true
	}
	if o.URL == "" {
		o.URL = "http://localhost:8080"
	}
	if _, err := url.ParseRequestURI(o.URL); err != nil {
		return o, fmt.Errorf("invalid --url %q: %w", o.URL, err)
	}
	switch o.Mode {
	case platform.ModeGateway, platform.ModeDirect:
	default:
		return o, fmt.Errorf("--mode must be gateway or direct, got %q", o.Mode)
	}
	if o.ReadOnly && o.ManageTools {
		return o, errors.New("--manage-tools can't be combined with --read-only")
	}
	if o.AllowScriptTools && !o.ManageTools {
		return o, errors.New("--allow-script-tools needs --manage-tools")
	}
	return o, nil
}

// buildServePlatform assembles the stdio server's tool hub. Logs go to logw,
// never stdout.
func buildServePlatform(ctx context.Context, cmd *cobra.Command, v *viper.Viper, logw io.Writer) (*platform.Platform, error) {
	o, err := resolveServeOptions(cmd, v)
	if err != nil {
		return nil, err
	}
	logger := log.New(logw, "goflow mcp: ", log.LstdFlags)

	var store *customtools.Store
	if o.ToolsFile != "" {
		if store, err = customtools.OpenStore(o.ToolsFile); err != nil {
			logger.Printf("custom tools disabled: %v", err)
			store = nil
		}
	}
	p, err := platform.New(ctx, platform.Config{
		GoFlow: goflowtools.Config{
			BaseURL:    o.URL,
			APIKey:     o.APIKey,
			ReadOnly:   o.ReadOnly,
			HTTPClient: &http.Client{Timeout: 5 * time.Minute},
		},
		UpstreamsFile:       o.UpstreamsFile,
		CustomTools:         store,
		CustomOptions:       customtools.Options{AllowedEnv: o.AllowedEnv, AllowPrivateNetwork: o.AllowPrivateNetwork},
		Mode:                o.Mode,
		DisableCode:         o.NoCode,
		ManageTools:         o.ManageTools,
		AllowScriptMgmt:     o.AllowScriptTools,
		ConnectInBackground: true,
		OnUpstreamError: func(name string, err error) {
			logger.Printf("MCP server %q unavailable: %v", name, err)
		},
		Name:    "goflow",
		Version: gomcp.Version,
	})
	if err != nil {
		return nil, err
	}
	logger.Printf("serving %s mode over stdio; GoFlow API %s (auth: %t)", o.Mode, o.URL, o.APIKey != "")
	return p, nil
}

/* ───────────────────────── new ───────────────────────── */

var mcpNewCmd = &cobra.Command{
	Use:     "new <name>",
	Short:   "Scaffold an MCP server in Go",
	Example: `  goflow mcp new weather-mcp && cd weather-mcp && go mod tidy && go test ./...`,
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		module, _ := cmd.Flags().GetString("module")
		desc, _ := cmd.Flags().GetString("description")
		dir, _ := cmd.Flags().GetString("dir")
		if dir == "" {
			dir = name
		}
		files, err := scaffold.Write(dir, scaffold.Options{Name: name, Module: module, Description: desc})
		if err != nil {
			return err
		}
		success(fmt.Sprintf("Created %s MCP server in %s", cyan(scaffold.Title(name)), dir))
		for _, f := range files {
			fmt.Println("  " + filepath.Join(dir, f))
		}
		fmt.Println()
		fmt.Println("Next steps:")
		fmt.Printf("  cd %s\n  go mod tidy && go test ./...\n  go run .              # stdio\n  go run . -http :3333  # http://localhost:3333/mcp\n", dir)
		return nil
	},
}

/* ───────────────────────── add / list / remove ───────────────────────── */

// mcpServerRequest is the body of POST /api/mcp/servers (pkg/mcp.ServerConfig).
type mcpServerRequest struct {
	Name    string            `json:"name"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func parseKV(pairs []string, what string) (map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid --%s %q (want K=V)", what, p)
		}
		out[k] = v
	}
	return out, nil
}

func buildAddRequest(cmd *cobra.Command, name string) (mcpServerRequest, error) {
	command, _ := cmd.Flags().GetString("command")
	cargs, _ := cmd.Flags().GetStringSlice("args")
	u, _ := cmd.Flags().GetString("url")
	envs, _ := cmd.Flags().GetStringArray("env")
	headers, _ := cmd.Flags().GetStringArray("header")

	req := mcpServerRequest{Name: name, Command: command, Args: cargs, URL: u}
	switch {
	case command == "" && u == "":
		return req, errors.New("give --command (stdio server) or --url (HTTP server)")
	case command != "" && u != "":
		return req, errors.New("use either --command or --url, not both")
	case u != "" && (len(cargs) > 0 || len(envs) > 0):
		return req, errors.New("--args and --env only apply to --command servers")
	case command != "" && len(headers) > 0:
		return req, errors.New("--header only applies to --url servers")
	}
	var err error
	if req.Env, err = parseKV(envs, "env"); err != nil {
		return req, err
	}
	if req.Headers, err = parseKV(headers, "header"); err != nil {
		return req, err
	}
	return req, nil
}

var mcpAddCmd = &cobra.Command{
	Use:   "add <name> (--command C [--args a,b] [--env K=V]... | --url U [--header K=V]...)",
	Short: "Attach an MCP server to the GoFlow server",
	Example: `  goflow mcp add github --command npx --args -y,@modelcontextprotocol/server-github --env GITHUB_TOKEN=$GITHUB_TOKEN
  goflow mcp add docs --url https://mcp.example.com/mcp --header "Authorization=Bearer $TOKEN"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		req, err := buildAddRequest(cmd, args[0])
		if err != nil {
			return err
		}
		var res struct {
			Tools int    `json:"tools"`
			Error string `json:"error"`
		}
		if err := NewAPIClient().PostWithResponse("/api/mcp/servers", req, &res); err != nil {
			return err
		}
		success(fmt.Sprintf("Attached MCP server %s (%d tools)", cyan(req.Name), res.Tools))
		return nil
	},
}

var mcpListCmd = &cobra.Command{
	Use:   "list",
	Short: "List MCP servers attached to the GoFlow server",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var raw json.RawMessage
		if err := NewAPIClient().Get("/api/mcp/servers", &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		var res struct {
			Servers []struct {
				Config struct {
					Name    string   `json:"name"`
					Command string   `json:"command"`
					Args    []string `json:"args"`
					URL     string   `json:"url"`
				} `json:"config"`
				Connected bool   `json:"connected"`
				Server    string `json:"server"`
				Tools     int    `json:"tools"`
				Error     string `json:"error"`
			} `json:"servers"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return printJSON(raw, true)
		}
		if len(res.Servers) == 0 {
			fmt.Fprintln(stdout, "No MCP servers attached. Add one with: goflow mcp add <name> --command ... | --url ...")
			return nil
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tTRANSPORT\tTARGET\tTOOLS\tSTATUS")
		for _, s := range res.Servers {
			transport, target := "stdio", strings.TrimSpace(s.Config.Command+" "+strings.Join(s.Config.Args, " "))
			if s.Config.URL != "" {
				transport, target = "http", s.Config.URL
			}
			status := green("connected")
			if !s.Connected {
				status = red("disconnected")
			}
			if s.Error != "" {
				status = red("error: " + s.Error)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", s.Config.Name, transport, oneLine(target, 60), s.Tools, status)
		}
		return w.Flush()
	},
}

var mcpRemoveCmd = &cobra.Command{
	Use:     "remove <name>",
	Aliases: []string{"rm"},
	Short:   "Detach an MCP server from the GoFlow server",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := NewAPIClient().Delete("/api/mcp/servers/"+url.PathEscape(args[0]), nil); err != nil {
			return err
		}
		success(fmt.Sprintf("Removed MCP server %s", cyan(args[0])))
		return nil
	},
}

/* ───────────────────────── config ───────────────────────── */

// mcpClients lists the clients `goflow mcp config` knows.
var mcpClients = []string{"claude", "claude-code", "cursor", "codex", "openai"}

var mcpConfigCmd = &cobra.Command{
	Use:   "config <claude|claude-code|cursor|codex|openai>",
	Short: "Print MCP client configuration for this GoFlow server",
	Long: `Print a configuration snippet that connects an AI client to GoFlow, using
the configured server URL (--url / GOFLOW_URL). The API key is left as a
placeholder. The snippet goes to stdout; the file it belongs in goes to stderr.

  claude       Claude Desktop (claude_desktop_config.json, stdio via goflow mcp serve)
  claude-code  Claude Code (claude mcp add ...)
  cursor       Cursor (.cursor/mcp.json, Streamable HTTP)
  codex        Codex (~/.codex/config.toml, stdio)
  openai       OpenAI Responses API remote MCP tool`,
	Args:      cobra.ExactArgs(1),
	ValidArgs: mcpClients,
	RunE: func(cmd *cobra.Command, args []string) error {
		where, snippet, err := mcpClientConfig(args[0], viper.GetString("api.url"))
		if err != nil {
			return err
		}
		if where != "" {
			fmt.Fprintln(os.Stderr, "# "+where)
		}
		fmt.Fprint(stdout, snippet)
		return nil
	},
}

// mcpClientConfig returns where a snippet goes and the snippet itself.
func mcpClientConfig(client, baseURL string) (string, string, error) {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	mcpURL := baseURL + "/mcp"
	const key = "<GOFLOW_API_KEY>"

	switch strings.ToLower(client) {
	case "claude", "claude-desktop":
		return "claude_desktop_config.json", fmt.Sprintf(`{
  "mcpServers": {
    "goflow": {
      "command": "goflow",
      "args": ["mcp", "serve"],
      "env": { "GOFLOW_URL": %q, "GOFLOW_API_KEY": %q }
    }
  }
}
`, baseURL, key), nil
	case "claude-code":
		return "run in a terminal", fmt.Sprintf(`# Local stdio bridge (talks to your GoFlow server's REST API)
claude mcp add goflow -e GOFLOW_URL=%s -e GOFLOW_API_KEY=$GOFLOW_API_KEY -- goflow mcp serve

# …or connect straight to the HTTP endpoint
claude mcp add --transport http goflow %s --header "Authorization: Bearer $GOFLOW_API_KEY"
`, baseURL, mcpURL), nil
	case "cursor":
		return ".cursor/mcp.json", fmt.Sprintf(`{
  "mcpServers": {
    "goflow": {
      "url": %q,
      "headers": { "Authorization": "Bearer %s" }
    }
  }
}
`, mcpURL, key), nil
	case "codex":
		return "~/.codex/config.toml", fmt.Sprintf(`[mcp_servers.goflow]
command = "goflow"
args = ["mcp", "serve"]
env = { GOFLOW_URL = %q, GOFLOW_API_KEY = %q }
`, baseURL, key), nil
	case "openai":
		note := "openai.ts"
		if u, err := url.Parse(baseURL); err == nil && (u.Scheme != "https" || isLocalHost(u.Hostname())) {
			note += " (remote MCP needs a public HTTPS URL for your GoFlow server; set --url)"
		}
		return note, fmt.Sprintf(`const response = await openai.responses.create({
  model: '%s',
  tools: [{
    type: 'mcp',
    server_label: 'goflow',
    server_url: '%s',
    headers: { Authorization: `+"`Bearer ${process.env.GOFLOW_API_KEY}`"+` },
    require_approval: 'never',
  }],
  input: 'How many jobs failed in the last hour? Retry them.',
});
`, openai.DefaultModel, mcpURL), nil
	}
	return "", "", fmt.Errorf("unknown client %q (use one of: %s)", client, strings.Join(mcpClients, ", "))
}

func isLocalHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".local")
}
