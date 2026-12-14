// Package api provides HTTP and WebSocket server for GoFlow.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/console"
	"github.com/nuulab/goflow/pkg/factory"
	"github.com/nuulab/goflow/pkg/harness"
	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/metrics"
	"github.com/nuulab/goflow/pkg/trace"
	"github.com/nuulab/goflow/pkg/version"
	"github.com/nuulab/goflow/pkg/webhook"
	"github.com/nuulab/goflow/pkg/workflowkit"

	"github.com/nuulab/goflow/pkg/agent"
	"github.com/nuulab/goflow/pkg/connect"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/mcp/platform"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/workflow"
	"github.com/nuulab/goflow/pkg/workspace"
)

// Server is the GoFlow API server.
type Server struct {
	guardrails *ai.Guardrails
	access     *Access
	hooks      *webhook.WebhookHandler
	metrics    *metrics.Metrics
	llm        core.LLM
	registry   *tools.Registry
	engine     *workflow.Engine
	queue      queue.Queue
	dlq        *queue.DLQ
	eventStore *queue.EventStore
	connect    *connect.Manager
	gateway    *gateway.Gateway
	workspace  *workspace.Agent
	agents     map[string]*ManagedAgent
	jobs       map[string]*JobRecord
	jobOrder   []string
	dlqEntries []*DLQRecord
	workflows  map[string]*WorkflowRecord
	wfOrder    []string
	events     []EventRecord
	settings   *Settings
	hub        *WebSocketHub
	hubOnce    sync.Once
	mu         sync.RWMutex
	httpServer *http.Server

	workersMu sync.RWMutex
	workers   []workerSource

	apiKey      string
	mcpConfig   *MCPConfig
	memory      memory.Memory
	traces      *trace.MemoryStore
	factory     *factory.Factory
	console     *console.Console
	cron        *workflow.Cron
	mcpPlatform *platform.Platform
	workflowKit *workflowkit.Kit
	harness     *harness.Manager
}

// ManagedAgent wraps an agent with metadata. Status, LastRunAt and the
// running state are guarded by the server's lock.
type ManagedAgent struct {
	ID            string       `json:"id"`
	Agent         *agent.Agent `json:"-"`
	Status        AgentStatus  `json:"status"`
	MaxIterations int          `json:"max_iterations"`
	CreatedAt     time.Time    `json:"created_at"`
	LastRunAt     time.Time    `json:"last_run_at,omitzero"`
	cancel        context.CancelFunc
	runSeq        uint64
}

// AgentStatus represents the current state of an agent.
type AgentStatus string

const (
	AgentIdle    AgentStatus = "idle"
	AgentRunning AgentStatus = "running"
	AgentStopped AgentStatus = "stopped"
)

// Settings holds configurable server settings.
//
// Over HTTP, default_timeout is expressed in seconds (a number) and is also
// accepted as a Go duration string such as "90s" or "5m".
type Settings struct {
	MaxIterations  int
	DefaultTimeout time.Duration
	VerboseLogging bool
	AllowedOrigins []string
	mu             sync.RWMutex
}

// settingsJSON is the wire form of Settings.
type settingsJSON struct {
	MaxIterations  int      `json:"max_iterations"`
	DefaultTimeout float64  `json:"default_timeout"`
	VerboseLogging bool     `json:"verbose_logging"`
	AllowedOrigins []string `json:"allowed_origins"`
}

func (st *Settings) snapshot() settingsJSON {
	st.mu.RLock()
	defer st.mu.RUnlock()
	origins := append([]string{}, st.AllowedOrigins...)
	return settingsJSON{
		MaxIterations:  st.MaxIterations,
		DefaultTimeout: st.DefaultTimeout.Seconds(),
		VerboseLogging: st.VerboseLogging,
		AllowedOrigins: origins,
	}
}

// MarshalJSON encodes the settings with default_timeout in seconds.
func (st *Settings) MarshalJSON() ([]byte, error) {
	return json.Marshal(st.snapshot())
}

