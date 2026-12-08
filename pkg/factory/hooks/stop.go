package hooks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Check results, as in the gate result document.
const (
	ResultPass    = "pass"
	ResultFail    = "fail"
	ResultError   = "error"
	ResultSkipped = "skipped"
)

// Report is a local check run: the gate-result shape the stop hook reads.
type Report struct {
	SchemaVersion string        `json:"schema_version"`
	Gate          string        `json:"gate"`
	Result        string        `json:"result"`
	Cause         string        `json:"cause,omitempty"`
	Degraded      bool          `json:"degraded"`
	Profile       string        `json:"profile,omitempty"`
	Checks        []CheckResult `json:"checks"`
}

// CheckResult is one check of a Report.
type CheckResult struct {
	Name         string `json:"name"`
	Result       string `json:"result"`
	Detail       string `json:"detail,omitempty"`
	Reproduce    string `json:"reproduce,omitempty"`
	EvidencePath string `json:"evidence_path,omitempty"`
}

// Failing returns the checks that did not pass or skip.
func (r *Report) Failing() []CheckResult {
	var out []CheckResult
	for _, c := range r.Checks {
		if c.Result != ResultPass && c.Result != ResultSkipped {
			out = append(out, c)
		}
	}
	return out
}

// CheckRequest says what to check.
type CheckRequest struct {
	Checkpoint string
	Phase      string // "green" or "red" (the test writer)
	Workdir    string
	Timeout    time.Duration
}

// Checker runs the deterministic checks locally. pkg/factory/gate provides one that runs a toolchain
// profile's static and unit commands; CommandChecker runs a list of commands.
type Checker interface {
	Check(ctx context.Context, req CheckRequest) (*Report, error)
}

// CheckerFunc adapts a function to Checker.
type CheckerFunc func(ctx context.Context, req CheckRequest) (*Report, error)

// Check implements Checker.
func (f CheckerFunc) Check(ctx context.Context, req CheckRequest) (*Report, error) {
	return f(ctx, req)
}

// Command is one local check: argv run directly (no shell) in the worktree.
type Command struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	// FailOnOutput fails the check when it prints anything (gofmt -l).
	FailOnOutput bool `json:"fail_on_output,omitempty"`
	// ExpectFail inverts the check in the red phase (the new tests must fail).
	RedPhase string `json:"red_phase,omitempty"` // "", "must_fail", "skip"
}

// CommandChecker runs Commands on the host the agent host runs on (inside
// the sandbox), with a scrubbed environment, and reports each.
type CommandChecker struct {
	Commands []Command
	// Env is the environment the commands get (nil: PATH, HOME, TMPDIR,
	// GOCACHE, GOMODCACHE, GOFLAGS, GOPATH, LANG from the process).
	Env []string
	// MaxDetail caps each check's detail (2000 bytes when zero).
	MaxDetail int
}

// Check implements Checker.
func (c *CommandChecker) Check(ctx context.Context, req CheckRequest) (*Report, error) {
	if len(c.Commands) == 0 {
		return nil, errors.New("no local check commands are configured")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 25 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	rep := &Report{SchemaVersion: "1", Gate: "behaviour", Result: ResultPass, Degraded: true}
	env := c.Env
	if env == nil {
		for _, k := range []string{"PATH", "HOME", "TMPDIR", "GOCACHE", "GOMODCACHE", "GOFLAGS", "GOPATH", "GOTOOLCHAIN", "LANG"} {
			if v, ok := os.LookupEnv(k); ok {
				env = append(env, k+"="+v)
			}
		}
	}
	maxDetail := c.MaxDetail
	if maxDetail <= 0 {
		maxDetail = 2000
	}
	for _, cmd := range c.Commands {
		if len(cmd.Argv) == 0 {
			continue
		}
		cr := CheckResult{Name: cmd.Name, Reproduce: strings.Join(cmd.Argv, " ")}
		if req.Phase == "red" && cmd.RedPhase == "skip" {
			cr.Result = ResultSkipped
			rep.Checks = append(rep.Checks, cr)
			continue
		}
		x := exec.CommandContext(ctx, cmd.Argv[0], cmd.Argv[1:]...)
		x.Dir, x.Env = req.Workdir, env
		var out bytes.Buffer
		x.Stdout, x.Stderr = &out, &out
		err := x.Run()
		code := 0
		var ee *exec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &ee):
			code = ee.ExitCode()
		case ctx.Err() != nil:
			return nil, fmt.Errorf("local checks timed out after %s", timeout)
		default:
			return nil, fmt.Errorf("check %s could not start: %w", cmd.Name, err)
		}
		text := strings.TrimSpace(out.String())
		pass := code == 0 && !(cmd.FailOnOutput && text != "")
		if req.Phase == "red" && cmd.RedPhase == "must_fail" {
			pass = code != 0
		}
		cr.Result, cr.Detail = ResultPass, fmt.Sprintf("exit %d", code)
		if !pass {
			cr.Result = ResultFail
			if text != "" {
				cr.Detail += ": " + tailString(text, maxDetail)
			}
			rep.Result = ResultFail
		}
		rep.Checks = append(rep.Checks, cr)
	}
	if rep.Result == ResultFail {
		rep.Cause = "checks_failed"
	}
	return rep, nil
}

