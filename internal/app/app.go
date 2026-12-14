// Package app wires a GoFlow server process: LLM and AI Gateway from the
// environment, Connect, the workspace agent, the queue (PostgreSQL, Redis/DragonflyDB or
// in-memory), workers, the workflow engine and cron scheduler, the REST/MCP
// API with API-key auth, and graceful shutdown.
//
// Both `goflow server|worker|scheduler` and the standalone cmd/server binary
// use it, so every entry point serves the same API.
package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/console"
	"github.com/nuulab/goflow/pkg/factory"
	"github.com/nuulab/goflow/pkg/harness"
	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/postgres"
	"github.com/nuulab/goflow/pkg/queue/pgqueue"
	"github.com/nuulab/goflow/pkg/trace"
	"github.com/nuulab/goflow/pkg/webhook"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/connect"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/mcp/customtools"
	"github.com/nuulab/goflow/pkg/mcp/platform"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/workflow"
	"github.com/nuulab/goflow/pkg/workflowkit"
	"github.com/nuulab/goflow/pkg/workspace"
	"github.com/redis/go-redis/v9"
)

// Process modes.
const (
	ModeAll       = "all"       // API + worker + scheduler
	ModeAPI       = "api"       // REST/WebSocket/MCP API only
	ModeWorker    = "worker"    // queue worker only (needs a shared queue)
	ModeScheduler = "scheduler" // cron scheduler only
)

// Config configures an App. Zero values get the defaults noted per field.
type Config struct {
	// Mode is ModeAll (default), ModeAPI, ModeWorker or ModeScheduler.
	Mode string
	// Port for the API server. Default 8080.
	Port int
	// Listener, when set, is used instead of listening on Port (tests).
	Listener net.Listener
	// Redis configures Redis/DragonflyDB. Without GOFLOW_DATABASE_URL or Address we use an in-memory
	// queue (jobs are lost on restart and workers must run in this process).
	Redis RedisConfig
	// Concurrency is the number of worker goroutines. Default 5.
	Concurrency int
	// WorkerID identifies this worker in DLQ entries and events. Default hostname.
	WorkerID string
	// APIKey, when set, is required as "Authorization: Bearer <key>" on the API.
	APIKey string
	// LLM selects the default chat model (see NewLLM). Without one, a stub
	// model is used so the server still starts.
	LLM LLMConfig
	// Agent settings.
	MaxIterations  int           // default 10
	DefaultTimeout time.Duration // default 5m
	Verbose        bool
	AllowedOrigins []string // CORS; default ["*"]
	// WorkspaceDir is the workspace agent's root. Default ".".
	WorkspaceDir string
	// ConnectStore persists Connect connectors. Default ".goflow/connect.json".
	ConnectStore string
	// DisablePersistence skips workflow persistence in Redis and PostgreSQL.
	DisablePersistence bool
	// DisableCron skips the cron scheduler even in ModeAll/ModeScheduler.
	DisableCron bool
	// Schedules are cron entries added at startup.
	Schedules []Schedule
	// MCP configures /mcp, /api/tools and /api/mcp.
	MCP MCPOptions
	// ShutdownTimeout bounds graceful shutdown. Default 10s.
	ShutdownTimeout time.Duration
	// Log receives startup and job logs. Default: stderr.
	Log io.Writer
}

// RedisConfig addresses Redis or DragonflyDB.
type RedisConfig struct {
	Address  string
	Password string
	Database int
}

// Schedule runs a registered workflow on a cron expression.
type Schedule struct {
	ID       string         `mapstructure:"id" json:"id"`
	Workflow string         `mapstructure:"workflow" json:"workflow"`
	Schedule string         `mapstructure:"schedule" json:"schedule"`
	Input    map[string]any `mapstructure:"input" json:"input,omitempty"`
}

