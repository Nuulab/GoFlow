package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/tools"
)

// Harness is the deterministic wrapper surrounding an agent execution loop,
// swarm, or foreman pipeline. It enforces sandboxed workspace access,
// deterministic back-pressure gates (linters, compilers, tests), budgets
// (iterations, duration, tokens), denied-path guardrails, stall detection,
// and in-memory scratchpad continuity without polluting the git worktree.
type Harness struct {
	ws         string
	baseSHA    string
	cfg        HarnessConfig
	checks     []Check
	startedAt  time.Time
	mu         sync.Mutex
	notes      []string
	history    []HarnessIteration
	tokensUsed int
	lastFP     string
	stallCount int
}

// NewHarness initializes a deterministic Agent Harness for workspace ws.
func NewHarness(ws, baseSHA string, cfg *HarnessConfig, defaultChecks []Check) *Harness {
	var c HarnessConfig
	if cfg != nil {
		c = *cfg
	}
	checks := c.BackpressureChecks
	if len(checks) == 0 {
		checks = defaultChecks
	}
	if c.StallLimit <= 0 {
		c.StallLimit = 3
	}
	return &Harness{
		ws:        ws,
		baseSHA:   baseSHA,
		cfg:       c,
		checks:    append([]Check(nil), checks...),
		startedAt: time.Now().UTC(),
	}
}

// Checks returns the back-pressure checks enforced by this harness.
func (h *Harness) Checks() []Check {
	return append([]Check(nil), h.checks...)
}

// AddNote appends a persistent harness observation carried across loop iterations.
func (h *Harness) AddNote(note string) {
	note = strings.TrimSpace(note)
	if note == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notes = append(h.notes, note)
	if len(h.notes) > 25 {
		h.notes = h.notes[len(h.notes)-25:]
	}
}

// NotesBlock formats accumulated harness scratchpad notes for agent prompts.
func (h *Harness) NotesBlock() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.notes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Harness scratchpad memory (observations from earlier iterations):\n")
	for i, n := range h.notes {
		fmt.Fprintf(&b, "%d. %s\n", i+1, n)
	}
	return b.String()
}

// RecordTokens adds token usage to the harness budget counter.
func (h *Harness) RecordTokens(in, out int) {
	h.mu.Lock()
	h.tokensUsed += in + out
	h.mu.Unlock()
}

// TokensUsed returns cumulative tokens spent inside this harness.
func (h *Harness) TokensUsed() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tokensUsed
}

// CheckBudget returns a non-empty stop reason when time or token budgets are exceeded.
func (h *Harness) CheckBudget() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg.MaxDurationSeconds > 0 && time.Since(h.startedAt) >= time.Duration(h.cfg.MaxDurationSeconds)*time.Second {
		return fmt.Sprintf("max_duration_exceeded (%ds)", h.cfg.MaxDurationSeconds)
	}
	if h.cfg.MaxTokens > 0 && h.tokensUsed >= h.cfg.MaxTokens {
		return fmt.Sprintf("max_tokens_exceeded (%d/%d)", h.tokensUsed, h.cfg.MaxTokens)
	}
	return ""
}

// Tools builds the sandboxed tool registry for an agent running inside the harness,
// adding in-memory scratchpad tools (harness_note_write, harness_note_read) that
// persist across loop iterations without creating untracked files in git.
func (h *Harness) Tools(write bool, shellAllow []string) (*tools.Registry, error) {
	reg, err := agentTools(h.ws, write, shellAllow)
	if err != nil {
		return nil, err
	}
	_ = reg.Register(tools.Build("harness_note_write").
		Description("Record a concise observation, hypothesis, or progress note in harness memory for future iterations").
		Param("note", "string", "The observation to remember").
		Handler(func(_ context.Context, input string) (string, error) {
			var p struct {
				Note string `json:"note"`
			}
			if err := json.Unmarshal([]byte(input), &p); err != nil {
				p.Note = strings.TrimSpace(input)
			}
			h.AddNote(p.Note)
			return "noted", nil
		}).Create())

	_ = reg.Register(tools.Build("harness_note_read").
		Description("Read all observations stored in harness memory from previous iterations").
		Handler(func(_ context.Context, _ string) (string, error) {
			txt := h.NotesBlock()
			if txt == "" {
				return "(no notes yet)", nil
			}
			return txt, nil
		}).Create())
	return reg, nil
}

// HarnessVerdict is the deterministic output of one Harness back-pressure evaluation.
type HarnessVerdict struct {
	Iteration    HarnessIteration
	DiffStats    DiffStats
	PolicyErrors []string
	Feedback     string
	Stalled      bool
	BudgetStop   string
}