func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

/* ───────────────────────── the stop hook ───────────────────────── */

// GatedRoles are the roles whose stop is gated by default.
var GatedRoles = []string{"dev", "devops", "fixer", "test_writer"}

// StopLimits are the stop hook's limits.
type StopLimits struct {
	MaxAttempts int           `json:"max_attempts"` // 15
	NoProgress  int           `json:"no_progress"`  // 5 identical failures in a row
	BlockCap    int           `json:"block_cap"`    // 20; released one block before
	GateTimeout time.Duration `json:"gate_timeout"` // 25m
	HandoffNags int           `json:"handoff_nags"` // 2
}

func (l StopLimits) withDefaults() StopLimits {
	if l.MaxAttempts <= 0 {
		l.MaxAttempts = 15
	}
	if l.NoProgress <= 0 {
		l.NoProgress = 5
	}
	if l.BlockCap <= 1 {
		l.BlockCap = 20
	}
	if l.GateTimeout <= 0 {
		l.GateTimeout = 25 * time.Minute
	}
	if l.HandoffNags <= 0 {
		l.HandoffNags = 2
	}
	return l
}

// StopInput is the stop event.
type StopInput struct {
	// Active is true when the session is already continuing because of a
	// stop block (stop_hook_active).
	Active bool
}

// StopDecision is the stop hook's answer.
type StopDecision struct {
	Block   bool   `json:"block"`
	Reason  string `json:"reason,omitempty"`
	Outcome string `json:"outcome"`
}

// Stop outcomes.
const (
	OutcomePassed          = "passed"
	OutcomePassedNoHandoff = "passed_no_handoff"
	OutcomeBlocked         = "blocked"
	OutcomeNotGated        = "not_gated"
	OutcomeNoCheckpoint    = "no_checkpoint"
	OutcomeDeclaredBlocked = "declared_blocked"
	OutcomeNoProgress      = "no_progress"
	OutcomeAttemptLimit    = "attempt_limit"
	OutcomeBlockCap        = "block_cap"
	OutcomeGateError       = "gate_error"
)

// StopGate blocks a building agent's stop until the deterministic checks pass
// locally, within the limits.
type StopGate struct {
	Role       string
	Checkpoint string
	Workdir    string
	// Gated replaces GatedRoles when non-nil.
	Gated   []string
	Checker Checker
	Limits  StopLimits
	State   *State
	Log     *Log
	// RequireHandoff: a pass still blocks (twice) until a handoff is posted.
	RequireHandoff bool
	// HandoffTool names the tool the reason tells the agent to call.
	HandoffTool string
	// BlockerTool names the tool for declaring a blocker.
	BlockerTool string
	// OpenFindings must each be fixed or disputed before a fixer may stop
	// (optional; FindingsFixed reports the fixed ones).
	OpenFindings  []string
	FindingsFixed func(ctx context.Context) ([]string, error)
}