// SettingsUpdate is the body of PUT /api/settings. Omitted fields are left
// unchanged.
type SettingsUpdate struct {
	MaxIterations  *int      `json:"max_iterations,omitempty"`
	DefaultTimeout *Timeout  `json:"default_timeout,omitempty"`
	VerboseLogging *bool     `json:"verbose_logging,omitempty"`
	AllowedOrigins *[]string `json:"allowed_origins,omitempty"`
}

// Timeout is a duration that decodes from a number of seconds (30, 1.5) or a
// Go duration string ("90s", "5m").
type Timeout time.Duration

// UnmarshalJSON implements json.Unmarshaler.
func (t *Timeout) UnmarshalJSON(b []byte) error {
	var secs float64
	if err := json.Unmarshal(b, &secs); err == nil {
		*t = Timeout(time.Duration(secs * float64(time.Second)))
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return fmt.Errorf("default_timeout must be seconds or a duration string")
	}
	if secs, err := strconv.ParseFloat(str, 64); err == nil {
		*t = Timeout(time.Duration(secs * float64(time.Second)))
		return nil
	}
	d, err := time.ParseDuration(str)
	if err != nil {
		return fmt.Errorf("invalid default_timeout %q: %v", str, err)
	}
	*t = Timeout(d)
	return nil
}

// DefaultSettings returns default server settings.
func DefaultSettings() *Settings {
	return &Settings{
		MaxIterations:  10,
		DefaultTimeout: 5 * time.Minute,
		VerboseLogging: false,
		AllowedOrigins: []string{"*"},
	}
}

// Config holds server configuration.
type Config struct {
	Guardrails *ai.Guardrails
	Access     *Access
	Webhooks   *webhook.WebhookHandler
	Port       int
	LLM        core.LLM
	Registry   *tools.Registry
	Settings   *Settings
	Engine     *workflow.Engine
	Queue      queue.Queue
	DLQ        *queue.DLQ
	EventStore *queue.EventStore
	Connect    *connect.Manager
	Gateway    *gateway.Gateway
	Workspace  *workspace.Agent

	// APIKey, when set, is required on every request except /health, CORS
	// preflights and the workflow webhook route (see authMiddleware).
	APIKey string
	// MCP enables /mcp, /api/tools and /api/mcp. Nil disables them.
	MCP *MCPConfig
	// Memory enables /api/memory and the memory.* tools in the tool hub. Nil disables them.
	Memory memory.Memory
	// Traces enables /api/traces (search, detail, SSE) and an http span per request.
	// Install the same store as a recorder with trace.SetRecorder.
	Traces *trace.MemoryStore
	// Factory enables the software factory REST/SSE API at /api/factory. Nil disables it.
	Factory *factory.Factory
	// Console serves the operations and factory console at /console. Its
	// session cookie is accepted as an API credential. Nil disables it.
	Console *console.Console
	// Cron, when set, is listed at GET /api/schedules.
	Cron *workflow.Cron
	// WorkflowKit serves the Workflow Kit API at /api/workflow-kit. Its tenant
	// tokens are accepted as credentials on that prefix only (see
	// authMiddleware). Nil disables it.
	WorkflowKit *workflowkit.Kit
	// Harness enables the minimalist coding-agent Harness REST/SSE API at
	// /api/harness. Nil disables it.
	Harness *harness.Manager
}