// MCPOptions configure the MCP endpoint and tool API. MCP is on by default.
type MCPOptions struct {
	Disabled            bool
	Mode                string // gateway (default) or direct
	ManageTools         bool
	AllowScriptTools    bool
	ReadOnly            bool
	DisableCodeMode     bool
	AllowedEnv          []string // env vars custom HTTP tools may read
	AllowPrivateNetwork bool
	UpstreamsFile       string // default .goflow/mcp.json
	ToolsFile           string // default .goflow/tools.json
}

// APIConfig converts the options to the api package's config (nil when disabled).
func (o MCPOptions) APIConfig() (*api.MCPConfig, error) {
	if o.Disabled {
		return nil, nil
	}
	mode := platform.Mode(strings.ToLower(strings.TrimSpace(o.Mode)))
	switch mode {
	case "":
		mode = platform.ModeGateway
	case platform.ModeGateway, platform.ModeDirect:
	default:
		return nil, fmt.Errorf("mcp mode must be gateway or direct, got %q", o.Mode)
	}
	return &api.MCPConfig{
		Mode:          mode,
		UpstreamsFile: o.UpstreamsFile,
		ToolsFile:     o.ToolsFile,
		CustomTools: customtools.Options{
			AllowedEnv:          o.AllowedEnv,
			AllowPrivateNetwork: o.AllowPrivateNetwork,
		},
		ManageTools:      o.ManageTools,
		AllowScriptTools: o.AllowScriptTools,
		DisableCodeMode:  o.DisableCodeMode,
		ReadOnly:         o.ReadOnly,
	}, nil
}

// App is a wired GoFlow process. Build it with New, optionally add workflows
// and job handlers, then call Run.
type App struct {
	db          *postgres.Store
	Config      Config
	LLM         core.LLM
	LLMProvider string // normalized provider name or "stub"
	Gateway     *gateway.Gateway
	Connect     *connect.Manager
	Workspace   *workspace.Agent // nil when not serving the API or on init failure
	Registry    *tools.Registry
	Engine      *workflow.Engine
	Cron        *workflow.Cron // nil unless the scheduler runs
	Queue       queue.Queue
	MemoryQueue bool // Queue is in-process (no Redis)
	DLQ         *queue.DLQ
	EventStore  *queue.EventStore
	Worker      *queue.Worker      // nil unless workers run in this process
	Server      *api.Server        // nil unless the API runs
	Memory      memory.Memory      // long-term memory; nil when disabled
	Traces      *trace.MemoryStore // recent traces; nil when GOFLOW_TRACING=off
	Factory     *factory.Factory   // software factory; nil when GOFLOW_FACTORY=off
	// WorkflowKit serves end-user workflows at /api/workflow-kit; nil when
	// GOFLOW_WORKFLOW_KIT=off or the API doesn't run in this process.
	WorkflowKit *workflowkit.Kit
	// Harness serves coding-agent sessions at /api/harness when GOFLOW_HARNESS=1.
	Harness *harness.Manager

	redis      *redis.Client
	log        *log.Logger
	mu         sync.Mutex
	runCtx     context.Context
	closeOnce  sync.Once
	memClose   func() error
	traceClose func()
	// factoryStoreClose releases the factory's store (the Postgres pool).
	factoryStoreClose func()

	workflows map[string]bool
	jobTypes  map[string]bool
}

// runsAPI etc. report which components the mode enables.
func runsAPI(mode string) bool       { return mode == ModeAll || mode == ModeAPI }
func runsWorker(mode string) bool    { return mode == ModeAll || mode == ModeWorker }
func runsScheduler(mode string) bool { return mode == ModeAll || mode == ModeScheduler }