// Evaluate runs all back-pressure gates, checks denied-path guardrails, computes
// stall fingerprints, and checks budgets.
func (h *Harness) Evaluate(ctx context.Context, iterNum int, iterSummary string, iterTokens int, iterDur time.Duration) HarnessVerdict {
	diff := diffStatsFrom(ctx, h.ws, h.baseSHA, true)
	policyErrs := checkDeniedPaths(diff.ChangedPaths, h.cfg.DeniedPaths)

	var results []CheckResult
	if len(h.checks) > 0 {
		results = runChecks(ctx, h.ws, h.checks)
	}

	passed := len(policyErrs) == 0
	if h.cfg.RequireChecks && len(results) == 0 {
		passed = false
	}
	var fb strings.Builder
	for _, pe := range policyErrs {
		fmt.Fprintf(&fb, "- denied_path: %s\n", pe)
	}
	var fpBuilder strings.Builder
	for _, pe := range policyErrs {
		fpBuilder.WriteString("denied:" + pe + "\n")
	}
	for _, r := range results {
		if r.Status != CheckPass {
			passed = false
			fmt.Fprintf(&fb, "- check %s (%s):\n%s\n", r.Name, r.Status, lastLines(r.OutputTail, 25))
			fpBuilder.WriteString(r.Name + ":" + string(r.Status) + ":" + lastLines(r.OutputTail, 10) + "\n")
		}
	}
	if h.cfg.RequireChecks && len(results) == 0 {
		fb.WriteString("- no back-pressure checks configured\n")
		fpBuilder.WriteString("no_checks\n")
	}

	fp := ""
	if !passed {
		sum := sha256.Sum256([]byte(fpBuilder.String()))
		fp = hex.EncodeToString(sum[:8])
	}

	it := HarnessIteration{
		Number:      iterNum,
		Summary:     iterSummary,
		Passed:      passed,
		Checks:      results,
		Fingerprint: fp,
		TokensUsed:  iterTokens,
		DurationMs:  iterDur.Milliseconds(),
	}

	h.mu.Lock()
	h.history = append(h.history, it)
	stalled := false
	if !passed && fp != "" {
		if fp == h.lastFP {
			h.stallCount++
		} else {
			h.lastFP = fp
			h.stallCount = 1
		}
		if h.cfg.StallLimit > 0 && h.stallCount >= h.cfg.StallLimit {
			stalled = true
		}
	} else if passed {
		h.stallCount = 0
		h.lastFP = ""
	}
	h.mu.Unlock()

	return HarnessVerdict{
		Iteration:    it,
		DiffStats:    diff,
		PolicyErrors: policyErrs,
		Feedback:     strings.TrimSpace(fb.String()),
		Stalled:      stalled,
		BudgetStop:   h.CheckBudget(),
	}
}

// Report compiles the final HarnessReport for persistence on the Mission.
func (h *Harness) Report(ctx context.Context, mode ExecutionMode, passed bool, stopReason string) *HarnessReport {
	h.mu.Lock()
	history := append([]HarnessIteration(nil), h.history...)
	tokens := h.tokensUsed
	stalls := h.stallCount
	h.mu.Unlock()

	diff := diffStatsFrom(ctx, h.ws, h.baseSHA, false)
	policyErrs := checkDeniedPaths(diff.ChangedPaths, h.cfg.DeniedPaths)
	return &HarnessReport{
		Mode:         mode,
		Iterations:   len(history),
		Passed:       passed && len(policyErrs) == 0,
		StopReason:   stopReason,
		StallCount:   stalls,
		TokensUsed:   tokens,
		DurationMs:   time.Since(h.startedAt).Milliseconds(),
		DiffStats:    diff,
		PolicyErrors: policyErrs,
		History:      history,
		CompletedAt:  time.Now().UTC(),
	}
}

func checkDeniedPaths(changed []string, patterns []string) []string {
	if len(patterns) == 0 || len(changed) == 0 {
		return nil
	}
	var errs []string
	for _, p := range changed {
		slash := filepath.ToSlash(p)
		for _, pat := range patterns {
			if matchPathPattern(slash, pat) {
				errs = append(errs, fmt.Sprintf("modified denied path %q (matches %q)", slash, pat))
				break
			}
		}
	}
	return errs
}

func matchPathPattern(path, pattern string) bool {
	pattern = strings.TrimSpace(filepath.ToSlash(pattern))
	if pattern == "" {
		return false
	}
	if pattern == "*" || pattern == "**" {
		return true
	}
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(path, pattern)
	}
	if strings.HasSuffix(pattern, "*") && !strings.Contains(pattern[:len(pattern)-1], "*") {
		return strings.HasPrefix(path, strings.TrimSuffix(pattern, "*"))
	}
	if ok, err := filepath.Match(pattern, path); err == nil && ok {
		return true
	}
	if ok, err := filepath.Match(pattern, filepath.Base(path)); err == nil && ok {
		return true
	}
	return path == pattern
}
