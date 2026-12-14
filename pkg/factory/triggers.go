package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/factory/sentinel"
)

// TriggerKind identifies the system event source that spins up a self-healing mission.
type TriggerKind string

const (
	TriggerCIFailure     TriggerKind = "ci_failure"
	TriggerErrorLog      TriggerKind = "error_log"
	TriggerSecurityAlert TriggerKind = "security_alert"
	TriggerSentinelAlert TriggerKind = "sentinel_alert"
	TriggerCustom        TriggerKind = "custom"
)

// Valid reports whether k is a supported trigger kind.
func (k TriggerKind) Valid() bool {
	switch k {
	case TriggerCIFailure, TriggerErrorLog, TriggerSecurityAlert, TriggerSentinelAlert, TriggerCustom:
		return true
	}
	return false
}

// DefaultTriggerCooldown prevents duplicate self-healing missions for identical failure fingerprints.
const DefaultTriggerCooldown = 15 * time.Minute

// TriggerRule configures automatic event-driven / self-healing mission creation on a project.
type TriggerRule struct {
	ID              string        `json:"id"`
	ProjectID       string        `json:"project_id"`
	Name            string        `json:"name"`
	Kind            TriggerKind   `json:"kind"`
	Enabled         bool          `json:"enabled"`
	BranchFilter    string        `json:"branch_filter,omitempty"`    // optional branch prefix/exact match
	SeverityFilter  []string      `json:"severity_filter,omitempty"`  // e.g. ["critical", "high"]
	ExecutionMode   ExecutionMode `json:"execution_mode,omitempty"`   // default ModeLoop
	RiskTier        RiskTier      `json:"risk_tier,omitempty"`        // default TierT2
	Priority        Priority      `json:"priority,omitempty"`         // default PriorityHigh
	Labels          []string      `json:"labels,omitempty"`           // added to created work orders
	CooldownSeconds int           `json:"cooldown_seconds,omitempty"` // default 900s (15m)
	MaxConcurrent   int           `json:"max_concurrent,omitempty"`   // default 2
	AutoStart       bool          `json:"auto_start"`                 // start mission immediately (default true)
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// TriggerRuleInput creates a TriggerRule.
type TriggerRuleInput struct {
	Name            string        `json:"name"`
	Kind            TriggerKind   `json:"kind"`
	Enabled         *bool         `json:"enabled,omitempty"`
	BranchFilter    string        `json:"branch_filter,omitempty"`
	SeverityFilter  []string      `json:"severity_filter,omitempty"`
	ExecutionMode   ExecutionMode `json:"execution_mode,omitempty"`
	RiskTier        RiskTier      `json:"risk_tier,omitempty"`
	Priority        Priority      `json:"priority,omitempty"`
	Labels          []string      `json:"labels,omitempty"`
	CooldownSeconds int           `json:"cooldown_seconds,omitempty"`
	MaxConcurrent   int           `json:"max_concurrent,omitempty"`
	AutoStart       *bool         `json:"auto_start,omitempty"`
}

// SystemEvent is an inbound failure/alert payload from CI, production logs,
// security scanners, or the Sentinel watchdog.
type SystemEvent struct {
	Kind        TriggerKind    `json:"kind"`
	Source      string         `json:"source,omitempty"`      // e.g. "github_actions", "sentry", "dependabot", "sentinel"
	Fingerprint string         `json:"fingerprint,omitempty"` // dedup key (auto-hashed if empty)
	Title       string         `json:"title"`
	Summary     string         `json:"summary,omitempty"`
	Severity    string         `json:"severity,omitempty"` // critical, high, warning, low
	Branch      string         `json:"branch,omitempty"`
	CommitSHA   string         `json:"commit_sha,omitempty"`
	Logs        string         `json:"logs,omitempty"`
	URL         string         `json:"url,omitempty"`
	Labels      []string       `json:"labels,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	OccurredAt  time.Time      `json:"occurred_at,omitempty"`
}

// TriggerResult describes what IngestEvent did for one SystemEvent.
type TriggerResult struct {
	Matched      bool       `json:"matched"`
	Deduplicated bool       `json:"deduplicated,omitempty"`
	Throttled    bool       `json:"throttled,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	RuleID       string     `json:"rule_id,omitempty"`
	Fingerprint  string     `json:"fingerprint,omitempty"`
	WorkOrder    *WorkOrder `json:"work_order,omitempty"`
	Mission      *Mission   `json:"mission,omitempty"`
}

// CreateTriggerRule registers an event-driven self-healing rule on a project.
func (f *Factory) CreateTriggerRule(ctx context.Context, projectID string, in TriggerRuleInput) (*TriggerRule, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	if !in.Kind.Valid() {
		return nil, errorf(ErrValidation, "trigger kind must be ci_failure, error_log, security_alert, sentinel_alert, or custom")
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = string(in.Kind)
	}
	if !in.ExecutionMode.Valid() {
		return nil, errorf(ErrValidation, "invalid execution_mode %q", in.ExecutionMode)
	}
	if in.ExecutionMode == "" {
		in.ExecutionMode = ModeLoop
	}
	if in.RiskTier == "" {
		in.RiskTier = TierT2
	}
	if !in.RiskTier.Valid() {
		return nil, errorf(ErrValidation, "invalid risk_tier %q", in.RiskTier)
	}
	if in.Priority == "" {
		in.Priority = PriorityHigh
	}
	if !in.Priority.valid() {
		return nil, errorf(ErrValidation, "invalid priority %q", in.Priority)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	autoStart := true
	if in.AutoStart != nil {
		autoStart = *in.AutoStart
	}
	cooldown := in.CooldownSeconds
	if cooldown <= 0 {
		cooldown = int(DefaultTriggerCooldown.Seconds())
	}
	maxConc := in.MaxConcurrent
	if maxConc <= 0 {
		maxConc = 2
	}
	now := f.now()
	rule := &TriggerRule{
		ID:              newID(),
		ProjectID:       projectID,
		Name:            strings.TrimSpace(in.Name),
		Kind:            in.Kind,
		Enabled:         enabled,
		BranchFilter:    strings.TrimSpace(in.BranchFilter),
		SeverityFilter:  cleanList(in.SeverityFilter),
		ExecutionMode:   in.ExecutionMode,
		RiskTier:        in.RiskTier,
		Priority:        in.Priority,
		Labels:          cleanList(in.Labels),
		CooldownSeconds: cooldown,
		MaxConcurrent:   maxConc,
		AutoStart:       autoStart,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := f.ext.PutTriggerRule(ctx, rule); err != nil {
		return nil, err
	}
	return rule, nil
}

// ListTriggerRules returns all trigger rules configured on a project.
func (f *Factory) ListTriggerRules(ctx context.Context, projectID string) ([]*TriggerRule, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	return f.ext.ListTriggerRules(ctx, projectID)
}

// DeleteTriggerRule deletes a trigger rule by ID.
func (f *Factory) DeleteTriggerRule(ctx context.Context, id string) error {
	return f.ext.DeleteTriggerRule(ctx, id)
}

// IngestEvent matches a SystemEvent against the project's TriggerRules, applies
// fingerprint deduplication & concurrency throttling, creates a diagnostic
// WorkOrder, and starts a self-healing Mission when AutoStart is enabled.
func (f *Factory) IngestEvent(ctx context.Context, projectID string, ev SystemEvent) (*TriggerResult, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	if !ev.Kind.Valid() {
		return nil, errorf(ErrValidation, "invalid event kind %q", ev.Kind)
	}
	if strings.TrimSpace(ev.Title) == "" {
		return nil, errorf(ErrValidation, "event title is required")
	}
	fp := strings.TrimSpace(ev.Fingerprint)
	if fp == "" {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s", projectID, ev.Kind, ev.Branch, ev.Title)))
		fp = hex.EncodeToString(sum[:8])
	}

	rules, err := f.ext.ListTriggerRules(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var matched *TriggerRule
	for _, r := range rules {
		if !r.Enabled || r.Kind != ev.Kind {
			continue
		}
		if r.BranchFilter != "" && ev.Branch != "" && !strings.HasPrefix(ev.Branch, r.BranchFilter) {
			continue
		}
		if len(r.SeverityFilter) > 0 && ev.Severity != "" && !slices.Contains(r.SeverityFilter, strings.ToLower(ev.Severity)) {
			continue
		}
		matched = r
		break
	}
	if matched == nil {
		return &TriggerResult{Matched: false, Fingerprint: fp, Reason: "no matching enabled trigger rule"}, nil
	}

	// Deduplicate by fingerprint within cooldown window.
	cooldown := time.Duration(matched.CooldownSeconds) * time.Second
	if cooldown <= 0 {
		cooldown = DefaultTriggerCooldown
	}
	f.triggerMu.Lock()
	if f.triggerLast == nil {
		f.triggerLast = map[string]time.Time{}
	}
	dedupKey := matched.ID + ":" + fp
	if last, ok := f.triggerLast[dedupKey]; ok && f.now().Sub(last) < cooldown {
		f.triggerMu.Unlock()
		return &TriggerResult{
			Matched:      true,
			Deduplicated: true,
			RuleID:       matched.ID,
			Fingerprint:  fp,
			Reason:       fmt.Sprintf("duplicate event %q within %s cooldown", fp, cooldown),
		}, nil
	}
	f.triggerMu.Unlock()

	// Enforce MaxConcurrent active self-healing missions for this rule.
	if matched.MaxConcurrent > 0 {
		missions, _ := f.store.ListMissions(ctx)
		active := 0
		for _, m := range missions {
			if m.ProjectID == projectID && m.TriggerID == matched.ID && m.Status.Active() {
				active++
			}
		}
		if active >= matched.MaxConcurrent {
			return &TriggerResult{
				Matched:     true,
				Throttled:   true,
				RuleID:      matched.ID,
				Fingerprint: fp,
				Reason:      fmt.Sprintf("max_concurrent (%d) active self-healing missions reached", matched.MaxConcurrent),
			}, nil
		}
	}

	// Build diagnostic WorkOrder description & acceptance criteria.
	var desc strings.Builder
	fmt.Fprintf(&desc, "Automated self-healing work order triggered by %s event (source: %s, fingerprint: %s).\n",
		ev.Kind, firstNonEmpty(ev.Source, "system"), fp)
	if ev.Branch != "" {
		fmt.Fprintf(&desc, "Branch: %s\n", ev.Branch)
	}
	if ev.CommitSHA != "" {
		fmt.Fprintf(&desc, "Commit: %s\n", ev.CommitSHA)
	}
	if ev.Severity != "" {
		fmt.Fprintf(&desc, "Severity: %s\n", ev.Severity)
	}
	if ev.URL != "" {
		fmt.Fprintf(&desc, "Reference: %s\n", ev.URL)
	}
	if ev.Summary != "" {
		fmt.Fprintf(&desc, "\nSummary:\n%s\n", ev.Summary)
	}
	if ev.Logs != "" {
		fmt.Fprintf(&desc, "\nDiagnostic Logs:\n```\n%s\n```\n", tail(ev.Logs, 4000))
	}

	labels := append([]string{"self-heal", "trigger:" + string(ev.Kind)}, matched.Labels...)
	labels = append(labels, ev.Labels...)

	wo, err := f.CreateWorkOrder(ctx, projectID, WorkOrderInput{
		Title:       fmt.Sprintf("[Self-Heal %s] %s", ev.Kind, ev.Title),
		Description: desc.String(),
		AcceptanceCriteria: []string{
			"Diagnose root cause of the reported failure or alert",
			"Implement a minimal, verified fix addressing the root cause",
			"Pass all required project checks without regressions",
		},
		RiskTier:      matched.RiskTier,
		Priority:      matched.Priority,
		Labels:        labels,
		Status:        WOApproved,
		ExecutionMode: matched.ExecutionMode,
		TriggerID:     matched.ID,
		CreatedBy:     "trigger:" + matched.Name,
	})
	if err != nil {
		return nil, err
	}

	f.triggerMu.Lock()
	f.triggerLast[dedupKey] = f.now()
	f.triggerMu.Unlock()

	res := &TriggerResult{
		Matched:     true,
		RuleID:      matched.ID,
		Fingerprint: fp,
		WorkOrder:   wo,
	}
	if matched.AutoStart {
		m, err := f.StartWorkOrder(ctx, wo.ID)
		if err != nil {
			res.Reason = "work order created but mission start failed: " + err.Error()
		} else {
			res.Mission = m
		}
	}
	f.emit(EventTriggerFired, projectID, wo.ID, missionIDOf(res.Mission), res)
	return res, nil
}

func missionIDOf(m *Mission) string {
	if m == nil {
		return ""
	}
	return m.ID
}

// GitHubDelivery carries a verified GitHub webhook payload for trigger ingestion.
type GitHubDelivery struct {
	Event      string
	Repository string
	Body       []byte
}

// ParseGitHubDeliveryToSystemEvent converts a verified GitHub webhook delivery
// (workflow_run failure, check_suite failure, code_scanning_alert, dependabot_alert)
// into a SystemEvent ready for IngestEvent. Returns (ev, true) when actionable.
func ParseGitHubDeliveryToSystemEvent(d *GitHubDelivery) (SystemEvent, bool) {
	if d == nil {
		return SystemEvent{}, false
	}
	switch d.Event {
	case "workflow_run":
		var payload struct {
			Action      string `json:"action"`
			WorkflowRun struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				Conclusion string `json:"conclusion"`
				HeadBranch string `json:"head_branch"`
				HeadSHA    string `json:"head_sha"`
				HTMLURL    string `json:"html_url"`
			} `json:"workflow_run"`
		}
		if err := json.Unmarshal(d.Body, &payload); err != nil {
			return SystemEvent{}, false
		}
		if payload.Action != "completed" || payload.WorkflowRun.Conclusion != "failure" {
			return SystemEvent{}, false
		}
		return SystemEvent{
			Kind:        TriggerCIFailure,
			Source:      "github_actions",
			Fingerprint: fmt.Sprintf("gh-wf:%s:%s:%s", d.Repository, payload.WorkflowRun.Name, payload.WorkflowRun.HeadBranch),
			Title:       fmt.Sprintf("CI workflow %q failed on %s", payload.WorkflowRun.Name, payload.WorkflowRun.HeadBranch),
			Summary:     fmt.Sprintf("GitHub Actions workflow_run #%d concluded with failure.", payload.WorkflowRun.ID),
			Severity:    "high",
			Branch:      payload.WorkflowRun.HeadBranch,
			CommitSHA:   payload.WorkflowRun.HeadSHA,
			URL:         payload.WorkflowRun.HTMLURL,
		}, true

	case "check_suite":
		var payload struct {
			Action     string `json:"action"`
			CheckSuite struct {
				ID         int64  `json:"id"`
				Conclusion string `json:"conclusion"`
				HeadBranch string `json:"head_branch"`
				HeadSHA    string `json:"head_sha"`
			} `json:"check_suite"`
		}
		if err := json.Unmarshal(d.Body, &payload); err != nil {
			return SystemEvent{}, false
		}
		if payload.Action != "completed" || payload.CheckSuite.Conclusion != "failure" {
			return SystemEvent{}, false
		}
		return SystemEvent{
			Kind:        TriggerCIFailure,
			Source:      "github_checks",
			Fingerprint: fmt.Sprintf("gh-cs:%s:%s", d.Repository, payload.CheckSuite.HeadBranch),
			Title:       fmt.Sprintf("CI check suite failed on %s", payload.CheckSuite.HeadBranch),
			Severity:    "high",
			Branch:      payload.CheckSuite.HeadBranch,
			CommitSHA:   payload.CheckSuite.HeadSHA,
		}, true

	case "dependabot_alert", "code_scanning_alert":
		var payload struct {
			Action string `json:"action"`
			Alert  struct {
				Number  int    `json:"number"`
				HTMLURL string `json:"html_url"`
				Rule    struct {
					ID          string `json:"id"`
					Severity    string `json:"severity"`
					Description string `json:"description"`
				} `json:"rule"`
				SecurityAdvisory struct {
					Summary  string `json:"summary"`
					Severity string `json:"severity"`
				} `json:"security_advisory"`
			} `json:"alert"`
		}
		if err := json.Unmarshal(d.Body, &payload); err != nil {
			return SystemEvent{}, false
		}
		if payload.Action != "created" && payload.Action != "reopened" {
			return SystemEvent{}, false
		}
		title := firstNonEmpty(payload.Alert.SecurityAdvisory.Summary, payload.Alert.Rule.Description, fmt.Sprintf("%s #%d", d.Event, payload.Alert.Number))
		sev := firstNonEmpty(payload.Alert.SecurityAdvisory.Severity, payload.Alert.Rule.Severity, "high")
		return SystemEvent{
			Kind:        TriggerSecurityAlert,
			Source:      d.Event,
			Fingerprint: fmt.Sprintf("gh-sec:%s:%s:%d", d.Repository, d.Event, payload.Alert.Number),
			Title:       title,
			Severity:    strings.ToLower(sev),
			URL:         payload.Alert.HTMLURL,
		}, true
	}
	return SystemEvent{}, false
}

// SentinelHealer adapts *Factory into a sentinel.Notifier so firing Sentinel
// watchdog pages automatically trigger self-healing missions on projectID.
type SentinelHealer struct {
	Factory   *Factory
	ProjectID string
}

var _ sentinel.Notifier = (*SentinelHealer)(nil)

// Notify implements sentinel.Notifier. Only firing pages trigger self-healing.
func (s *SentinelHealer) Notify(ctx context.Context, p sentinel.Page) error {
	if p.Kind != sentinel.Firing {
		return nil
	}
	_, err := s.Factory.IngestEvent(ctx, s.ProjectID, SystemEvent{
		Kind:        TriggerSentinelAlert,
		Source:      "sentinel",
		Fingerprint: "sentinel:" + p.Key,
		Title:       fmt.Sprintf("Sentinel rule %s: %s", p.Rule, p.Summary),
		Summary:     p.Text(),
		Severity:    string(p.Severity),
		Metadata:    p.Detail,
		OccurredAt:  p.At,
	})
	return err
}