func (c *Config) applyDefaults() error {
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Mode == "" {
		c.Mode = ModeAll
	}
	switch c.Mode {
	case ModeAll, ModeAPI, ModeWorker, ModeScheduler:
	default:
		return fmt.Errorf("unknown mode %q (use all, api, worker or scheduler)", c.Mode)
	}
	if c.Port == 0 {
		c.Port = 8080
	}
	if c.Concurrency <= 0 {
		c.Concurrency = 5
	}
	if c.WorkerID == "" {
		host, _ := os.Hostname()
		c.WorkerID = fmt.Sprintf("%s-%d", strings.TrimSpace(host), os.Getpid())
	}
	if c.MaxIterations <= 0 {
		c.MaxIterations = 10
	}
	if c.DefaultTimeout <= 0 {
		c.DefaultTimeout = 5 * time.Minute
	}
	if len(c.AllowedOrigins) == 0 {
		c.AllowedOrigins = []string{"*"}
	}
	if c.WorkspaceDir == "" {
		c.WorkspaceDir = "."
	}
	if c.ConnectStore == "" {
		c.ConnectStore = ".goflow/connect.json"
	}
	if c.ShutdownTimeout <= 0 {
		c.ShutdownTimeout = 10 * time.Second
	}
	if c.Log == nil {
		c.Log = os.Stderr
	}
	return nil
}

