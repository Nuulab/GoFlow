package factory

import (
	"time"
)

// ExecutionMode controls how agents execute a mission inside its workspace.
type ExecutionMode string

const (
	// ModePipeline is the default structured stage loop:
	// plan → loop[implement → validate → critic → qa] → decide → merge.
	ModePipeline ExecutionMode = "pipeline"

	// ModeLoop is single-thread agentic loop execution ("Ralph loop" / "dark loop"):
	// a single agent runs a continuous plan → act → observe cycle inside an
	// Agent Harness directly against deterministic back-pressure gates until
	// exit criteria pass or budgets/stall limits are reached.
	ModeLoop ExecutionMode = "loop"

	// ModeSwarm is dynamic peer-to-peer collaboration: decentralized agents
	// share a SwarmBoard, dynamically spawn specialist peers, debate proposals,
	// claim subtasks, and converge on workspace edits before the QA gate.
	ModeSwarm ExecutionMode = "swarm"

	// ModeForeman is a hierarchical orchestrator pipeline: a central Foreman /
	// Tech Lead decomposes a spec into sub-tasks, routes them to specialized
	// worker agents (Triage, Coder, QA, Security, Critic), and manages
	// structured handoffs between them before the QA gate.
	ModeForeman ExecutionMode = "foreman"
)

// Valid reports whether m is a recognized execution mode ("" defaults to ModePipeline).
func (m ExecutionMode) Valid() bool {
	switch m {
	case "", ModePipeline, ModeLoop, ModeSwarm, ModeForeman:
		return true
	}
	return false
}

// Effective returns m, or ModePipeline when empty.
func (m ExecutionMode) Effective() ExecutionMode {
	if m == "" {
		return ModePipeline
	}
	return m
}

// DeliveryMode controls how verified, receipt-backed code reaches the default branch.
type DeliveryMode string

const (
	// DeliveryDefault uses the project's AutoMergeTiers (t0–t2 auto-merge, t3 human review).
	DeliveryDefault DeliveryMode = ""

	// DeliveryPR (PR Factory) executes missions in parallel, opens PRs with
	// signed QA receipts, and requires human review on every individual PR
	// regardless of risk tier.
	DeliveryPR DeliveryMode = "pr"

	// DeliveryRelease (Release Factory) assembles multiple missions onto a
	// release/staging branch, runs batch verification, and lets a human
	// review and approve the entire release together before promoting to main.
	DeliveryRelease DeliveryMode = "release"

	// DeliveryFleet (Fleet Factory) merges with zero human review when a mission
	// passes strict automated tests AND satisfies narrow FleetPolicy guardrails
	// (allowed task labels, allowed paths, bounded diff size, tier <= t2).
	// Out-of-scope missions automatically defer to human review.
	DeliveryFleet DeliveryMode = "fleet"

	// DeliveryDark (Dark Factory) ships specs straight to main/production with
	// zero human review once passing receipts verify. Requires explicit risk
	// acknowledgement and tracks comprehension debt metrics.
	DeliveryDark DeliveryMode = "dark"
)

// Valid reports whether d is a recognized delivery mode.
func (d DeliveryMode) Valid() bool {
	switch d {
	case DeliveryDefault, "tiered", DeliveryPR, DeliveryRelease, DeliveryFleet, DeliveryDark:
		return true
	}
	return false
}

// Additional agent roles used by Loop, Swarm, Foreman, and Self-Improving modes.
const (
	RoleLoop       Role = "loop"
	RoleForeman    Role = "foreman"
	RoleTriage     Role = "triage"
	RoleSecurity   Role = "security"
	RoleQAEngineer Role = "qa_engineer"
	RoleSwarmPeer  Role = "swarm_peer"
	RoleMeta       Role = "meta"
)

// HarnessConfig configures the deterministic Agent Harness wrapper around any
// execution mode: back-pressure gates, budgets, stall detection, and path guards.
type HarnessConfig struct {
	// BackpressureChecks run between iterations; when empty, ProjectSettings.Checks are used.
	BackpressureChecks []Check `json:"backpressure_checks,omitempty"`
	// MaxIterations caps loop/round iterations (default depends on mode).
	MaxIterations int `json:"max_iterations,omitempty"`
	// MaxDurationSeconds caps wall-clock execution time for the harness.
	MaxDurationSeconds int `json:"max_duration_seconds,omitempty"`
	// MaxTokens caps total input+output tokens spent in the harness.
	MaxTokens int `json:"max_tokens,omitempty"`
	// StallLimit halts the harness when N consecutive iterations repeat the
	// same failing check fingerprint or make zero workspace progress (default 3).
	StallLimit int `json:"stall_limit,omitempty"`
	// DeniedPaths are path prefixes/globs agents may not modify (enforced post-turn).
	DeniedPaths []string `json:"denied_paths,omitempty"`
	// RequireChecks requires at least one passing back-pressure check to consider done.
	RequireChecks bool `json:"require_checks,omitempty"`

	// UseCodingHarness runs factory agent stages on pkg/harness.Session instead
	// of stateless ai.GenerateText, enabling tree-structured JSONL transcripts,
	// surgical edit diffs, and hot-reloadable .goflow/extensions/*.js hooks.
	UseCodingHarness bool `json:"use_coding_harness,omitempty"`
	// CodingHarnessProfile sets the harness safety profile ("safe" default, or "yolo").
	CodingHarnessProfile string `json:"coding_harness_profile,omitempty"`
	// CodingHarnessExtensions lists additional directories containing *.js extensions.
	CodingHarnessExtensions []string `json:"coding_harness_extensions,omitempty"`
	// CodingHarnessSessionDir, when set, persists per-stage tree JSONL transcripts
	// outside the mission git worktree.
	CodingHarnessSessionDir string `json:"coding_harness_session_dir,omitempty"`
}

