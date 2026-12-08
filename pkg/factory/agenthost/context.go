package agenthost

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/nuulab/goflow/pkg/factory/hooks"
)

// DefaultContextFile is where the runner writes the run context.
const DefaultContextFile = "/run/factory/context.json"

// RunContext is the run context (plus a settings block). It never holds a
// token: tokens are files.
type RunContext struct {
	Role          string `json:"role"`
	Speciality    string `json:"speciality,omitempty"`
	Team          string `json:"team,omitempty"`
	HireID        string `json:"hire_id,omitempty"`
	HireKey       string `json:"hire_key,omitempty"`
	RunID         string `json:"run_id,omitempty"`
	JobID         string `json:"job_id,omitempty"`
	JobKind       string `json:"job_kind,omitempty"`
	Mode          string `json:"mode,omitempty"`
	ProjectKey    string `json:"project_key,omitempty"`
	MissionKey    string `json:"mission_key,omitempty"`
	WorkOrderKey  string `json:"work_order_key,omitempty"`
	CheckpointKey string `json:"checkpoint_key,omitempty"`

	Repository   *Repository       `json:"repository,omitempty"`
	Branch       string            `json:"branch,omitempty"`
	BaseSHA      string            `json:"base_sha,omitempty"`
	Areas        []string          `json:"areas,omitempty"`
	Assertions   []json.RawMessage `json:"assertions,omitempty"`
	OpenFindings []string          `json:"open_findings,omitempty"`
	Budget       Budget            `json:"budget"`
	Gateway      *Gateway          `json:"gateway,omitempty"`
	Route        *Route            `json:"route,omitempty"`
	Skills       []SkillRef        `json:"skills,omitempty"`
	MCP          *MCPConfig        `json:"mcp,omitempty"`
	LayaURL      string            `json:"laya_url,omitempty"`
	ContextDir   string            `json:"context_dir,omitempty"`

	// GoFlow additions.

	// Workdir is the worktree ("/work"); OutDir the evidence folder ("/out").
	Workdir string `json:"workdir,omitempty"`
	OutDir  string `json:"out_dir,omitempty"`
	// Prompt is the job prompt the session starts with.
	Prompt string `json:"prompt"`
	// HandoffFile is where the handoff is written
	// ("/run/factory/handoff.json").
	HandoffFile string `json:"handoff_file,omitempty"`
	// Events says where the event stream goes.
	Events EventsConfig `json:"events,omitempty"`
	// Settings are the role's settings (factory/settings/<role>.json).
	Settings Settings `json:"settings"`
}