// New wires every component for cfg.Mode. It connects to Redis but starts
// nothing; call Run.
func New(cfg Config) (*App, error) {
	if err := cfg.applyDefaults(); err != nil {
		return nil, err
	}
	mcpCfg, err := cfg.MCP.APIConfig()
	if err != nil {
		return nil, err
	}
	a := &App{
		Config:    cfg,
		log:       log.New(cfg.Log, "", log.LstdFlags),
		workflows: map[string]bool{},
		jobTypes:  map[string]bool{},
	}

	// Tracing first, so every component below is traced from its first span.
	success := false
	defer func() {
		if !success {
			a.Close()
		}
	}()
	if dsn := os.Getenv("GOFLOW_DATABASE_URL"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		q, err := pgqueue.Open(ctx, dsn, pgqueue.Config{WorkerID: cfg.WorkerID})
		if err != nil {
			return nil, err
		}
		a.Queue = q
		a.db = &postgres.Store{Pool: q.Pool(), Kind: "workflow"}
		if err := a.db.Migrate(ctx); err != nil {
			return nil, err
		}
	}
	a.Traces, a.traceClose = a.setupTracing()

	// LLM and AI Gateway.
	llm, provider, err := NewLLM(cfg.LLM)
	switch {
	case errors.Is(err, ErrNoLLM):
		a.log.Printf("⚠️  %v; using a stub LLM", err)
		llm, provider = StubLLM{}, "stub"
	case err != nil:
		return nil, fmt.Errorf("llm: %w", err)
	}
	a.LLM, a.LLMProvider = llm, provider
	a.log.Printf("🧠 LLM provider: %s", provider)
	a.Gateway = gateway.NewFromEnv()
	switch provider {
	case "ollama", "azure", "bedrock", "responses", "openrouter", "vertex":
		a.Gateway.RegisterProvider(gateway.ProviderConfig{Name: provider, DefaultModels: map[string]string{"default": cfg.LLM.Model}, Factory: func(model, key string) core.LLM {
			config := cfg.LLM
			if model != "" {
				config.Model = model
			}
			if key != "" {
				config.APIKey = key
			}
			client, _, _ := NewLLM(config)
			return client
		}})
	}
	if n := len(a.Gateway.Providers()); n > 0 {
		a.log.Printf("🌐 AI Gateway: %d provider(s)", n)
	}

	// Connect (file-locked, shared with the CLI) and tools.
	if key := os.Getenv("GOFLOW_CONNECT_KEY"); key != "" {
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil {
			return nil, errors.New("invalid GOFLOW_CONNECT_KEY")
		}
		var db *postgres.Store
		if a.db != nil {
			bucket := a.db.Bucket("connect")
			db = &bucket
		}
		a.Connect, err = connect.OpenEncrypted(cfg.ConnectStore, db, raw)
		if err != nil {
			return nil, err
		}
	} else {
		a.Connect = connect.NewManager(cfg.ConnectStore)
	}
	if err := a.Connect.LoadError(); err != nil {
		a.log.Printf("⚠️  Connect store %s unreadable (changes will fail until fixed): %v", cfg.ConnectStore, err)
	}
	a.Registry = ServerRegistry()

	// Use PostgreSQL when configured, then Redis or an in-process queue.
	var persistence *workflow.Persistence
	if a.db != nil {
		if !cfg.DisablePersistence {
			persistence = workflow.NewPersistenceWithStore(*a.db)
		}
	} else if addr := cfg.Redis.Address; addr != "" {
		rc := redis.NewClient(&redis.Options{Addr: addr, Password: cfg.Redis.Password, DB: cfg.Redis.Database})
		pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := rc.Ping(pingCtx).Err()
		pingCancel()
		if err != nil {
			_ = rc.Close()
			if cfg.Mode == ModeWorker {
				return nil, fmt.Errorf("redis %s: %w", addr, err)
			}
			a.log.Printf("⚠️  Redis unavailable at %s (%v); using in-memory queue", addr, err)
		} else {
			a.redis = rc
			if !cfg.DisablePersistence {
				persistence = workflow.NewPersistence(rc)
			}
			a.DLQ = queue.NewDLQ(rc, "jobs")
			a.EventStore = queue.NewEventStore(rc)
			dq, err := queue.NewDragonflyQueue(queue.Config{Address: addr, Password: cfg.Redis.Password, Database: cfg.Redis.Database, QueueName: "goflow:jobs", MaxRetries: 3})
			if err != nil {
				_ = rc.Close()
				return nil, fmt.Errorf("redis queue %s: %w", addr, err)
			}
			a.Queue = dq
			a.log.Printf("✅ Connected to Redis/DragonflyDB at %s", addr)
		}
	}
	if a.Queue == nil {
		if cfg.Mode == ModeWorker {
			return nil, errors.New("worker mode needs Redis/DragonflyDB (--redis or GOFLOW_REDIS) or PostgreSQL (GOFLOW_DATABASE_URL): an in-memory queue can't be shared between processes")
		}
		a.Queue = queue.NewMemoryQueue(queue.Config{MaxRetries: 3})
		a.MemoryQueue = true
		a.log.Printf("📥 Using in-memory queue (set GOFLOW_DATABASE_URL or --redis for durable, shared queues)")
	}

	a.Engine = workflow.NewEngine(persistence)

	// Workers. With an in-memory queue, jobs can only be processed in this
	// process, so an API-only process runs its own workers too.
	if runsWorker(cfg.Mode) || (a.MemoryQueue && cfg.Mode == ModeAPI) {
		a.Worker = queue.NewWorker(a.Queue).WithWorkerID(cfg.WorkerID)
		if pg, ok := a.Queue.(*pgqueue.Queue); ok {
			a.Worker.OnStatus(pg.StatusListener())
		}
		if a.DLQ != nil {
			a.Worker.WithDLQ(a.DLQ, cfg.WorkerID)
		}
	}
	if runsScheduler(cfg.Mode) && !cfg.DisableCron {
		a.Cron = workflow.NewCron(a.Engine)
	}

	if runsAPI(cfg.Mode) {
		ws, err := workspace.NewAgent(workspace.AgentConfig{
			WorkspaceDir:   cfg.WorkspaceDir,
			Model:          a.LLM,
			Tools:          tools.BuiltinTools(),
			ConnectManager: a.Connect,
			MemorySlots: []workspace.MemorySlot{{
				Name:        "default",
				Description: "Durable workspace memory scoped by principal",
				Scope:       workspace.ByPrincipal,
			}},
		})
		if err != nil {
			a.log.Printf("⚠️  Workspace agent disabled: %v", err)
		} else {
			a.Workspace = ws
		}
		mem, memClose, err := a.openMemory()
		if err != nil {
			a.log.Printf("⚠️  Memory disabled: %v", err)
		} else if mem != nil {
			a.Memory, a.memClose = mem, memClose
			a.log.Printf("🧠 Memory: enabled (/api/memory, memory.* tools)")
		}
		if f, err := a.openFactory(); err != nil {
			a.log.Printf("⚠️  Factory disabled: %v", err)
		} else if f != nil {
			a.Factory = f
			a.log.Printf("🏭 Factory: enabled (/api/factory)")
		}
		if kit, err := a.openWorkflowKit(); err != nil {
			a.log.Printf("⚠️  Workflow Kit disabled: %v", err)
		} else if kit != nil {
			a.WorkflowKit = kit
			a.log.Printf("🧩 Workflow Kit: enabled (/api/workflow-kit, %d action(s))", len(kit.Registry().List()))
		}
		if envBool("GOFLOW_HARNESS") || envBool("GOFLOW_HARNESS_ENABLED") {
			profile := harness.ProfileSafe
			if strings.EqualFold(strings.TrimSpace(os.Getenv("GOFLOW_HARNESS_PROFILE")), string(harness.ProfileYOLO)) {
				profile = harness.ProfileYOLO
			}
			a.Harness = harness.NewManager(harness.ManagerConfig{
				DefaultWorkDir: cfg.WorkspaceDir,
				AllowedRootDir: cfg.WorkspaceDir,
				DefaultModel:   cfg.LLM.Model,
				DefaultProfile: profile,
				Gateway:        a.Gateway,
				LLM:            a.LLM,
				SessionsDir:    ".goflow/sessions",
			})
			a.log.Printf("🛠️  Harness: enabled (/api/harness, profile=%s)", profile)
		}
		con := console.New(console.ConfigFromEnv())
		switch {
		case con.Mode() == console.ModeOff && cfg.APIKey != "":
			a.log.Printf("⚠️  Console at /console has auth off, but the API requires a key: the console can't call the API. Set GOFLOW_CONSOLE_PASSWORD instead.")
		case con.Mode() == console.ModeOff:
			a.log.Printf("⚠️  Console at /console is NOT password protected (GOFLOW_CONSOLE_AUTH=off)")
		case os.Getenv(console.EnvPassword) == "":
			a.log.Printf("🔒 Console at /console is locked until GOFLOW_CONSOLE_PASSWORD is set")
		default:
			a.log.Printf("🖥  Console: /console (password protected)")
		}
		hooks := webhook.NewWebhookHandler(a.Queue, a.Engine)
		if raw := os.Getenv("GOFLOW_WEBHOOKS"); raw != "" {
			var list []webhook.WebhookConfig
			if json.Unmarshal([]byte(raw), &list) != nil {
				return nil, errors.New("invalid GOFLOW_WEBHOOKS")
			}
			for _, h := range list {
				if h.Secret == "" || !strings.HasPrefix(h.Path, "/") || h.Path == "/" || (h.Action != webhook.ActionEnqueueJob && h.Action != webhook.ActionStartWorkflow) {
					return nil, errors.New("webhook needs a secret, path and supported action")
				}
				hooks.Register(&h)
			}
		}
		var access *api.Access
		if raw := os.Getenv("GOFLOW_API_KEYS"); raw != "" {
			var keys map[string]api.Grant
			if json.Unmarshal([]byte(raw), &keys) != nil {
				return nil, errors.New("invalid GOFLOW_API_KEYS")
			}
			access = api.NewAccess(nil)
			access.ReplaceKeys(keys)
		}
		if issuer := os.Getenv("GOFLOW_OIDC_ISSUER"); issuer != "" {
			if access == nil {
				access = api.NewAccess(nil)
			}
			var subjects map[string]api.Grant
			if json.Unmarshal([]byte(os.Getenv("GOFLOW_OIDC_SUBJECTS")), &subjects) != nil {
				return nil, errors.New("invalid GOFLOW_OIDC_SUBJECTS")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := access.ConfigureOIDC(ctx, issuer, os.Getenv("GOFLOW_OIDC_AUDIENCE"), subjects); err != nil {
				return nil, err
			}
		}
		var guards *ai.Guardrails
		mask := on(os.Getenv("GOFLOW_MASK_PII"))
		if pattern := os.Getenv("GOFLOW_BLOCK_PATTERN"); pattern != "" || mask {
			var block *regexp.Regexp
			if pattern != "" {
				var err error
				block, err = regexp.Compile(pattern)
				if err != nil {
					return nil, err
				}
			}
			guards = ai.TextPolicy(block, mask)
		}
		a.Server = api.NewServer(api.Config{Guardrails: guards, Access: access, Webhooks: hooks,
			Console:     con,
			Cron:        a.Cron,
			Port:        cfg.Port,
			LLM:         a.LLM,
			Registry:    a.Registry,
			Engine:      a.Engine,
			Queue:       a.Queue,
			DLQ:         a.DLQ,
			EventStore:  a.EventStore,
			Connect:     a.Connect,
			Gateway:     a.Gateway,
			Workspace:   a.Workspace,
			APIKey:      cfg.APIKey,
			MCP:         mcpCfg,
			Memory:      a.Memory,
			Traces:      a.Traces,
			Factory:     a.Factory,
			WorkflowKit: a.WorkflowKit,
			Harness:     a.Harness,
			Settings: &api.Settings{
				MaxIterations:  cfg.MaxIterations,
				DefaultTimeout: cfg.DefaultTimeout,
				VerboseLogging: cfg.Verbose,
				AllowedOrigins: cfg.AllowedOrigins,
			},
		})
		if a.Worker != nil {
			// Worker status and stats show up in /api/queue/stats and events.
			a.Server.AttachWorker(a.Worker)
		}
	}

	if err := a.applyHooks(); err != nil {
		a.Close()
		return nil, err
	}
	if a.Cron != nil {
		for _, s := range cfg.Schedules {
			if err := a.AddSchedule(s); err != nil {
				a.Close()
				return nil, err
			}
		}
	}
	success = true
	return a, nil
}

// AddWorkflow registers a workflow with the engine (for the API and cron).
func (a *App) AddWorkflow(wf *workflow.Workflow) {
	a.Engine.Register(wf)
	a.mu.Lock()
	a.workflows[wf.Name] = true
	a.mu.Unlock()
}

// HandleJob registers a handler for a job type. It's recorded even when this
// process runs no workers, so Run can report it.
func (a *App) HandleJob(jobType string, h queue.Handler) {
	a.mu.Lock()
	a.jobTypes[jobType] = true
	a.mu.Unlock()
	if a.Worker != nil {
		a.Worker.Handle(jobType, h)
	}
}

// AddSchedule adds a cron entry for a registered workflow.
func (a *App) AddSchedule(s Schedule) error {
	if a.Cron == nil {
		return errors.New("scheduler is not running in this mode")
	}
	if s.Workflow == "" || s.Schedule == "" {
		return fmt.Errorf("cron job %q needs workflow and schedule", s.ID)
	}
	a.mu.Lock()
	known := a.workflows[s.Workflow]
	a.mu.Unlock()
	if !known {
		return fmt.Errorf("cron job %q: workflow %q is not registered (registered: %s)", s.ID, s.Workflow, strings.Join(a.Workflows(), ", "))
	}
	id := s.ID
	if id == "" {
		id = s.Workflow + "@" + s.Schedule
	}
	if err := a.Cron.Add(id, s.Workflow, s.Schedule, s.Input); err != nil {
		return fmt.Errorf("cron job %q: %w", id, err)
	}
	return nil
}

// Workflows lists registered workflow names, sorted.
func (a *App) Workflows() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return sortedKeys(a.workflows)
}