// LoopConfig configures single-thread Agentic Loop ("Ralph loop" / "dark loop") runs.
type LoopConfig struct {
	// MaxIterations bounds the plan → act → observe loop (default 10; can be 50-100+ for dark loops).
	MaxIterations int `json:"max_iterations,omitempty"`
	// MaxDurationSeconds bounds wall-clock runtime (0 = StageTimeout).
	MaxDurationSeconds int `json:"max_duration_seconds,omitempty"`
	// MaxTokens bounds token spend across all loop iterations (0 = unbounded).
	MaxTokens int `json:"max_tokens,omitempty"`
	// StallWindow halts after N consecutive stalled iterations (default 3).
	StallWindow int `json:"stall_window,omitempty"`
	// AutoCommitEachStep creates incremental git commits after each mutating iteration.
	AutoCommitEachStep bool `json:"auto_commit_each_step,omitempty"`
	// SkipReviewStages skips separate validate/critic stages and relies directly on
	// harness back-pressure checks + signed QA receipt.
	SkipReviewStages bool `json:"skip_review_stages,omitempty"`
}

// SwarmConfig configures dynamic peer-to-peer Agent Swarms.
type SwarmConfig struct {
	// InitialRoles seeds the peer roster (default: ["explorer", "architect", "implementer"]).
	InitialRoles []string `json:"initial_roles,omitempty"`
	// MaxPeers caps total peers including dynamically spawned sub-agents (default 6).
	MaxPeers int `json:"max_peers,omitempty"`
	// MaxRounds caps collaboration/debate rounds (default 4).
	MaxRounds int `json:"max_rounds,omitempty"`
	// ConsensusThreshold is the fraction of peers required to approve a proposal (default 0.5).
	ConsensusThreshold float64 `json:"consensus_threshold,omitempty"`
	// AllowDynamicSpawn allows peers to spawn new specialist peers via spawn_peer (default true when nil).
	AllowDynamicSpawn *bool `json:"allow_dynamic_spawn,omitempty"`
}

// ForemanConfig configures hierarchical Foreman / Orchestrator pipelines.
type ForemanConfig struct {
	// Specialists lists worker roles the Foreman may dispatch to
	// (default: ["triage", "dev", "qa_engineer", "security", "critic"]).
	Specialists []Role `json:"specialists,omitempty"`
	// MaxSubtasks caps how many subtasks the Foreman may decompose into (default 8).
	MaxSubtasks int `json:"max_subtasks,omitempty"`
	// MaxReassignments caps how many times the Foreman may re-dispatch fixes (default 2).
	MaxReassignments int `json:"max_reassignments,omitempty"`
	// ParallelReadOnly runs independent read-only specialist tasks concurrently.
	ParallelReadOnly bool `json:"parallel_read_only,omitempty"`
}

// FleetPolicy bounds zero-human auto-merging in Fleet Factory mode to narrow,
// easily verifiable tasks (dependency upgrades, migrations, refactoring).
type FleetPolicy struct {
	// AllowedLabels restricts auto-merge to work orders carrying at least one
	// of these labels (e.g. "dependency-upgrade", "migration", "refactor").
	// When empty, default safe fleet labels are used.
	AllowedLabels []string `json:"allowed_labels,omitempty"`
	// AllowedPaths restricts changed files to matching prefixes/globs (empty = any path).
	AllowedPaths []string `json:"allowed_paths,omitempty"`
	// DeniedPaths forbids auto-merging changes touching matching prefixes/globs.
	DeniedPaths []string `json:"denied_paths,omitempty"`
	// MaxFilesChanged caps files touched for zero-human merge (default 20).
	MaxFilesChanged int `json:"max_files_changed,omitempty"`
	// MaxLinesChanged caps added+deleted lines for zero-human merge (default 500).
	MaxLinesChanged int `json:"max_lines_changed,omitempty"`
	// MaxTier caps risk tier eligible for fleet auto-merge (default t2).
	MaxTier RiskTier `json:"max_tier,omitempty"`
}

// DefaultFleetLabels are the narrow verifiable task labels permitted by Fleet Factory by default.
var DefaultFleetLabels = []string{"dependency-upgrade", "deps", "migration", "refactor", "codemod", "chore"}