// NewServer creates a new API server.
func NewServer(cfg Config) *Server {
	if cfg.Settings == nil {
		cfg.Settings = DefaultSettings()
	}
	if cfg.Registry == nil {
		cfg.Registry = tools.NewRegistry()
	}
	if cfg.Connect == nil {
		cfg.Connect = connect.NewManager()
	}
	if cfg.Queue == nil {
		// Without a configured queue, jobs go to an in-process queue so that
		// enqueue, delays and stats behave the same; attach a worker to
		// Server.Queue() to process them.
		cfg.Queue = queue.NewMemoryQueue(queue.Config{MaxRetries: 3})
	}

	if cfg.Webhooks == nil {
		cfg.Webhooks = webhook.NewWebhookHandler(cfg.Queue, cfg.Engine)
	}
	s := &Server{guardrails: cfg.Guardrails, access: cfg.Access, hooks: cfg.Webhooks, metrics: metrics.NewMetrics(),
		llm:         cfg.LLM,
		registry:    cfg.Registry,
		engine:      cfg.Engine,
		queue:       cfg.Queue,
		dlq:         cfg.DLQ,
		eventStore:  cfg.EventStore,
		connect:     cfg.Connect,
		gateway:     cfg.Gateway,
		workspace:   cfg.Workspace,
		agents:      make(map[string]*ManagedAgent),
		jobs:        make(map[string]*JobRecord),
		jobOrder:    make([]string, 0),
		dlqEntries:  make([]*DLQRecord, 0),
		workflows:   make(map[string]*WorkflowRecord),
		wfOrder:     make([]string, 0),
		events:      make([]EventRecord, 0),
		settings:    cfg.Settings,
		hub:         NewWebSocketHub(),
		apiKey:      cfg.APIKey,
		mcpConfig:   cfg.MCP,
		memory:      cfg.Memory,
		traces:      cfg.Traces,
		factory:     cfg.Factory,
		console:     cfg.Console,
		cron:        cfg.Cron,
		workflowKit: cfg.WorkflowKit,
		harness:     cfg.Harness,
	}

	return s
}

