package factory

import (
	"time"
)

// RiskTier is a risk tier: t0 (docs and tests), t1 (display-only
// UI), t2 (business logic, the default) and t3 (money, sign-in, access
// control, secrets, infrastructure, migrations, the pipeline).
type RiskTier string

const (
	TierT0 RiskTier = "t0"
	TierT1 RiskTier = "t1"
	TierT2 RiskTier = "t2"
	TierT3 RiskTier = "t3"
)

// Valid reports whether t is one of t0–t3.
func (t RiskTier) Valid() bool {
	switch t {
	case TierT0, TierT1, TierT2, TierT3:
		return true
	}
	return false
}

// DefaultAutoMergeTiers are the tiers that merge on a passing receipt with no
// person (t0–t2). t3 never merges automatically.
var DefaultAutoMergeTiers = []RiskTier{TierT0, TierT1, TierT2}

// RepoProvider says where a project's repository lives.
type RepoProvider string

const (
	ProviderGitHub RepoProvider = "github"
	ProviderLocal  RepoProvider = "local"
)

// Repo binds a project to its repository.
type Repo struct {
	Provider      RepoProvider `json:"provider"`
	Owner         string       `json:"owner,omitempty"`
	Name          string       `json:"name,omitempty"`
	Path          string       `json:"path,omitempty"`
	DefaultBranch string       `json:"default_branch"`
}

// FullName returns "owner/name" for GitHub repositories, else the local path.
func (r Repo) FullName() string {
	if r.Provider == ProviderGitHub {
		return r.Owner + "/" + r.Name
	}
	return r.Path
}