// DarkPolicy configures Dark Factory (zero-human spec-to-production) behavior
// and comprehension-debt guardrails.
type DarkPolicy struct {
	// AcknowledgeRisk must be true to activate Dark Factory auto-shipping.
	AcknowledgeRisk bool `json:"acknowledge_risk"`
	// AllowT3AutoMerge permits auto-merging even t3 work on a verified passing receipt.
	AllowT3AutoMerge bool `json:"allow_t3_auto_merge,omitempty"`
	// MaxDebtLines emits a comprehension-debt warning when cumulative unreviewed
	// lines exceed this threshold (default 2000).
	MaxDebtLines int `json:"max_debt_lines,omitempty"`
	// PauseOnDebtThreshold defers merges to human review once unreviewed lines
	// cross MaxDebtLines until a human audits/resets comprehension debt.
	PauseOnDebtThreshold bool `json:"pause_on_debt_threshold,omitempty"`
}

// SelfImprovementConfig configures telemetry-driven meta-agent optimization.
type SelfImprovementConfig struct {
	Enabled bool `json:"enabled"`
	// AutoApply automatically applies low-risk tuning proposals (e.g. prompt/harness tuning)
	// and tracks pre-apply snapshots for automatic rollback.
	AutoApply bool `json:"auto_apply,omitempty"`
	// MinMissions is the minimum completed missions before generating proposals (default 3).
	MinMissions int `json:"min_missions,omitempty"`
	// FailureRateThreshold triggers optimization recommendations when block/failure rate exceeds it (default 0.25).
	FailureRateThreshold float64 `json:"failure_rate_threshold,omitempty"`
}

// DiffStats captures deterministic git diff metrics for Harness, Fleet, and Dark Factory checks.
type DiffStats struct {
	FilesChanged int      `json:"files_changed"`
	LinesAdded   int      `json:"lines_added"`
	LinesDeleted int      `json:"lines_deleted"`
	ChangedPaths []string `json:"changed_paths,omitempty"`
}

// TotalLines returns added + deleted lines.
func (d DiffStats) TotalLines() int { return d.LinesAdded + d.LinesDeleted }

// HarnessIteration records one cycle inside an Agent Harness.
type HarnessIteration struct {
	Number      int           `json:"number"`
	Summary     string        `json:"summary,omitempty"`
	Passed      bool          `json:"passed"`
	Checks      []CheckResult `json:"checks,omitempty"`
	Fingerprint string        `json:"fingerprint,omitempty"`
	TokensUsed  int           `json:"tokens_used,omitempty"`
	DurationMs  int64         `json:"duration_ms,omitempty"`
}

// HarnessReport summarizes a harness-wrapped execution run.
type HarnessReport struct {
	Mode         ExecutionMode      `json:"mode"`
	Iterations   int                `json:"iterations"`
	Passed       bool               `json:"passed"`
	StopReason   string             `json:"stop_reason"`
	StallCount   int                `json:"stall_count,omitempty"`
	TokensUsed   int                `json:"tokens_used"`
	DurationMs   int64              `json:"duration_ms"`
	DiffStats    DiffStats          `json:"diff_stats"`
	PolicyErrors []string           `json:"policy_errors,omitempty"`
	History      []HarnessIteration `json:"history,omitempty"`
	CompletedAt  time.Time          `json:"completed_at"`
}

// ComprehensionDebt tracks unreviewed code shipped under Dark Factory mode.
type ComprehensionDebt struct {
	UnreviewedMerges int       `json:"unreviewed_merges"`
	UnreviewedLines  int       `json:"unreviewed_lines"`
	UnreviewedFiles  int       `json:"unreviewed_files"`
	UnreviewedT3     int       `json:"unreviewed_t3"`
	LastAuditedAt    time.Time `json:"last_audited_at,omitempty"`
	LastShippedAt    time.Time `json:"last_shipped_at,omitempty"`
	WarningActive    bool      `json:"warning_active,omitempty"`
}

// Additional event types for multi-mode factories, swarms, foreman, triggers, releases, and self-improvement.
const (
	EventHarnessIteration         = "harness.iteration"
	EventSwarmPeerSpawned         = "swarm.peer_spawned"
	EventSwarmMessage             = "swarm.message"
	EventSwarmConverged           = "swarm.converged"
	EventForemanPlanned           = "foreman.planned"
	EventForemanHandoff           = "foreman.handoff"
	EventTriggerFired             = "trigger.fired"
	EventReleaseCreated           = "release.created"
	EventReleaseUpdated           = "release.updated"
	EventReleasePromoted          = "release.promoted"
	EventComprehensionDebtWarning = "dark.comprehension_debt_warning"
	EventOptimizationProposed     = "self_improve.proposed"
	EventOptimizationApplied      = "self_improve.applied"
	EventOptimizationRolledBack   = "self_improve.rolled_back"
)

// Additional approval kind for Release Factory batch reviews.
const ApprovalKindRelease = "release_batch"