// Handler builds and returns the HTTP handler for the API server.
func (s *Server) Handler() http.Handler {
	s.startHub()
	mux := http.NewServeMux()
	var root http.Handler // set below; lets in-process MCP tools call this handler
	self := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { root.ServeHTTP(w, r) })

	// Agents
	s.mountOperations(mux)
	mux.HandleFunc("/api/agents", s.corsMiddleware(s.handleAgents))
	mux.HandleFunc("/api/agents/", s.corsMiddleware(s.handleAgent))

	// Workflows & Durable Webhooks / Hooks
	mux.HandleFunc("/api/workflows", s.corsMiddleware(s.handleWorkflows))
	mux.HandleFunc("/api/workflows/hooks/", s.corsMiddleware(s.handleWorkflowHookResume))
	mux.HandleFunc("/api/workflows/", s.corsMiddleware(s.handleWorkflow))
	mux.HandleFunc("/.well-known/workflow/v1/webhook/", s.corsMiddleware(s.handleWorkflowWebhook))

	// AI SDK (generate, stream, embed, media) & AI Gateway
	mux.HandleFunc("/api/ai/generate", s.corsMiddleware(s.handleAIGenerate))
	mux.HandleFunc("/api/ai/stream", s.corsMiddleware(s.handleAIStream))
	mux.HandleFunc("/api/ai/embed", s.corsMiddleware(s.handleAIEmbed))
	mux.HandleFunc("/api/ai/transcribe", s.corsMiddleware(s.handleAITranscribe))
	mux.HandleFunc("/api/ai/speech", s.corsMiddleware(s.handleAISpeech))
	mux.HandleFunc("/api/ai/images", s.corsMiddleware(s.handleAIImages))
	mux.HandleFunc("/api/gateway/stats", s.corsMiddleware(s.handleGatewayStats))
	mux.HandleFunc("/api/gateway/providers", s.corsMiddleware(s.handleGatewayProviders))
	mux.HandleFunc("/api/gateway/generate", s.corsMiddleware(s.handleGatewayGenerate))

	// Connect (managed OAuth / API-key / MCP connectors)
	mux.HandleFunc("/api/connect/discover", s.corsMiddleware(s.handleConnectDiscover))
	mux.HandleFunc("/api/connect/connectors", s.corsMiddleware(s.handleConnectConnectors))
	mux.HandleFunc("/api/connect/connectors/", s.corsMiddleware(s.handleConnectConnector))
	mux.HandleFunc("/api/connect/installations", s.corsMiddleware(s.handleConnectInstallations))
	mux.HandleFunc("/api/connect/links", s.corsMiddleware(s.handleConnectLinks))
	mux.HandleFunc("/api/connect/tokens", s.corsMiddleware(s.handleConnectTokens))
	mux.HandleFunc("/api/connect/triggers", s.corsMiddleware(s.handleConnectTriggers))
	mux.HandleFunc("/api/connect/triggers/", s.corsMiddleware(s.handleConnectTrigger))

	// Durable Agent Workspace
	mux.HandleFunc("/api/workspace/run", s.corsMiddleware(s.handleWorkspaceRun))
	mux.HandleFunc("/api/workspace/sessions", s.corsMiddleware(s.handleWorkspaceSessions))
	mux.HandleFunc("/api/workspace/sessions/", s.corsMiddleware(s.handleWorkspaceSession))
	mux.HandleFunc("/api/workspace/skills", s.corsMiddleware(s.handleWorkspaceSkills))
	mux.HandleFunc("/api/workspace/memory", s.corsMiddleware(s.handleWorkspaceMemory))

	// Queue & Jobs (supports both /api/queue/* and /api/jobs/*)
	mux.HandleFunc("/api/stats", s.corsMiddleware(s.handleQueueStats))
	mux.HandleFunc("/api/queue/stats", s.corsMiddleware(s.handleQueueStats))
	mux.HandleFunc("/api/queue/scheduled", s.corsMiddleware(s.handleQueueScheduled))
	mux.HandleFunc("/api/queue/enqueue", s.corsMiddleware(s.handleQueueEnqueue))
	mux.HandleFunc("/api/queue/jobs", s.corsMiddleware(s.handleJobs))
	mux.HandleFunc("/api/queue/jobs/", s.corsMiddleware(s.handleJob))
	mux.HandleFunc("/api/jobs", s.corsMiddleware(s.handleJobs))
	mux.HandleFunc("/api/jobs/", s.corsMiddleware(s.handleJob))

	// DLQ (supports both /api/dlq* and /api/queue/dlq*)
	mux.HandleFunc("/api/dlq", s.corsMiddleware(s.handleDLQ))
	mux.HandleFunc("/api/dlq/", s.corsMiddleware(s.handleDLQAction))
	mux.HandleFunc("/api/queue/dlq", s.corsMiddleware(s.handleDLQ))
	mux.HandleFunc("/api/queue/dlq/", s.corsMiddleware(s.handleDLQAction))

	// Events
	mux.HandleFunc("/api/events", s.corsMiddleware(s.handleEvents))
	mux.HandleFunc("/api/schedules", s.corsMiddleware(s.handleSchedules))

	// Settings & Channels
	mux.HandleFunc("/api/settings", s.corsMiddleware(s.handleSettings))
	mux.HandleFunc("/api/channels", s.corsMiddleware(s.handleChannels))

	// WebSocket
	mux.HandleFunc("/ws", s.handleWebSocket)

	// Health & readiness checks
	mux.HandleFunc("/health", s.corsMiddleware(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.String()})
	}))
	mux.HandleFunc("/ready", s.corsMiddleware(func(w http.ResponseWriter, r *http.Request) {
		checks := map[string]string{
			"engine": "ok",
			"queue":  "ok",
		}
		status := http.StatusOK
		if s.engine == nil {
			checks["engine"] = "unavailable"
			status = http.StatusServiceUnavailable
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if _, err := s.queue.Len(ctx); err != nil {
			checks["queue"] = "unavailable"
			status = http.StatusServiceUnavailable
		}
		state := "ready"
		if status != http.StatusOK {
			state = "not_ready"
		}
		writeJSON(w, status, map[string]any{"status": state, "version": version.String(), "checks": checks})
	}))

	// MCP endpoint, tool hub API, custom tools and upstream MCP servers
	// Long-term memory REST API
	if s.memory != nil {
		memAPI := http.StripPrefix("/api/memory", memory.Handler(s.memory))
		mux.HandleFunc("/api/memory", s.corsMiddleware(memAPI.ServeHTTP))
		mux.HandleFunc("/api/memory/", s.corsMiddleware(memAPI.ServeHTTP))
	}

	// Traces: search, span tree and live stream
	if s.traces != nil {
		th := trace.Handler(s.traces)
		mux.HandleFunc("/api/traces", s.corsMiddleware(th.ServeHTTP))
		mux.HandleFunc("/api/traces/", s.corsMiddleware(th.ServeHTTP))
	}

	// Software factory: projects, work orders, missions, receipts, approvals
	if s.factory != nil {
		fh := factory.Handler(s.factory)
		mux.HandleFunc("/api/factory", s.corsMiddleware(fh.ServeHTTP))
		mux.HandleFunc("/api/factory/", s.corsMiddleware(fh.ServeHTTP))
	}

	// Workflow Kit: end-user workflows, runs, events, tenant tokens
	if s.workflowKit != nil {
		kh := s.workflowKit.Handler()
		mux.HandleFunc(workflowkit.HandlerPrefix, s.corsMiddleware(kh.ServeHTTP))
		mux.HandleFunc(workflowkit.HandlerPrefix+"/", s.corsMiddleware(kh.ServeHTTP))
	}

	// Harness: minimalist coding-agent sessions, tree branching, hot-reloadable extensions, SSE
	if s.harness != nil {
		hh := harness.Handler(s.harness)
		mux.HandleFunc(harness.HandlerPrefix, s.corsMiddleware(hh.ServeHTTP))
		mux.HandleFunc(harness.HandlerPrefix+"/", s.corsMiddleware(hh.ServeHTTP))
	}

	// Console (embedded SPA + session API)
	if s.console != nil {
		ch := s.console.Handler()
		mux.Handle("/console", ch)
		mux.Handle("/console/", ch)
	}

	s.registerMCPRoutes(mux, self)

	root = s.bodyLimitMiddleware(s.authMiddleware(mux))
	if s.traces != nil {
		root = trace.NewMiddleware(trace.MiddlewareOptions{Skip: skipTracing})(root)
	}
	root = s.recoverMiddleware(root)
	return root
}

