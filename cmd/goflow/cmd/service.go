package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/nuulab/goflow/internal/app"
	"github.com/nuulab/goflow/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func init() {
	rootCmd.AddCommand(serverCmd)
	rootCmd.AddCommand(workerCmd)
	rootCmd.AddCommand(schedulerCmd)

	f := serverCmd.Flags()
	f.IntP("port", "p", 8080, "API port (server.port, env GOFLOW_PORT)")
	f.String("mode", app.ModeAll, "service mode: all, api, worker or scheduler (server.mode, env GOFLOW_MODE)")
	f.IntP("concurrency", "c", 5, "worker goroutines when this process runs workers (worker.concurrency)")
	f.Bool("no-mcp", false, "disable /mcp, /api/tools and /api/mcp (mcp.enabled: false)")
	f.String("mcp-mode", "gateway", "MCP tool presentation: gateway or direct (mcp.mode)")
	f.Bool("mcp-manage-tools", false, "let MCP clients create, update and delete custom tools (mcp.manage_tools)")
	f.Bool("mcp-allow-script-tools", false, "let MCP clients create script tools; needs --mcp-manage-tools (mcp.allow_script_tools)")
	f.Bool("mcp-read-only", false, "hide goflow tools that change state from MCP clients (mcp.read_only)")
	f.Bool("no-code-mode", false, "disable run_code, POST /api/tools/run and script tools (mcp.code_mode: false)")
	f.String("tools-allowed-env", "", "comma-separated env vars custom HTTP tools may read via {{env.NAME}} (tools.allowed_env, env GOFLOW_TOOLS_ALLOWED_ENV)")
	f.Bool("tools-allow-private-network", false, "let custom HTTP tools reach loopback/private addresses (tools.allow_private_network)")

	workerCmd.Flags().IntP("concurrency", "c", 5, "worker goroutines (worker.concurrency, env GOFLOW_WORKER_CONCURRENCY)")
}

// serverFlagKeys maps server/worker flags to config keys. Flags are bound
// when the command runs, so two commands can share a key.
var serverFlagKeys = map[string]string{
	"port":                        "server.port",
	"mode":                        "server.mode",
	"concurrency":                 "worker.concurrency",
	"mcp-mode":                    "mcp.mode",
	"mcp-manage-tools":            "mcp.manage_tools",
	"mcp-allow-script-tools":      "mcp.allow_script_tools",
	"mcp-read-only":               "mcp.read_only",
	"tools-allowed-env":           "tools.allowed_env",
	"tools-allow-private-network": "tools.allow_private_network",
}

func bindFlags(v *viper.Viper, fs *pflag.FlagSet, keys map[string]string) error {
	for flag, key := range keys {
		if f := fs.Lookup(flag); f != nil {
			if err := v.BindPFlag(key, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// appConfig builds the shared server config from flags, env and goflow.yaml.
func appConfig(v *viper.Viper, fs *pflag.FlagSet, mode string) (app.Config, error) {
	if err := bindFlags(v, fs, serverFlagKeys); err != nil {
		return app.Config{}, err
	}
	if mode == "" {
		mode = v.GetString("server.mode")
	}
	var schedules []app.Schedule
	if err := v.UnmarshalKey("cron.jobs", &schedules); err != nil {
		return app.Config{}, fmt.Errorf("config: cron.jobs: %w", err)
	}
	noMCP, _ := fs.GetBool("no-mcp")
	noCode, _ := fs.GetBool("no-code-mode")
	return app.Config{
		Mode:        mode,
		Port:        v.GetInt("server.port"),
		Concurrency: v.GetInt("worker.concurrency"),
		Redis: app.RedisConfig{
			Address:  v.GetString("queue.redis"),
			Password: v.GetString("queue.password"),
			Database: v.GetInt("queue.database"),
		},
		APIKey: v.GetString("api.key"),
		LLM: app.LLMConfig{
			Provider: v.GetString("llm.provider"),
			Model:    v.GetString("llm.model"),
			APIKey:   v.GetString("llm.api_key"),
			BaseURL:  v.GetString("llm.base_url"),
		},
		MaxIterations:      v.GetInt("agent.max_iterations"),
		DefaultTimeout:     v.GetDuration("agent.default_timeout"),
		Verbose:            verbose || v.GetBool("agent.verbose"),
		AllowedOrigins:     config.StringList(v, "server.cors.allowed_origins"),
		WorkspaceDir:       v.GetString("workspace.dir"),
		ConnectStore:       v.GetString("connect.store"),
		DisablePersistence: !v.GetBool("workflow.persistence"),
		DisableCron:        !v.GetBool("cron.enabled"),
		Schedules:          schedules,
		MCP: app.MCPOptions{
			Disabled:            noMCP || !v.GetBool("mcp.enabled"),
			Mode:                v.GetString("mcp.mode"),
			ManageTools:         v.GetBool("mcp.manage_tools"),
			AllowScriptTools:    v.GetBool("mcp.allow_script_tools"),
			ReadOnly:            v.GetBool("mcp.read_only"),
			DisableCodeMode:     noCode || !v.GetBool("mcp.code_mode"),
			AllowedEnv:          config.StringList(v, "tools.allowed_env"),
			AllowPrivateNetwork: v.GetBool("tools.allow_private_network"),
			UpstreamsFile:       v.GetString("mcp.upstreams_file"),
			ToolsFile:           v.GetString("mcp.tools_file"),
		},
	}, nil
}

func runService(cmd *cobra.Command, mode string) error {
	cfg, err := appConfig(viper.GetViper(), cmd.Flags(), mode)
	if err != nil {
		return err
	}
	a, err := app.New(cfg)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return a.Run(ctx)
}

var serverCmd = &cobra.Command{
	Use:   "server",
	Short: "Start the API server (with workers and scheduler)",
	Long: `Start a GoFlow server: REST and WebSocket API, MCP endpoint (/mcp) and tool
API (/api/tools), AI Gateway, workspace agent and Connect, plus queue workers
and the cron scheduler (--mode all, the default).

Set GOFLOW_DATABASE_URL for PostgreSQL or --redis for Redis/DragonflyDB.
With neither configured the queue runs in memory.
Set --api-key (or GOFLOW_API_KEY) to require "Authorization: Bearer <key>".`,
	Args: cobra.NoArgs,
	RunE: serverRunE,
}

func serverRunE(cmd *cobra.Command, args []string) error { return runService(cmd, "") }

var workerCmd = &cobra.Command{
	Use:   "worker",
	Short: "Start a job worker for PostgreSQL, Redis or DragonflyDB",
	Long: `Start a GoFlow worker that processes queued jobs from PostgreSQL
(GOFLOW_DATABASE_URL) or Redis/DragonflyDB (--redis or GOFLOW_REDIS).

Built-in job types: agent_task, ai_generate, workflow_start (see 'goflow job enqueue --help').`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runService(cmd, app.ModeWorker)
	},
}

var schedulerCmd = &cobra.Command{
	Use:   "scheduler",
	Short: "Start the cron scheduler",
	Long:  `Start the GoFlow scheduler, which runs the cron.jobs from goflow.yaml.`,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runService(cmd, app.ModeScheduler)
	},
}