// Stop decides whether the session may stop. It never returns an error: an
// internal failure blocks once and then allows with gate_error.
func (g *StopGate) Stop(ctx context.Context, in StopInput) (dec StopDecision) {
	lim := g.Limits.withDefaults()
	st := g.State
	if st == nil {
		st = NewState("")
		g.State = st
	}
	allow := func(outcome string) StopDecision {
		st.withStop(func(s *StopState) { s.Outcome = outcome })
		g.logDecision(outcome)
		return StopDecision{Outcome: outcome}
	}
	block := func(reason string) StopDecision {
		st.withStop(func(s *StopState) { s.Consecutive++; s.Outcome = OutcomeBlocked })
		g.logDecision(OutcomeBlocked)
		return StopDecision{Block: true, Reason: reason, Outcome: OutcomeBlocked}
	}
	release := func(outcome string) StopDecision {
		if !st.Markers().Handoff && slices.Contains(g.gated(), g.Role) {
			st.setDraft(DraftBlockedHandoff(g, st.Stop().LastReport))
		}
		return allow(outcome)
	}
	defer func() {
		if r := recover(); r != nil {
			dec = g.internalError(fmt.Errorf("%v", r), allow, block)
		}
	}()

	if !in.Active {
		st.withStop(func(s *StopState) { s.Consecutive = 0 }) // rule 4: a fresh stop
	}
	if !slices.Contains(g.gated(), g.Role) {
		return allow(OutcomeNotGated)
	}
	if g.Checkpoint == "" {
		return allow(OutcomeNoCheckpoint)
	}
	if st.Markers().Blocked { // rule 1
		return allow(OutcomeDeclaredBlocked)
	}
	if st.Stop().Consecutive >= lim.BlockCap-1 {
		return release(OutcomeBlockCap)
	}
	if g.Checker == nil {
		return g.internalError(errors.New("no local checker is configured"), allow, block)
	}
	phase := "green"
	if g.Role == "test_writer" {
		phase = "red"
	}
	rep, err := g.Checker.Check(ctx, CheckRequest{Checkpoint: g.Checkpoint, Phase: phase, Workdir: g.Workdir, Timeout: lim.GateTimeout})
	if err == nil && rep == nil {
		err = errors.New("the local checker returned no report")
	}
	if err != nil {
		return g.internalError(err, allow, block)
	}
	st.withStop(func(s *StopState) { s.InternalErrors = 0; s.LastReport = rep })
	extra, err := g.extraFailures(ctx)
	if err != nil {
		return g.internalError(err, allow, block)
	}
	if rep.Result == ResultPass && len(extra) == 0 { // rule 2
		if !g.RequireHandoff || st.Markers().Handoff {
			return allow(OutcomePassed)
		}
		nags := 0
		st.withStop(func(s *StopState) { s.HandoffNags++; nags = s.HandoffNags })
		if nags <= lim.HandoffNags {
			return block(fmt.Sprintf("The local check passes. Post your handoff (%s), then finish.", g.handoffTool()))
		}
		return allow(OutcomePassedNoHandoff)
	}
	// rule 3: a failing run is one attempt.
	fp := Fingerprint(rep, extra)
	var s StopState
	st.withStop(func(ss *StopState) {
		ss.Attempts++
		if fp == ss.LastFingerprint {
			ss.SameCount++
		} else {
			ss.SameCount = 1
		}
		ss.LastFingerprint = fp
		s = *ss
	})
	if s.SameCount >= lim.NoProgress { // rule 5
		return release(OutcomeNoProgress)
	}
	if s.Attempts >= lim.MaxAttempts { // rule 6
		return release(OutcomeAttemptLimit)
	}
	last := s.Attempts == lim.MaxAttempts-1 || s.SameCount == lim.NoProgress-1 || s.Consecutive+1 >= lim.BlockCap-1 // rule 7
	return block(g.formatFailures(rep, extra, last))
}

func (g *StopGate) gated() []string {
	if g.Gated != nil {
		return g.Gated
	}
	return GatedRoles
}

func (g *StopGate) handoffTool() string {
	if g.HandoffTool == "" {
		return "submit_handoff"
	}
	return g.HandoffTool
}