const defaultMaxRequestBodyBytes int64 = 10 << 20 // 10 MiB

func (s *Server) bodyLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, defaultMaxRequestBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Start starts the HTTP server.
func (s *Server) Start(port int) error {
	s.httpServer = &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           s.Handler(), // also starts the WebSocket hub
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	fmt.Printf("🚀 GoFlow API server starting on http://localhost:%d\n", port)
	return s.httpServer.ListenAndServe()
}

// startHub runs the WebSocket hub once. Handler calls it, so servers mounted
// on a custom http.Server get a working /ws without calling Start.
func (s *Server) startHub() {
	s.hubOnce.Do(func() { go s.hub.Run() })
}

// Stop gracefully stops the server.
func (s *Server) Stop(ctx context.Context) error {
	if s.mcpPlatform != nil {
		defer s.mcpPlatform.Close()
	}
	defer s.hub.Close()
	if s.httpServer == nil {
		return nil
	}
	return s.httpServer.Shutdown(ctx)
}

// Queue returns the queue POST /api/queue/enqueue writes to: Config.Queue, or
// the in-memory queue created when none was configured.
func (s *Server) Queue() queue.Queue { return s.queue }

var idSeq uint64

func nextID(prefix string) string {
	n := atomic.AddUint64(&idSeq, 1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), n)
}

// corsAllowHeaders lists the request headers browsers may send: auth, JSON,
// SSE resumption and the Connect trigger headers used by the SDK.
const corsAllowHeaders = "Authorization, Content-Type, X-API-Key, Last-Event-ID, " +
	"X-Connect-Event, X-Connect-Signature, X-Connect-Environment, X-GoFlow-Tenant, X-GoFlow-Client"

// originAllowed reports whether an Origin header value is allowed by
// settings.allowed_origins ("*" allows any origin).
func (s *Server) originAllowed(origin string) bool {
	s.settings.mu.RLock()
	defer s.settings.mu.RUnlock()
	for _, o := range s.settings.AllowedOrigins {
		if o == "*" || strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}

// corsMiddleware adds CORS headers, answers preflights and defaults the
// response Content-Type to JSON.
func (s *Server) corsMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.setCORSHeaders(w, r)
		w.Header().Set("Content-Type", "application/json")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next(w, r)
	}
}

// writeJSON writes a JSON response.
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// writeError writes an error response.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// GetAgent retrieves a managed agent by ID.
func (s *Server) GetAgent(id string) (*ManagedAgent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.agents[id]
	return a, ok
}