// Check is one required check of the QA gate: a command run in the mission's
// workspace at the exact head commit.
type Check struct {
	Name           string `json:"name"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// ProjectSettings configure how the factory works on a project.
type ProjectSettings struct {
	Checks         []Check    `json:"checks"`
	AutoMergeTiers []RiskTier `json:"auto_merge_tiers"`
	// ShellAllow lists the executables agents may run in their workspace
	// (base names, e.g. "go", "npm"). Empty means agents run no commands.
	ShellAllow []string `json:"shell_allow"`
	// Model is a pkg/gateway model spec ("anthropic/claude-opus-5-5"); empty
	// uses the factory's default.
	Model string `json:"model,omitempty"`
	// Simulated runs every agent on the scripted model (no API key needed).
	Simulated bool `json:"simulated"`

	// ExecutionMode chooses how missions run: pipeline (default), loop, swarm, or foreman.
	ExecutionMode ExecutionMode `json:"execution_mode,omitempty"`
	// DeliveryMode chooses how verified code ships: "" (tiered default), pr, release, fleet, or dark.
	DeliveryMode DeliveryMode `json:"delivery_mode,omitempty"`
	// Harness configures the deterministic wrapper (back-pressure gates, budgets, stall detection, denied paths).
	Harness *HarnessConfig `json:"harness,omitempty"`
	// Loop configures single-thread Agentic Loop / "Ralph loop" runs.
	Loop *LoopConfig `json:"loop,omitempty"`
	// Swarm configures dynamic peer-to-peer Agent Swarm runs.
	Swarm *SwarmConfig `json:"swarm,omitempty"`
	// Foreman configures hierarchical Foreman / Orchestrator runs.
	Foreman *ForemanConfig `json:"foreman,omitempty"`
	// Fleet bounds zero-human auto-merge scope in Fleet Factory delivery mode.
	Fleet *FleetPolicy `json:"fleet,omitempty"`
	// Dark configures Dark Factory delivery mode and comprehension-debt limits.
	Dark *DarkPolicy `json:"dark,omitempty"`
	// SelfImprovement configures telemetry-driven meta-agent optimization.
	SelfImprovement *SelfImprovementConfig `json:"self_improvement,omitempty"`
	// RolePromptOverrides replaces or augments default system prompts per role
	// (updated manually or by Self-Improving Factory proposals).
	RolePromptOverrides map[Role]string `json:"role_prompt_overrides,omitempty"`
}

// Project is a repository the factory works on.
type Project struct {
	ID          string          `json:"id"`
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Repo        Repo            `json:"repo"`
	Settings    ProjectSettings `json:"settings"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// WorkOrderStatus is a work order's status (MVP subset).
type WorkOrderStatus string

const (
	WONew       WorkOrderStatus = "new"
	WOApproved  WorkOrderStatus = "approved"
	WOReady     WorkOrderStatus = "ready"
	WOPlanning  WorkOrderStatus = "planning"
	WOInMission WorkOrderStatus = "in_mission"
	WOInReview  WorkOrderStatus = "in_review"
	WODone      WorkOrderStatus = "done"
	WOBlocked   WorkOrderStatus = "blocked"
	WOCancelled WorkOrderStatus = "cancelled"
)

// Priority is the work order's triage class.
type Priority string

const (
	PriorityCritical Priority = "critical"
	PriorityHigh     Priority = "high"
	PriorityNormal   Priority = "normal"
	PriorityLow      Priority = "low"
)

func (p Priority) valid() bool {
	switch p {
	case PriorityCritical, PriorityHigh, PriorityNormal, PriorityLow:
		return true
	}
	return false
}

// Assignee says who works a work order: the factory's agents
// ({type: "agent", id: "factory"}) or a person ({type: "person", id: ...}).
// Only work assigned to the factory can be started.
type Assignee struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

const (
	AssigneeAgent  = "agent"
	AssigneePerson = "person"
)

// WorkOrder is one piece of work.
type WorkOrder struct {
	ID                 string          `json:"id"`
	Key                string          `json:"key"`
	ProjectID          string          `json:"project_id"`
	Title              string          `json:"title"`
	Description        string          `json:"description"`
	AcceptanceCriteria []string        `json:"acceptance_criteria"`
	RiskTier           RiskTier        `json:"risk_tier"`
	Priority           Priority        `json:"priority"`
	Labels             []string        `json:"labels"`
	Status             WorkOrderStatus `json:"status"`
	BlockedReason      string          `json:"blocked_reason,omitempty"`
	BlockedFromStatus  WorkOrderStatus `json:"blocked_from_status,omitempty"`
	Assignee           Assignee        `json:"assignee"`
	MissionIDs         []string        `json:"mission_ids"`
	// ExecutionMode optionally overrides ProjectSettings.ExecutionMode for this work order.
	ExecutionMode ExecutionMode `json:"execution_mode,omitempty"`
	// ReleaseID links this work order to a Release Factory batch when set.
	ReleaseID string `json:"release_id,omitempty"`
	// TriggerID links this work order to the event trigger that created it (self-healing CI loops).
	TriggerID string    `json:"trigger_id,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// MissionStatus is a mission's status (MVP subset).
type MissionStatus string

const (
	MissionDraft            MissionStatus = "draft"
	MissionPlanning         MissionStatus = "planning"
	MissionInProgress       MissionStatus = "in_progress"
	MissionAwaitingReview   MissionStatus = "awaiting_review"
	MissionChangesRequested MissionStatus = "changes_requested"
	MissionMergeQueued      MissionStatus = "merge_queued"
	MissionMerged           MissionStatus = "merged"
	MissionBlocked          MissionStatus = "blocked"
	MissionCancelled        MissionStatus = "cancelled"
)

// Terminal reports whether no further transition leaves s.
func (s MissionStatus) Terminal() bool { return s == MissionMerged || s == MissionCancelled }

// Active reports whether a mission in s holds its work order (not merged,
// cancelled or blocked).
func (s MissionStatus) Active() bool {
	return !s.Terminal() && s != MissionBlocked
}

// Stage names, in order.
const (
	StagePlan      = "plan"
	StageImplement = "implement"
	StageValidate  = "validate"
	StageCritic    = "critic"
	StageQA        = "qa"
	StageMerge     = "merge"
)

// StageNames lists the mission stages in order.
var StageNames = []string{StagePlan, StageImplement, StageValidate, StageCritic, StageQA, StageMerge}

// StageStatus is a stage's outcome.
type StageStatus string

const (
	StagePending   StageStatus = "pending"
	StageRunning   StageStatus = "running"
	StagePassed    StageStatus = "passed"
	StageFailed    StageStatus = "failed"
	StageError     StageStatus = "error"
	StageSkipped   StageStatus = "skipped"
	StageWaiting   StageStatus = "waiting"
	StageCancelled StageStatus = "cancelled"
)

// Role is an agent role.
type Role string

const (
	RoleSA         Role = "sa"         // plans the mission
	RoleDev        Role = "dev"        // builds it
	RoleFixer      Role = "fixer"      // fixes a failing attempt
	RoleAcceptance Role = "acceptance" // the independent validator
	RoleCritic     Role = "critic"     // the code-standard review
	RoleGate       Role = "gate"       // roleless QA gate job (no model)
	RoleSystem     Role = "system"     // the worker's own rules (merge decision)
)

// Stage is one stage of a mission.
type Stage struct {
	Name       string      `json:"name"`
	Status     StageStatus `json:"status"`
	Attempts   int         `json:"attempts"`
	Role       Role        `json:"role"`
	StartedAt  *time.Time  `json:"started_at,omitempty"`
	FinishedAt *time.Time  `json:"finished_at,omitempty"`
	Summary    string      `json:"summary,omitempty"`
	Error      string      `json:"error,omitempty"`
	TraceID    string      `json:"trace_id,omitempty"`
	SpanID     string      `json:"span_id,omitempty"`
}

// PullRequest is the mission's GitHub pull request.
type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// Decision is the merge decision's outcome.
type Decision string

const (
	DecisionAutoMerge     Decision = "auto_merge"
	DecisionNeedsApproval Decision = "needs_approval"
	DecisionBlocked       Decision = "blocked"
)

// MergeDecision records what the merge decision decided and why.
type MergeDecision struct {
	Tier       RiskTier  `json:"tier"`
	Decision   Decision  `json:"decision"`
	Reason     string    `json:"reason"`
	Mismatches []string  `json:"mismatches,omitempty"`
	DecidedAt  time.Time `json:"decided_at"`
}

// Usage counts model tokens.
type Usage struct {
	TokensIn  int `json:"tokens_in"`
	TokensOut int `json:"tokens_out"`
}

// Mission is one run of a work order through the loop.
type Mission struct {
	ID                string          `json:"id"`
	Key               string          `json:"key"`
	ProjectID         string          `json:"project_id"`
	WorkOrderID       string          `json:"work_order_id"`
	Status            MissionStatus   `json:"status"`
	BlockedReason     string          `json:"blocked_reason,omitempty"`
	BlockedFromStatus MissionStatus   `json:"blocked_from_status,omitempty"`
	RiskTier          RiskTier        `json:"risk_tier"`
	Attempt           int             `json:"attempt"`
	QAFailures        int             `json:"qa_failures"`
	Branch            string          `json:"branch"`
	BaseSHA           string          `json:"base_sha,omitempty"`
	HeadSHA           string          `json:"head_sha,omitempty"`
	PR                *PullRequest    `json:"pr,omitempty"`
	Stages            []Stage         `json:"stages"`
	ReceiptID         string          `json:"receipt_id,omitempty"`
	MergeDecision     *MergeDecision  `json:"merge_decision,omitempty"`
	MergeSHA          string          `json:"merge_sha,omitempty"`
	RunID             string          `json:"run_id,omitempty"`
	TraceID           string          `json:"trace_id,omitempty"`
	Usage             Usage           `json:"usage"`
	Workspace         string          `json:"workspace,omitempty"`
	Plan              *Plan           `json:"plan,omitempty"`
	ExecutionMode     ExecutionMode   `json:"execution_mode,omitempty"`
	DeliveryMode      DeliveryMode    `json:"delivery_mode,omitempty"`
	ReleaseID         string          `json:"release_id,omitempty"`
	TriggerID         string          `json:"trigger_id,omitempty"`
	TargetBranch      string          `json:"target_branch,omitempty"`
	DiffStats         *DiffStats      `json:"diff_stats,omitempty"`
	HarnessReport     *HarnessReport  `json:"harness_report,omitempty"`
	SwarmSummary      *SwarmSummary   `json:"swarm_summary,omitempty"`
	ForemanSummary    *ForemanSummary `json:"foreman_summary,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
	FinishedAt        *time.Time      `json:"finished_at,omitempty"`
}

// Stage returns the named stage, or nil.
func (m *Mission) Stage(name string) *Stage {
	for i := range m.Stages {
		if m.Stages[i].Name == name {
			return &m.Stages[i]
		}
	}
	return nil
}

// Plan is the plan stage's output.
type Plan struct {
	Summary string   `json:"summary"`
	Steps   []string `json:"steps,omitempty"`
	Files   []string `json:"files,omitempty"`
}

// CheckStatus is one check's result in a receipt.
type CheckStatus string

const (
	CheckPass    CheckStatus = "pass"
	CheckFail    CheckStatus = "fail"
	CheckError   CheckStatus = "error"
	CheckSkipped CheckStatus = "skipped"
)

// CheckResult is one check's entry in a receipt.
type CheckResult struct {
	Name       string      `json:"name"`
	Status     CheckStatus `json:"status"`
	DurationMs int64       `json:"duration_ms"`
	OutputTail string      `json:"output_tail"`
}

// Verdict is a receipt's verdict.
type Verdict string

const (
	VerdictPass Verdict = "pass"
	VerdictFail Verdict = "fail"
)

// Receipt is the QA gate's signed statement of what was checked on exactly
// one head commit and what each check found.
type Receipt struct {
	ID        string        `json:"id"`
	MissionID string        `json:"mission_id"`
	Repo      string        `json:"repo"`
	Branch    string        `json:"branch"`
	HeadSHA   string        `json:"head_sha"`
	Checks    []CheckResult `json:"checks"`
	Verdict   Verdict       `json:"verdict"`
	CreatedAt time.Time     `json:"created_at"`
	KeyID     string        `json:"key_id"`
	Signature string        `json:"signature"`
}

// ApprovalStatus is an approval's state.
type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalRejected ApprovalStatus = "rejected"
	// ApprovalCancelled closes a pending approval whose mission was
	// cancelled or retried. Nobody decided it; it is never an approval.
	ApprovalCancelled ApprovalStatus = "cancelled"
)