// JobTypes lists registered job types, sorted.
func (a *App) JobTypes() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return sortedKeys(a.jobTypes)
}

// context returns the Run context (for work that must outlive a job).
func (a *App) context() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.runCtx == nil {
		return context.Background()
	}
	return a.runCtx
}

// Logf logs through the App's logger.
func (a *App) Logf(format string, args ...any) { a.log.Printf(format, args...) }

// Run starts the scheduler, workers and API server, blocks until ctx is
// cancelled or the server fails, then shuts everything down gracefully.
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	a.runCtx = ctx
	a.mu.Unlock()

	cfg := a.Config
	a.log.Printf("⚙️  Mode: %s", cfg.Mode)
	if wfs := a.Workflows(); len(wfs) > 0 {
		a.log.Printf("🔄 Workflows: %s", strings.Join(wfs, ", "))
	}
	if a.Cron != nil {
		a.Cron.Start(ctx)
		a.log.Printf("⏰ Cron scheduler started (%d schedule(s))", len(a.Cron.List()))
	}
	if a.Worker != nil {
		a.Worker.Start(ctx, cfg.Concurrency)
		if pg, ok := a.Queue.(*pgqueue.Queue); ok {
			go func() {
				ticker := time.NewTicker(30 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if _, _, err := pg.Reap(ctx); err != nil && ctx.Err() == nil {
							a.log.Printf("queue reap: %v", err)
						}
					}
				}
			}()
		}
		a.log.Printf("🔧 Worker %s started (%d goroutines; jobs: %s)", cfg.WorkerID, cfg.Concurrency, strings.Join(a.JobTypes(), ", "))
	}

	var httpSrv *http.Server
	errCh := make(chan error, 1)
	if a.Server != nil {
		httpSrv = &http.Server{Handler: a.Server.Handler(), ReadHeaderTimeout: 10 * time.Second}
		ln := cfg.Listener
		if ln == nil {
			var err error
			ln, err = net.Listen("tcp", fmt.Sprintf(":%d", cfg.Port))
			if err != nil {
				a.shutdown(nil)
				return fmt.Errorf("listen on port %d: %w", cfg.Port, err)
			}
		}
		auth := "off (set --api-key or GOFLOW_API_KEY)"
		if cfg.APIKey != "" {
			auth = "API key required"
		}
		mcp := "off"
		if !cfg.MCP.Disabled {
			mcp = "/mcp (" + orDefault(cfg.MCP.Mode, "gateway") + " mode)"
		}
		a.log.Printf("🚀 API listening on %s  auth: %s  mcp: %s", ln.Addr(), auth, mcp)
		go func() { errCh <- httpSrv.Serve(ln) }()
	}

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("api server: %w", err)
		}
	}
	a.log.Printf("🛑 Shutting down...")
	cancel()
	a.shutdown(httpSrv)
	return runErr
}

func (a *App) shutdown(httpSrv *http.Server) {
	sctx, cancel := context.WithTimeout(context.Background(), a.Config.ShutdownTimeout)
	defer cancel()
	if httpSrv != nil {
		_ = httpSrv.Shutdown(sctx)
	}
	if a.Server != nil {
		_ = a.Server.Stop(sctx) // closes the WebSocket hub and MCP upstreams
	}
	if a.Worker != nil {
		a.Worker.Stop()
	}
	if a.Cron != nil {
		a.Cron.Stop()
	}
	a.Close()
}

// Close releases the queue and cache connections.
func (a *App) Close() {
	a.closeOnce.Do(func() {
		if a.WorkflowKit != nil {
			_ = a.WorkflowKit.Close()
		}
		if a.Harness != nil {
			a.Harness.CloseAll()
		}

		if a.redis != nil {
			_ = a.redis.Close()
		}
		if a.memClose != nil {
			_ = a.memClose()
		}
		if a.Factory != nil {
			_ = a.Factory.Close()
		}
		if a.factoryStoreClose != nil {
			a.factoryStoreClose()
		}
		if a.traceClose != nil {
			a.traceClose()
		}
		if a.Queue != nil {
			_ = a.Queue.Close()
		}
	})
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