// Repository names the job's repository.
type Repository struct {
	Owner         string `json:"owner,omitempty"`
	Name          string `json:"name,omitempty"`
	Profile       string `json:"profile,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
}

// Budget is the job's budget.
type Budget struct {
	BudgetID         string `json:"budget_id,omitempty"`
	LimitTotalTokens int64  `json:"limit_total_tokens,omitempty"`
	WallClockMinutes int    `json:"wall_clock_minutes,omitempty"`
	MaxTurns         int    `json:"max_turns,omitempty"`
}

// Gateway is how the session reaches the model gateway.
type Gateway struct {
	BaseURL       string `json:"base_url"`
	OpenAIBaseURL string `json:"openai_base_url,omitempty"`
	RunTokenFile  string `json:"run_token_file"`
	Model         string `json:"model,omitempty"` // the route id
}

// Route is the role's model route (from the model registry).
type Route struct {
	ID              string `json:"id"`
	Adapter         string `json:"adapter"` // anthropic, openai_chat, openai_responses, aggregator
	ModelID         string `json:"model_id"`
	Family          string `json:"family,omitempty"`
	ContextWindow   int    `json:"context_window,omitempty"`
	MaxOutputTokens int    `json:"max_output_tokens,omitempty"`
}

// SkillRef names one skill of the role bundle.
type SkillRef struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Source  string `json:"source,omitempty"`
}

// MCPConfig is the gatekeeper.
type MCPConfig struct {
	URL       string   `json:"url"`
	TokenFile string   `json:"token_file"`
	Tools     []string `json:"tools,omitempty"` // the hire's grant
}

// EventsConfig says where events go: a Unix socket (preferred) or a file.
type EventsConfig struct {
	Socket string `json:"socket,omitempty"`
	File   string `json:"file,omitempty"`
}

// Settings are the role's settings.
type Settings struct {
	// Tools are the local tools this role gets (nil: by Write).
	Tools []string `json:"tools,omitempty"`
	// Write gives the role write tools.
	Write bool `json:"write"`
	// ShellAllow is the command screen's allow-list.
	ShellAllow []string `json:"shell_allow,omitempty"`
	// Governed replaces hooks.DefaultGoverned when non-nil.
	Governed []string `json:"governed,omitempty"`
	// OutputOnly limits writes to /out and /tmp (user_tester, acceptance).
	OutputOnly bool `json:"output_only,omitempty"`
	// Stop configures the stop gate.
	Stop StopSettings `json:"stop,omitempty"`
	// MaxSteps caps model steps when the budget has no max_turns (100).
	MaxSteps int `json:"max_steps,omitempty"`
	// CommandTimeoutS bounds run_command (300).
	CommandTimeoutS int `json:"command_timeout_s,omitempty"`
}

// StopSettings configure the stop gate.
type StopSettings struct {
	Commands       []hooks.Command `json:"commands,omitempty"`
	MaxAttempts    int             `json:"max_attempts,omitempty"`
	NoProgress     int             `json:"no_progress,omitempty"`
	BlockCap       int             `json:"block_cap,omitempty"`
	GateTimeoutS   int             `json:"gate_timeout_s,omitempty"`
	RequireHandoff bool            `json:"require_handoff,omitempty"`
	// Gated replaces hooks.GatedRoles when set.
	Gated []string `json:"gated,omitempty"`
}

// LoadRunContext reads and validates a run context file, refusing unknown
// fields.
func LoadRunContext(path string) (*RunContext, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseRunContext(data)
}

// ParseRunContext parses and validates a run context.
func ParseRunContext(data []byte) (*RunContext, error) {
	var rc RunContext
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rc); err != nil {
		return nil, fmt.Errorf("run context: %w", err)
	}
	if err := rc.Validate(); err != nil {
		return nil, err
	}
	return &rc, nil
}

// ErrNoRoute is returned when the run context has no model route: the host
// refuses to start rather than fall back to any literal model.
var ErrNoRoute = errors.New("agent host: the run context has no model route; refusing to start")

// Validate checks what the host needs to start.
func (rc *RunContext) Validate() error {
	if rc.Route == nil || rc.Route.ID == "" || rc.Route.Adapter == "" || rc.Route.ModelID == "" {
		return ErrNoRoute
	}
	var errs []string
	if rc.Role == "" {
		errs = append(errs, "role is required")
	}
	if rc.Gateway == nil || rc.Gateway.BaseURL == "" || rc.Gateway.RunTokenFile == "" {
		errs = append(errs, "gateway.base_url and gateway.run_token_file are required")
	} else if rc.Gateway.Model != "" && rc.Gateway.Model != rc.Route.ID {
		errs = append(errs, fmt.Sprintf("gateway.model %q is not the route %q", rc.Gateway.Model, rc.Route.ID))
	}
	switch rc.Route.Adapter {
	case "anthropic", "openai_chat", "openai_responses", "openai", "aggregator":
	default:
		errs = append(errs, fmt.Sprintf("route.adapter %q is not supported", rc.Route.Adapter))
	}
	if rc.Route.Adapter != "anthropic" && rc.Gateway != nil && rc.Gateway.OpenAIBaseURL == "" {
		errs = append(errs, "gateway.openai_base_url is required for an OpenAI-compatible route")
	}
	if rc.MCP != nil && (rc.MCP.URL == "" || rc.MCP.TokenFile == "") {
		errs = append(errs, "mcp.url and mcp.token_file are required when mcp is set")
	}
	if strings.TrimSpace(rc.Prompt) == "" {
		errs = append(errs, "prompt is required")
	}
	for _, s := range rc.Skills {
		if s.Name == "" || strings.ContainsAny(s.Name, `/\.`) {
			errs = append(errs, fmt.Sprintf("skill name %q is not allowed", s.Name))
		}
	}
	if strings.ContainsAny(rc.Role, `/\.`) {
		errs = append(errs, fmt.Sprintf("role %q is not allowed", rc.Role))
	}
	if len(errs) > 0 {
		return fmt.Errorf("run context: %s", strings.Join(errs, "; "))
	}
	if rc.Workdir == "" {
		rc.Workdir = "/work"
	}
	if rc.OutDir == "" {
		rc.OutDir = "/out"
	}
	if rc.HandoffFile == "" {
		rc.HandoffFile = "/run/factory/handoff.json"
	}
	return nil
}

// Facts are the job facts for the session-start context.
func (rc *RunContext) Facts() map[string]any {
	f := map[string]any{"role": rc.Role, "team": rc.Team, "hire": rc.HireKey, "run": rc.RunID, "job_kind": rc.JobKind,
		"project": rc.ProjectKey, "mission": rc.MissionKey, "work_order": rc.WorkOrderKey, "checkpoint": rc.CheckpointKey,
		"branch": rc.Branch, "base_sha": rc.BaseSHA, "areas": rc.Areas, "budget": rc.Budget, "workdir": rc.Workdir}
	if rc.Mode != "" {
		f["mode"] = rc.Mode
	}
	if len(rc.Assertions) > 0 {
		f["assertions"] = rc.Assertions
	}
	if len(rc.OpenFindings) > 0 {
		f["open_findings"] = rc.OpenFindings
	}
	return f
}