// ApprovalKindMergeT3 is the t3 review: one person approves the receipt and the diff.
const ApprovalKindMergeT3 = "merge_t3"

// Approval is a person's decision the merge decision waits for.
type Approval struct {
	ID          string         `json:"id"`
	MissionID   string         `json:"mission_id"`
	ProjectID   string         `json:"project_id"`
	WorkOrderID string         `json:"work_order_id"`
	Kind        string         `json:"kind"`
	Status      ApprovalStatus `json:"status"`
	RequestedAt time.Time      `json:"requested_at"`
	DecidedBy   string         `json:"decided_by,omitempty"`
	DecidedAt   *time.Time     `json:"decided_at,omitempty"`
	Comment     string         `json:"comment,omitempty"`
	ReceiptID   string         `json:"receipt_id"`
	HeadSHA     string         `json:"head_sha"`
}

// Event is one state change, published on the bus and served as SSE.
type Event struct {
	Seq         uint64    `json:"seq"`
	Type        string    `json:"type"`
	At          time.Time `json:"at"`
	ProjectID   string    `json:"project_id,omitempty"`
	WorkOrderID string    `json:"work_order_id,omitempty"`
	MissionID   string    `json:"mission_id,omitempty"`
	Data        any       `json:"data,omitempty"`
}

// Event types.
const (
	EventProjectCreated    = "project.created"
	EventProjectUpdated    = "project.updated"
	EventProjectDeleted    = "project.deleted"
	EventWorkOrderCreated  = "work_order.created"
	EventWorkOrderUpdated  = "work_order.updated"
	EventMissionCreated    = "mission.created"
	EventMissionUpdated    = "mission.updated"
	EventReceiptIssued     = "receipt.issued"
	EventApprovalRequested = "approval.requested"
	EventApprovalDecided   = "approval.decided"
	EventMergeDecided      = "merge.decided"
)

// Stats summarizes the factory.
type Stats struct {
	WorkOrders     map[WorkOrderStatus]int `json:"work_orders"`
	Missions       map[MissionStatus]int   `json:"missions"`
	PendingReviews int                     `json:"pending_approvals"`
	MergedLast24h  int                     `json:"merged_last_24h"`
	MergedLast7d   int                     `json:"merged_last_7d"`
	// Throughput is merged missions per day over the last 7 days.
	Throughput  float64   `json:"throughput_per_day_7d"`
	GeneratedAt time.Time `json:"generated_at"`
}