func (g *StopGate) blockerTool() string {
	if g.BlockerTool == "" {
		return "report_blocked"
	}
	return g.BlockerTool
}

// internalError is rule 10: block once with the error, allow on the second.
func (g *StopGate) internalError(err error, allow, block func(string) StopDecision) StopDecision {
	n := 0
	g.State.withStop(func(s *StopState) { s.InternalErrors++; n = s.InternalErrors })
	if n >= 2 {
		return allow(OutcomeGateError)
	}
	return block(fmt.Sprintf("The local checks could not run: %s. Try once more; if it fails again you may stop.", clip(err.Error(), 500)))
}

// extraFailures are the fixer's unresolved findings and the latest failing
// push check (rule 11).
func (g *StopGate) extraFailures(ctx context.Context) ([]CheckResult, error) {
	var extra []CheckResult
	if pc := g.State.PushCheck(); pc != nil && pc.Result == ResultFail {
		short := pc.HeadSHA
		if len(short) > 7 {
			short = short[:7]
		}
		for _, c := range pc.Checks {
			if c.Result == ResultFail || c.Result == ResultError {
				c.Name = "push_check/" + c.Name
				c.Detail = "The gate's push check failed at " + short + ": " + c.Detail
				extra = append(extra, c)
			}
		}
		if len(extra) == 0 {
			extra = append(extra, CheckResult{Name: "push_check", Result: ResultFail, Detail: "The gate's push check failed at " + short})
		}
	}
	if len(g.OpenFindings) > 0 {
		var fixed []string
		if g.FindingsFixed != nil {
			f, err := g.FindingsFixed(ctx)
			if err != nil {
				return nil, err
			}
			fixed = f
		}
		disputed := g.State.Markers().Disputes
		for _, f := range g.OpenFindings {
			if !slices.Contains(fixed, f) && !slices.Contains(disputed, f) {
				extra = append(extra, CheckResult{Name: "finding/" + f, Result: ResultFail,
					Detail: "no Factory-Kind: fix commit names " + f + " in a Factory-Finding trailer, and it was not disputed"})
			}
		}
	}
	return extra, nil
}

// Fingerprint is the SHA-256 of the sorted failing check names and the first
// line of each one's detail.
func Fingerprint(rep *Report, extra []CheckResult) string {
	var lines []string
	all := append(rep.Failing(), extra...)
	for _, c := range all {
		first, _, _ := strings.Cut(c.Detail, "\n")
		lines = append(lines, c.Name+"\x00"+first)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

func (g *StopGate) formatFailures(rep *Report, extra []CheckResult, last bool) string {
	var b []string
	if last {
		b = append(b, fmt.Sprintf("This is your last attempt. If it does not pass, call %s, post your handoff with end_reason stop_hook_limit (%s), then finish.", g.blockerTool(), g.handoffTool()))
	}
	b = append(b, "You cannot finish yet: these checks fail.")
	failing := append(append([]CheckResult(nil), extra...), rep.Failing()...) // push check first
	for _, c := range failing {
		b = append(b, fmt.Sprintf("- %s: %s", c.Name, c.Result))
		if c.Reproduce != "" {
			b = append(b, "  reproduce: "+c.Reproduce)
		}
		lines := strings.Split(strings.TrimSpace(c.Detail), "\n")
		if len(lines) > 10 {
			lines = lines[len(lines)-10:]
		}
		for _, l := range lines {
			if l != "" {
				b = append(b, "  "+l)
			}
		}
	}
	if len(b) > 38 {
		b = b[:38]
	}
	b = append(b, "Do not edit tests a tests commit added.",
		fmt.Sprintf("If something outside the work order blocks you, call %s.", g.blockerTool()))
	return strings.Join(b, "\n")
}

func (g *StopGate) logDecision(outcome string) {
	s := g.State.Stop()
	g.Log.Write("stop_gate.jsonl", map[string]any{"outcome": outcome, "attempts": s.Attempts,
		"consecutive": s.Consecutive, "same_count": s.SameCount, "internal_errors": s.InternalErrors})
	g.Log.Mirror("stop_state.json", g.State.Snapshot())
}
