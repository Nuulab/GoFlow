package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/nuulab/goflow/pkg/factory/agenthost"
	"github.com/nuulab/goflow/pkg/factory/egress"
)

// JobType is the queue job type the runner handles.
const JobType = "factory.run"

// Job is the payload of a factory.run queue job. The control plane writes
// it; the agent never sees or changes it.
type Job struct {
	ID           string               `json:"id"`
	RunID        string               `json:"run_id"`
	Kind         string               `json:"kind"`
	Mode         string               `json:"mode,omitempty"`
	Role         string               `json:"role"`
	Team         string               `json:"team,omitempty"`
	HireID       string               `json:"hire_id,omitempty"`
	HireKey      string               `json:"hire_key,omitempty"`
	Project      string               `json:"project,omitempty"`
	Mission      string               `json:"mission,omitempty"`
	WorkOrder    string               `json:"work_order,omitempty"`
	Checkpoint   string               `json:"checkpoint,omitempty"`
	Repo         string               `json:"repo,omitempty"` // the runner repository's name (RepoDir/<repo>.git)
	Branch       string               `json:"branch,omitempty"`
	BaseSHA      string               `json:"base_sha,omitempty"`
	Areas        []string             `json:"areas,omitempty"`
	Toolchain    string               `json:"toolchain"` // "go", "node", "python"
	Size         string               `json:"size,omitempty"`
	Prompt       string               `json:"prompt"`
	Route        *agenthost.Route     `json:"route"`
	Skills       []agenthost.SkillRef `json:"skills,omitempty"`
	MCPTools     []string             `json:"mcp_tools,omitempty"`
	Budget       agenthost.Budget     `json:"budget"`
	Settings     agenthost.Settings   `json:"settings"`
	OpenFindings []string             `json:"open_findings,omitempty"`
	// Push runs the push gate after the session.
	Push bool `json:"push,omitempty"`
	// Trailers are the trailer values every pushed commit must carry.
	Trailers map[string]string `json:"trailers,omitempty"`
	// AuthorEmail every pushed commit must have (empty: not checked).
	AuthorEmail string `json:"author_email,omitempty"`
	// JobHosts are extra egress hosts for this job (import, verify).
	JobHosts []string `json:"job_hosts,omitempty"`
}

// Tokens are the run's credentials.
type Tokens struct {
	Run        string    `json:"run_token"`
	MCP        string    `json:"mcp_token"`
	MCPExpires time.Time `json:"mcp_expires_at,omitzero"`
}

// TokenSource is the control plane's token API: called once per run to
// mint, every 30 minutes to renew the MCP token, and at the end to revoke.
type TokenSource interface {
	MintTokens(ctx context.Context, job *Job, sandbox string) (Tokens, error)
	RenewMCP(ctx context.Context, job *Job) (token string, expires time.Time, err error)
	Revoke(ctx context.Context, job *Job) error
}

// ErrLeaseLost is returned by a LeaseKeeper when the lease is gone.
var ErrLeaseLost = errors.New("runner: lease lost")

// LeaseKeeper renews a job's lease.
type LeaseKeeper interface {
	RenewLease(ctx context.Context, job *Job) error
}

// ResultSink receives each job's result.
type ResultSink interface {
	PostResult(ctx context.Context, res *Result) error
}

// EvidenceStore receives the files the agent wrote under /out
// (pkg/factory/blob implements it once it lands; DirEvidence meanwhile).
type EvidenceStore interface {
	Put(ctx context.Context, jobID, name string, r io.Reader, size int64) error
}

// Egress is the egress proxy's control API (egress.ControlClient).
type Egress interface {
	Register(ctx context.Context, reg egress.Registration) error
	SetPhase(ctx context.Context, sandbox, phase string) error
	Unregister(ctx context.Context, sandbox string) error
}

// Workspace prepares the host worktree a job's sandbox mounts at /work
// (a checkout of the job's base on its branch). Optional: without one the
// directory must already exist.
type Workspace interface {
	Prepare(ctx context.Context, job *Job, dir string) error
}

// Result is what the runner reports for a job.
type Result struct {
	JobID      string          `json:"job_id"`
	RunID      string          `json:"run_id"`
	Sandbox    string          `json:"sandbox"`
	Status     string          `json:"status"` // succeeded, failed, lost, cancelled
	Cause      string          `json:"cause,omitempty"`
	ExitCode   int             `json:"exit_code"`
	EndReason  string          `json:"end_reason,omitempty"`
	Handoff    json.RawMessage `json:"handoff,omitempty"`
	Events     int             `json:"events"`
	Evidence   []string        `json:"evidence,omitempty"`
	Push       *PushReport     `json:"push,omitempty"`
	Verified   bool            `json:"verified"`
	Error      string          `json:"error,omitempty"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt time.Time       `json:"finished_at"`
}

// Statuses.
const (
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusLost      = "lost"
	StatusCancelled = "cancelled"
)

// Event is one line of the agent host's stream, as the runner reads it.
type Event = agenthost.Event
