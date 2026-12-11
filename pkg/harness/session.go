package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/trace"
)

// EventKind identifies a harness lifecycle event.
type EventKind string

const (
	EventTurnStart      EventKind = "turn_start"
	EventTextDelta      EventKind = "text_delta"
	EventToolStart      EventKind = "tool_start"
	EventToolEnd        EventKind = "tool_end"
	EventSteerInjected  EventKind = "steer_injected"
	EventModelSwitched  EventKind = "model_switched"
	EventCompacted      EventKind = "compacted"
	EventBranchSwitched EventKind = "branch_switched"
	EventExtReloaded    EventKind = "ext_reloaded"
	EventTurnEnd        EventKind = "turn_end"
	EventError          EventKind = "error"
)

// Event is emitted by Session during execution for TUIs, RPC clients, and SDK consumers.
type Event struct {
	Kind       EventKind      `json:"kind"`
	Timestamp  time.Time      `json:"timestamp"`
	SessionID  string         `json:"session_id"`
	LeafID     string         `json:"leaf_id,omitempty"`
	Text       string         `json:"text,omitempty"`
	Model      string         `json:"model,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	ToolArgs   string         `json:"tool_args,omitempty"`
	ToolOutput string         `json:"tool_output,omitempty"`
	ToolError  string         `json:"tool_error,omitempty"`
	DurationMs int64          `json:"duration_ms,omitempty"`
	Usage      *core.Usage    `json:"usage,omitempty"`
	Error      string         `json:"error,omitempty"`
	Step       int            `json:"step,omitempty"`
	Extra      map[string]any `json:"extra,omitempty"`
}

// SessionConfig configures a harness Session.
type SessionConfig struct {
	WorkDir           string
	SessionPath       string // optional JSONL file; empty = in-memory
	Gateway           *gateway.Gateway
	LLM               core.ToolLLM // optional direct LLM override (takes precedence over Gateway)
	Model             string       // e.g. "anthropic/claude-opus-5-5" or ""
	SystemPrompt      string       // optional override; defaults to DefaultSystemPrompt(WorkDir)
	Profile           Profile      // ProfileYOLO (default) or ProfileSafe
	MaxTurns          int          // max LLM/tool iterations per Prompt (default 25)
	BashTimeout       time.Duration
	ExtensionDirs     []string        // defaults to [.goflow/extensions, ~/.goflow/extensions]
	DisableExtensions bool            // skip loading disk JS extensions
	Extensions        []Extension     // programmatic Go extensions
	BaseRegistry      *tools.Registry // optional pre-populated base tool registry (e.g. role-scoped tools)
	SkipCoreTools     bool            // omit default read/write/edit/bash core tools (use with BaseRegistry)
	ExtraTools        []*tools.Tool
}

// TurnResult summarizes one completed Prompt() call.
type TurnResult struct {
	Text      string     `json:"text"`
	Model     string     `json:"model"`
	LeafID    string     `json:"leaf_id"`
	Steps     int        `json:"steps"`
	ToolCalls int        `json:"tool_calls"`
	Usage     core.Usage `json:"usage"`
	Aborted   bool       `json:"aborted,omitempty"`
}

// SessionStatus snapshots the current harness state for TUI headers and RPC status calls.
type SessionStatus struct {
	SessionID      string          `json:"session_id"`
	SessionPath    string          `json:"session_path,omitempty"`
	WorkDir        string          `json:"work_dir"`
	Model          string          `json:"model"`
	Profile        Profile         `json:"profile"`
	LeafID         string          `json:"leaf_id"`
	Entries        int             `json:"entries"`
	ActiveMessages int             `json:"active_messages"`
	ContextTokens  int             `json:"context_tokens"`
	TotalUsage     core.Usage      `json:"total_usage"`
	Running        bool            `json:"running"`
	QueuedSteers   int             `json:"queued_steers"`
	Tools          []string        `json:"tools"`
	Extensions     []ExtensionInfo `json:"extensions"`
}

// Session is the core coding-agent runtime shared by the TUI, print mode, JSON-RPC, and Go callers.
type Session struct {
	cfg      SessionConfig
	tree     *TreeSession
	ext      *ExtensionHost
	baseReg  *tools.Registry
	gw       *gateway.Gateway
	directLL core.ToolLLM

	mu          sync.RWMutex
	model       string
	activeReg   *tools.Registry
	running     bool
	cancelTurn  context.CancelFunc
	steerQueue  []string
	nextSubID   int
	subscribers map[int]func(Event)
}

// NewSession initializes a minimalist GoFlow Harness session.
func NewSession(cfg SessionConfig) (*Session, error) {
	if cfg.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("harness: getwd: %w", err)
		}
		cfg.WorkDir = wd
	}
	absDir, err := filepath.Abs(cfg.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("harness: abs workdir: %w", err)
	}
	cfg.WorkDir = absDir
	if cfg.Profile == "" {
		cfg.Profile = ProfileYOLO
	}
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = 25
	}
	if cfg.SystemPrompt == "" {
		cfg.SystemPrompt = DefaultSystemPrompt(cfg.WorkDir)
	}
	if cfg.LLM == nil && cfg.Gateway == nil {
		cfg.Gateway = gateway.NewFromEnv()
	}

	tree, err := OpenTreeSession(cfg.SessionPath)
	if err != nil {
		return nil, err
	}

	baseReg := tools.NewRegistry()
	if cfg.BaseRegistry != nil {
		for _, t := range cfg.BaseRegistry.List() {
			if err := baseReg.Register(t); err != nil {
				return nil, fmt.Errorf("harness: register base tool %q: %w", t.Name, err)
			}
		}
	}
	if !cfg.SkipCoreTools {
		if err := RegisterCoreTools(baseReg, CoreToolConfig{
			WorkDir:     cfg.WorkDir,
			Profile:     cfg.Profile,
			BashTimeout: cfg.BashTimeout,
		}); err != nil {
			return nil, err
		}
	}
	for _, t := range cfg.ExtraTools {
		if t != nil {
			if err := baseReg.Register(t); err != nil {
				return nil, err
			}
		}
	}

	var extDirs []string
	if !cfg.DisableExtensions {
		if len(cfg.ExtensionDirs) > 0 {
			extDirs = cfg.ExtensionDirs
		} else {
			extDirs = []string{filepath.Join(cfg.WorkDir, ".goflow", "extensions")}
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				extDirs = append(extDirs, filepath.Join(home, ".goflow", "extensions"))
			}
		}
	}
	extHost := NewExtensionHost(cfg.WorkDir, extDirs, cfg.Extensions)

	s := &Session{
		cfg:         cfg,
		tree:        tree,
		ext:         extHost,
		baseReg:     baseReg,
		gw:          cfg.Gateway,
		directLL:    cfg.LLM,
		model:       strings.TrimSpace(cfg.Model),
		subscribers: make(map[int]func(Event)),
	}
	if _, err := s.ReloadExtensions(); err != nil {
		// Extension load errors are non-fatal on startup; rebuild base registry so core tools work.
		s.rebuildRegistry()
	}
	return s, nil
}

// Tree returns the underlying tree-structured session store.
func (s *Session) Tree() *TreeSession { return s.tree }

// Extensions returns the extension host.
func (s *Session) Extensions() *ExtensionHost { return s.ext }

// Subscribe registers an event listener and returns an unsubscribe function.
func (s *Session) Subscribe(fn func(Event)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	id := s.nextSubID
	s.nextSubID++
	s.subscribers[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subscribers, id)
		s.mu.Unlock()
	}
}

func (s *Session) emit(ev Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	ev.SessionID = s.tree.ID()
	if ev.LeafID == "" {
		ev.LeafID = s.tree.LeafID()
	}
	s.mu.RLock()
	subs := make([]func(Event), 0, len(s.subscribers))
	for _, fn := range s.subscribers {
		subs = append(subs, fn)
	}
	s.mu.RUnlock()
	for _, fn := range subs {
		fn(ev)
	}
}

// SetModel hot-swaps the active model mid-session without resetting history.
func (s *Session) SetModel(modelSpec string) error {
	modelSpec = strings.TrimSpace(modelSpec)
	if modelSpec == "" {
		return errors.New("harness: model spec is required")
	}
	s.mu.Lock()
	s.model = modelSpec
	s.mu.Unlock()

	_, _ = s.tree.Append(Entry{
		Kind:  EntryModelSwitch,
		Model: modelSpec,
	})
	s.emit(Event{Kind: EventModelSwitched, Model: modelSpec})
	return nil
}

// SetLLM hot-swaps the direct core.ToolLLM override (useful for custom providers or tests).
func (s *Session) SetLLM(llm core.ToolLLM, modelLabel string) {
	s.mu.Lock()
	s.directLL = llm
	if modelLabel != "" {
		s.model = modelLabel
	}
	s.mu.Unlock()
	if modelLabel != "" {
		_, _ = s.tree.Append(Entry{Kind: EntryModelSwitch, Model: modelLabel})
		s.emit(Event{Kind: EventModelSwitched, Model: modelLabel})
	}
}

// Model returns the currently selected model identifier.
func (s *Session) Model() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.model != "" {
		return s.model
	}
	if s.gw != nil {
		if p, m, err := s.gw.ResolveModel("default"); err == nil {
			return p + "/" + m
		}
	}
	return "default"
}

// Steer queues a live steering message that will be injected into the active
// tool loop right after the current tool call finishes.
func (s *Session) Steer(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.mu.Lock()
	s.steerQueue = append(s.steerQueue, text)
	s.mu.Unlock()
}

func (s *Session) drainSteers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.steerQueue) == 0 {
		return nil
	}
	out := s.steerQueue
	s.steerQueue = nil
	return out
}

// Abort cancels an in-flight Prompt() turn without closing the session.
func (s *Session) Abort() bool {
	s.mu.RLock()
	cancel := s.cancelTurn
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// Branch switches the active leaf to target (entry ID, unique prefix, label, or "root").
func (s *Session) Branch(target string) (Entry, error) {
	e, err := s.tree.Branch(target)
	if err != nil {
		return Entry{}, err
	}
	s.emit(Event{Kind: EventBranchSwitched, LeafID: s.tree.LeafID(), Text: target})
	return e, nil
}

// Label attaches a bookmark label to the current leaf so it can be jumped to via Branch(name).
func (s *Session) Label(name string) (Entry, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Entry{}, errors.New("harness: label name is required")
	}
	return s.tree.Append(Entry{Kind: EntryLabel, Label: name})
}

// ReloadExtensions reloads all Go and hot-reloadable JS extensions and refreshes the tool registry.
func (s *Session) ReloadExtensions() ([]ExtensionInfo, error) {
	infos, err := s.ext.Reload()
	s.rebuildRegistry()
	s.emit(Event{
		Kind:  EventExtReloaded,
		Text:  fmt.Sprintf("loaded %d extension(s)", len(infos)),
		Extra: map[string]any{"count": len(infos)},
	})
	return infos, err
}

func (s *Session) rebuildRegistry() {
	reg := tools.NewRegistry()
	for _, t := range s.baseReg.List() {
		_ = reg.Register(t)
	}
	for _, t := range s.ext.Tools() {
		// Extension tools override or extend cleanly.
		_ = reg.Register(t)
	}
	s.mu.Lock()
	s.activeReg = reg
	s.mu.Unlock()
}

func (s *Session) toolRegistry() *tools.Registry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.activeReg != nil {
		return s.activeReg
	}
	return s.baseReg
}

func (s *Session) toolSchemas() []core.ToolSchema {
	list := s.toolRegistry().List()
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	out := make([]core.ToolSchema, len(list))
	for i, t := range list {
		out[i] = core.ToolSchema{
			Name:        t.Name,
			Description: t.Description,
			Parameters:  t.Parameters,
		}
	}
	return out
}

func (s *Session) resolveLLM() (core.ToolLLM, string, error) {
	s.mu.RLock()
	direct := s.directLL
	spec := s.model
	gw := s.gw
	s.mu.RUnlock()

	if direct != nil {
		if spec == "" {
			spec = "custom"
		}
		return direct, spec, nil
	}
	if gw == nil {
		return nil, "", errors.New("harness: no LLM or Gateway configured (set ANTHROPIC_API_KEY, OPENAI_API_KEY, or GEMINI_API_KEY)")
	}
	if spec == "" {
		spec = "default"
	}
	p, m, err := gw.ResolveModel(spec)
	if err != nil {
		return nil, "", fmt.Errorf("harness: %w (set ANTHROPIC_API_KEY, OPENAI_API_KEY, or GEMINI_API_KEY)", err)
	}
	return gw.Model(spec), p + "/" + m, nil
}

// Status returns a snapshot of the session's live state.
func (s *Session) Status() SessionStatus {
	s.mu.RLock()
	running := s.running
	queued := len(s.steerQueue)
	s.mu.RUnlock()

	tList := s.toolRegistry().List()
	names := make([]string, len(tList))
	for i, t := range tList {
		names[i] = t.Name
	}
	sort.Strings(names)

	return SessionStatus{
		SessionID:      s.tree.ID(),
		SessionPath:    s.tree.Path(),
		WorkDir:        s.cfg.WorkDir,
		Model:          s.Model(),
		Profile:        s.cfg.Profile,
		LeafID:         s.tree.LeafID(),
		Entries:        len(s.tree.Entries()),
		ActiveMessages: len(s.tree.Messages()),
		ContextTokens:  s.tree.EstimatedContextTokens(),
		TotalUsage:     s.tree.TotalUsage(),
		Running:        running,
		QueuedSteers:   queued,
		Tools:          names,
		Extensions:     s.ext.Info(),
	}
}

// Prompt executes a user prompt through the agentic tool loop until the model
// responds without tool calls, hits MaxTurns, or is aborted.
func (s *Session) Prompt(ctx context.Context, input string) (*TurnResult, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, errors.New("harness: prompt cannot be empty")
	}

	// Handle slash commands directly if passed to Prompt? Keep RunCommand explicit,
	// so Prompt always sends user text to the model.
	turnCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		cancel()
		return nil, errors.New("harness: a turn is already running (call Steer or Abort)")
	}
	s.running = true
	s.cancelTurn = cancel
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		s.running = false
		s.cancelTurn = nil
		s.mu.Unlock()
	}()

	turnCtx, span := trace.Start(turnCtx, trace.KindAgent, "harness.prompt",
		trace.WithAttrs(map[string]any{
			"harness.session_id": s.tree.ID(),
			"harness.model":      s.Model(),
		}),
	)
	var runErr error
	defer func() { span.End(runErr) }()

	hookIn := &TurnHookInput{Prompt: input}
	if err := s.ext.RunBeforeTurn(turnCtx, hookIn); err != nil {
		runErr = err
		return nil, fmt.Errorf("harness: before_turn hook: %w", err)
	}

	if _, err := s.tree.AppendMessage(core.ChatMessage{
		Role:    core.RoleUser,
		Content: hookIn.Prompt,
	}, "", nil); err != nil {
		runErr = err
		return nil, err
	}

	res := &TurnResult{Model: s.Model()}
	s.emit(Event{Kind: EventTurnStart, Model: res.Model, Text: hookIn.Prompt})

	for step := 1; step <= s.cfg.MaxTurns; step++ {
		if turnCtx.Err() != nil {
			res.Aborted = true
			res.LeafID = s.tree.LeafID()
			s.emit(Event{Kind: EventTurnEnd, Model: res.Model, Text: res.Text, Usage: &res.Usage, Step: res.Steps})
			return res, turnCtx.Err()
		}

		// Inject any steering messages queued before this step.
		for _, st := range s.drainSteers() {
			_, _ = s.tree.AppendMessage(core.ChatMessage{Role: core.RoleUser, Content: st}, "", nil)
			s.emit(Event{Kind: EventSteerInjected, Text: st, Step: step})
		}

		llm, modelName, err := s.resolveLLM()
		if err != nil {
			runErr = err
			s.emit(Event{Kind: EventError, Error: err.Error(), Step: step})
			return nil, err
		}
		res.Model = modelName

		sysPrompt := s.cfg.SystemPrompt
		if hookIn.SystemSuffix != "" {
			sysPrompt = sysPrompt + "\n\n" + hookIn.SystemSuffix
		}
		req := core.ModelRequest{
			System:   sysPrompt,
			Messages: s.tree.Messages(),
			Tools:    s.toolSchemas(),
		}

		resp, err := s.callModel(turnCtx, llm, req, modelName, step)
		if err != nil {
			if errors.Is(err, context.Canceled) || turnCtx.Err() != nil {
				res.Aborted = true
				res.LeafID = s.tree.LeafID()
				s.emit(Event{Kind: EventTurnEnd, Model: res.Model, Text: res.Text, Usage: &res.Usage, Step: res.Steps})
				return res, err
			}
			runErr = err
			s.emit(Event{Kind: EventError, Error: err.Error(), Step: step})
			return nil, err
		}

		res.Steps = step
		res.Usage = res.Usage.Add(resp.Usage)
		if resp.Text != "" {
			res.Text = resp.Text
		}

		uCopy := resp.Usage
		_, err = s.tree.AppendMessage(core.ChatMessage{
			Role:             core.RoleAssistant,
			Content:          resp.Text,
			ToolCalls:        resp.ToolCalls,
			ProviderMetadata: resp.ProviderMetadata,
		}, modelName, &uCopy)
		if err != nil {
			runErr = err
			return nil, err
		}

		if len(resp.ToolCalls) == 0 {
			// Check if a steering message arrived during model generation.
			if steers := s.drainSteers(); len(steers) > 0 {
				for _, st := range steers {
					_, _ = s.tree.AppendMessage(core.ChatMessage{Role: core.RoleUser, Content: st}, "", nil)
					s.emit(Event{Kind: EventSteerInjected, Text: st, Step: step})
				}
				continue
			}
			break
		}

		// Execute tool calls sequentially so edits/bash commands stay deterministic,
		// checking the steering queue between calls.
		reg := s.toolRegistry()
		for _, tc := range resp.ToolCalls {
			if turnCtx.Err() != nil {
				res.Aborted = true
				res.LeafID = s.tree.LeafID()
				s.emit(Event{Kind: EventTurnEnd, Model: res.Model, Text: res.Text, Usage: &res.Usage, Step: res.Steps})
				return res, turnCtx.Err()
			}
			res.ToolCalls++
			args := strings.TrimSpace(string(tc.Arguments))
			if args == "" {
				args = "{}"
			}
			s.emit(Event{
				Kind:       EventToolStart,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				ToolArgs:   args,
				Step:       step,
			})

			start := time.Now()
			var output string
			var toolErr string

			dec, herr := s.ext.RunBeforeTool(turnCtx, ToolHookInput{Tool: tc.Name, Arguments: args})
			if herr != nil {
				toolErr = fmt.Sprintf("before_tool hook error: %v", herr)
				output = "Error: " + toolErr
			} else if dec.Block {
				reason := dec.Reason
				if reason == "" {
					reason = "blocked by extension hook"
				}
				toolErr = reason
				output = "Blocked: " + reason
			} else {
				if dec.Arguments != "" {
					args = dec.Arguments
				}
				out, execErr := reg.Execute(turnCtx, tc.Name, args)
				if execErr != nil {
					toolErr = execErr.Error()
					output = "Error: " + toolErr
				} else {
					output = out
				}
			}

			dur := time.Since(start)
			s.ext.RunAfterTool(turnCtx, AfterToolInput{
				Tool:      tc.Name,
				Arguments: args,
				Output:    output,
				Error:     toolErr,
				Duration:  dur,
			})

			_, _ = s.tree.AppendMessage(core.ChatMessage{
				Role:       core.RoleTool,
				Content:    output,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			}, "", nil)

			s.emit(Event{
				Kind:       EventToolEnd,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				ToolArgs:   args,
				ToolOutput: output,
				ToolError:  toolErr,
				DurationMs: dur.Milliseconds(),
				Step:       step,
			})
		}
	}

	res.LeafID = s.tree.LeafID()
	s.ext.RunAfterTurn(turnCtx, AfterTurnInput{
		Prompt:   hookIn.Prompt,
		Response: res.Text,
		Model:    res.Model,
		Turns:    res.Steps,
	})
	s.emit(Event{Kind: EventTurnEnd, Model: res.Model, Text: res.Text, Usage: &res.Usage, Step: res.Steps})
	return res, nil
}

func (s *Session) callModel(ctx context.Context, llm core.ToolLLM, req core.ModelRequest, modelName string, step int) (*core.ModelResponse, error) {
	if streamer, ok := llm.(core.ToolStreamer); ok {
		ch, err := streamer.StreamWithTools(ctx, req)
		if err == nil {
			var final *core.ModelResponse
			var sb strings.Builder
			for ev := range ch {
				if ev.Err != nil {
					return nil, ev.Err
				}
				if ev.TextDelta != "" {
					sb.WriteString(ev.TextDelta)
					s.emit(Event{Kind: EventTextDelta, Text: ev.TextDelta, Model: modelName, Step: step})
				}
				if ev.Response != nil {
					final = ev.Response
				}
			}
			if final != nil {
				if final.Text == "" && sb.Len() > 0 {
					final.Text = sb.String()
				}
				return final, nil
			}
			return &core.ModelResponse{Text: sb.String(), Model: modelName}, nil
		}
	}
	resp, err := llm.GenerateWithTools(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.Text != "" {
		s.emit(Event{Kind: EventTextDelta, Text: resp.Text, Model: modelName, Step: step})
	}
	return resp, nil
}

// Compact summarizes earlier conversation history on the active branch into a
// compaction entry while keeping the most recent keepRecent messages verbatim.
func (s *Session) Compact(ctx context.Context, keepRecent int) (Entry, error) {
	if keepRecent < 0 {
		keepRecent = 0
	}
	msgs := s.tree.Messages()
	if len(msgs) <= keepRecent {
		return Entry{}, fmt.Errorf("harness: only %d active message(s); nothing to compact", len(msgs))
	}
	older := msgs[:len(msgs)-keepRecent]

	var transcript strings.Builder
	for _, m := range older {
		fmt.Fprintf(&transcript, "[%s] %s\n", m.Role, clipOneLine(m.Content, 300))
	}

	summary := ""
	if llm, _, err := s.resolveLLM(); err == nil {
		resp, gerr := llm.GenerateWithTools(ctx, core.ModelRequest{
			System: "Summarize the following coding session history concisely: preserve key decisions, file paths edited, failing/passing tests, and open TODOs. Plain bullet points, under 250 words.",
			Messages: []core.ChatMessage{
				{Role: core.RoleUser, Content: transcript.String()},
			},
		})
		if gerr == nil && strings.TrimSpace(resp.Text) != "" {
			summary = strings.TrimSpace(resp.Text)
		}
	}
	if summary == "" {
		// Deterministic offline fallback summary.
		lines := strings.Split(strings.TrimSpace(transcript.String()), "\n")
		if len(lines) > 12 {
			lines = append(lines[:6], append([]string{"..."}, lines[len(lines)-6:]...)...)
		}
		summary = strings.Join(lines, "\n")
	}

	entry, err := s.tree.Append(Entry{
		Kind:       EntryCompaction,
		Summary:    summary,
		KeepRecent: keepRecent,
	})
	if err != nil {
		return Entry{}, err
	}
	s.emit(Event{Kind: EventCompacted, Text: summary, LeafID: entry.ID})
	return entry, nil
}

// RunCommand executes a slash command ("/tree", "/branch <id>", "/model <spec>",
// "/compact [n]", "/reload", "/ext", "/tools", "/status", "/label <name>", "/new", "/help")
// or an extension-registered slash command.
func (s *Session) RunCommand(ctx context.Context, line string) (string, error) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "/") {
		return "", fmt.Errorf("harness: not a slash command: %q", line)
	}
	parts := strings.Fields(line[1:])
	if len(parts) == 0 {
		return s.helpText(), nil
	}
	cmd := strings.ToLower(parts[0])
	args := strings.TrimSpace(strings.TrimPrefix(line[1:], parts[0]))

	switch cmd {
	case "help", "?":
		return s.helpText(), nil
	case "tree":
		return s.tree.RenderTree(), nil
	case "branch", "checkout":
		if args == "" {
			return "", errors.New("usage: /branch <entry-id | prefix | label | root>")
		}
		e, err := s.Branch(args)
		if err != nil {
			return "", err
		}
		if e.ID == "" {
			return "switched to session root (new branch)", nil
		}
		return fmt.Sprintf("switched branch leaf to %s (%s)", e.ID, summarizeEntry(e)), nil
	case "new":
		_, err := s.Branch("root")
		if err != nil {
			return "", err
		}
		return "started a new root branch (previous branches remain in /tree)", nil
	case "label":
		if args == "" {
			return "", errors.New("usage: /label <bookmark-name>")
		}
		e, err := s.Label(args)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("labeled %s as %q", e.ID, e.Label), nil
	case "model":
		if args == "" {
			return fmt.Sprintf("current model: %s", s.Model()), nil
		}
		if err := s.SetModel(args); err != nil {
			return "", err
		}
		return fmt.Sprintf("switched model to %s", s.Model()), nil
	case "compact":
		keep := 4
		if args != "" {
			n, err := strconv.Atoi(args)
			if err != nil || n < 0 {
				return "", errors.New("usage: /compact [keep_recent_messages]")
			}
			keep = n
		}
		e, err := s.Compact(ctx, keep)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("compacted branch at %s (kept %d recent messages)\n%s", e.ID, keep, e.Summary), nil
	case "reload":
		infos, err := s.ReloadExtensions()
		if err != nil {
			return fmt.Sprintf("reloaded %d extension(s) with errors: %v", len(infos), err), nil
		}
		return fmt.Sprintf("reloaded %d extension(s)", len(infos)), nil
	case "ext", "extensions":
		infos := s.ext.Info()
		if len(infos) == 0 {
			return "no extensions loaded (drop .js files into .goflow/extensions/ and run /reload)", nil
		}
		var b strings.Builder
		for _, info := range infos {
			fmt.Fprintf(&b, "- %s (%s)", info.Name, info.Kind)
			if len(info.Tools) > 0 {
				fmt.Fprintf(&b, " tools=[%s]", strings.Join(info.Tools, ","))
			}
			if len(info.Commands) > 0 {
				fmt.Fprintf(&b, " commands=[/%s]", strings.Join(info.Commands, ",/"))
			}
			if len(info.Hooks) > 0 {
				fmt.Fprintf(&b, " hooks=[%s]", strings.Join(info.Hooks, ","))
			}
			b.WriteByte('\n')
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "tools":
		list := s.toolRegistry().List()
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		var b strings.Builder
		for _, t := range list {
			fmt.Fprintf(&b, "- %-14s %s\n", t.Name, t.Description)
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "status":
		st := s.Status()
		raw, _ := json.MarshalIndent(st, "", "  ")
		return string(raw), nil
	default:
		if extCmd, ok := s.ext.Command(cmd); ok {
			return extCmd.Run(ctx, args)
		}
		return "", fmt.Errorf("unknown command /%s (type /help)", cmd)
	}
}

func (s *Session) helpText() string {
	var b strings.Builder
	b.WriteString(`Built-in commands:
  /tree                 Show the full session tree (* = current leaf)
  /branch <id|label>    Jump to any entry, bookmark label, or "root"
  /label <name>         Bookmark the current leaf for quick /branch jumps
  /new                  Start a fresh branch from root (preserves history)
  /model [spec]         Show or hot-swap the active model (e.g. anthropic/claude-opus-5-5)
  /compact [n]          Summarize earlier turns, keeping the last n messages (default 4)
  /reload               Hot-reload .goflow/extensions/*.js live
  /ext                  List loaded Go and JS extensions
  /tools                List active tools (4 core + extensions)
  /status               Print session JSON status & token usage
  /help                 Show this help`)
	if extCmds := s.ext.Commands(); len(extCmds) > 0 {
		b.WriteString("\n\nExtension commands:\n")
		for _, c := range extCmds {
			fmt.Fprintf(&b, "  /%-20s %s (%s)\n", c.Name, c.Description, c.Source)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