// CreateAgent creates a managed agent with the server's default settings,
// replacing any agent with the same ID.
func (s *Server) CreateAgent(id string) *ManagedAgent {
	m := s.newManagedAgent(id, 0)
	s.mu.Lock()
	s.agents[id] = m
	s.mu.Unlock()
	return m
}

// createAgentIfAbsent creates an agent unless one with the same ID exists.
// maxIterations <= 0 uses settings.max_iterations.
func (s *Server) createAgentIfAbsent(id string, maxIterations int) (*ManagedAgent, bool) {
	s.mu.RLock()
	existing, ok := s.agents[id]
	s.mu.RUnlock()
	if ok {
		return existing, false
	}
	m := s.newManagedAgent(id, maxIterations)
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.agents[id]; ok {
		return existing, false
	}
	s.agents[id] = m
	return m, true
}

func (s *Server) newManagedAgent(id string, maxIterations int) *ManagedAgent {
	s.settings.mu.RLock()
	if maxIterations <= 0 {
		maxIterations = s.settings.MaxIterations
	}
	verbose := s.settings.VerboseLogging
	s.settings.mu.RUnlock()

	a := agent.New(s.llm, s.registry,
		// The managed id names the agent's spans (agent_id), so the console
		// finds this agent's runs by the id it is managed under.
		agent.WithID(id),
		agent.WithMaxIterations(maxIterations),
		agent.WithVerbose(verbose),
		agent.WithStreamTokens(true),
		agent.WithHooks(s.createAgentHooks(id)),
	)
	return &ManagedAgent{
		ID:            id,
		Agent:         a,
		Status:        AgentIdle,
		MaxIterations: maxIterations,
		CreatedAt:     time.Now(),
	}
}

// createAgentHooks creates hooks that publish agent events to WebSocket
// clients subscribed to "agent:<id>".
func (s *Server) createAgentHooks(agentID string) agent.Hooks {
	send := func(typ string, data any) {
		s.hub.BroadcastToAgent(agentID, Event{Type: typ, Data: data})
	}
	return agent.NewHooks().
		OnStart(func(ctx context.Context, task string) {
			s.metrics.AgentRuns.Inc()
			send("agent.started", map[string]string{"task": task})
		}).
		OnAfterStep(func(ctx context.Context, step agent.StepResult) {
			s.metrics.AgentSteps.Inc()
			send("agent.step", map[string]any{
				"action":      step.Action.Action,
				"observation": step.Observation,
				"is_final":    step.IsFinal,
			})
		}).
		OnToolCall(func(ctx context.Context, toolName string, input string) {
			s.metrics.AgentToolCalls.Inc()
			send("agent.tool_call", map[string]string{"tool": toolName, "input": input})
		}).
		OnComplete(func(ctx context.Context, result *agent.RunResult) {
			data := map[string]any{
				"output":     result.Output,
				"iterations": result.Iterations,
				"success":    result.Error == nil,
			}
			if result.Error != nil {
				data["error"] = result.Error.Error()
			}
			send("agent.completed", data)
		}).
		Build()
}

// skipTracing drops noise from request tracing: the trace package's defaults
// (health, preflight, websocket, trace API reads, reads marked with
// trace.ClientHeader such as the console's polling), the console's pages and
// assets, plus long-lived GET streams
// (SSE event feeds, workflow/agent streams, the MCP standalone stream), which
// would otherwise show as http spans that run for hours. POSTs, including MCP
// tool calls answered over SSE, are still traced.
func skipTracing(r *http.Request) bool {
	if trace.DefaultSkip(r) {
		return true
	}
	if r.Method != http.MethodGet {
		return false
	}
	// The console's pages and assets: one span per file would bury real runs.
	if r.URL.Path == "/console" || strings.HasPrefix(r.URL.Path, "/console/") {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "text/event-stream") ||
		strings.HasSuffix(r.URL.Path, "/stream") || strings.HasSuffix(r.URL.Path, "/events") || r.URL.Path == "/mcp"
}
