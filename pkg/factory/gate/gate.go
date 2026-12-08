package gate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/factory/sandbox"
	"github.com/nuulab/goflow/pkg/trace"
)

// Outcome is a step's judgment.
type Outcome string

const (
	Pass    Outcome = "pass"
	Fail    Outcome = "fail"
	Error   Outcome = "error" // not tested; never a pass
	Skipped Outcome = "skipped"
)

// Mode says whether a step's failure counts.
type Mode string

const (
	Enforce Mode = "enforce"
	Report  Mode = "report"
)

// ChangedFile is one file of a change set.
type ChangedFile struct {
	Path   string `json:"path"`
	Status string `json:"status"` // A, M, D
	// Added are the line numbers (in the head version) added or changed.
	Added []int `json:"added,omitempty"`
}

// ChangeSet is what a gate run judges: the head against its base.
type ChangeSet struct {
	BaseSHA string        `json:"base_sha"`
	HeadSHA string        `json:"head_sha"`
	TreeSHA string        `json:"tree_sha,omitempty"`
	Files   []ChangedFile `json:"files"`
}

// Box is the sandbox a gate runs in: a provider, the sandbox id and the
// worktree path inside it.
type Box struct {
	Provider sandbox.Provider
	ID       string
	// Workdir is the worktree inside the sandbox ("/work" when empty).
	Workdir string
	// Env is passed to every command (no credential-like names).
	Env map[string]string
}

func (b *Box) workdir() string {
	if b.Workdir == "" {
		return "/work"
	}
	return b.Workdir
}

// Exec runs argv in the worktree.
func (b *Box) Exec(ctx context.Context, argv []string, timeout time.Duration) (*sandbox.ExecResult, error) {
	return b.Provider.Exec(ctx, b.ID, argv, sandbox.ExecOptions{WorkDir: b.workdir(), Env: b.Env, Timeout: timeout})
}

// Path maps a worktree-relative path into the sandbox, refusing escapes.
func (b *Box) Path(rel string) (string, error) {
	rel = path.Clean("/" + strings.TrimPrefix(rel, "/"))
	if rel == "/" {
		return "", fmt.Errorf("gate: empty path")
	}
	return path.Join(b.workdir(), rel), nil
}

// ReadFile reads a worktree file.
func (b *Box) ReadFile(ctx context.Context, rel string) ([]byte, error) {
	p, err := b.Path(rel)
	if err != nil {
		return nil, err
	}
	return b.Provider.ReadFile(ctx, b.ID, p)
}

// WriteFile writes a worktree file.
func (b *Box) WriteFile(ctx context.Context, rel string, data []byte) error {
	p, err := b.Path(rel)
	if err != nil {
		return err
	}
	return b.Provider.WriteFile(ctx, b.ID, p, data, fs.FileMode(0o644))
}

// Check is one named check inside a stage.
type Check struct {
	Name      string  `json:"name"`
	Result    Outcome `json:"result"`
	Detail    string  `json:"detail,omitempty"`
	Reproduce string  `json:"reproduce,omitempty"`
}

// StepOutcome is what a step returns.
type StepOutcome struct {
	Outcome   Outcome `json:"outcome"`
	Detail    string  `json:"detail,omitempty"`
	Reproduce string  `json:"reproduce,omitempty"`
	Checks    []Check `json:"checks,omitempty"`
	// Data is step-specific evidence (the bites report).
	Data any `json:"data,omitempty"`
}

// GateStep is one deterministic stage.
type GateStep interface {
	ID() string
	Mode() Mode
	Run(ctx context.Context, cs ChangeSet, box *Box) StepOutcome
}

// Digester lets a step add its own inputs to its input_digest.
type Digester interface {
	DigestInputs(cs ChangeSet) any
}

// Cleaner lets a step release what it made; the Runner calls Cleanup after
// Run whatever happened.
type Cleaner interface {
	Cleanup(ctx context.Context, box *Box)
}

// StageResult is one stage of a Result.
type StageResult struct {
	Stage       string        `json:"stage"`
	Mode        Mode          `json:"mode"`
	Outcome     Outcome       `json:"outcome"` // the step's judgment
	Counts      bool          `json:"counts"`  // whether it decides the result (enforce)
	Detail      string        `json:"detail,omitempty"`
	Reproduce   string        `json:"reproduce,omitempty"`
	Checks      []Check       `json:"checks,omitempty"`
	Data        any           `json:"data,omitempty"`
	InputDigest string        `json:"input_digest"`
	RulesHash   string        `json:"rules_hash"`
	Duration    time.Duration `json:"duration_ns"`
}

// Result is a gate run (gate-result.schema.json's shape plus GoFlow's
// stages).
type Result struct {
	SchemaVersion string        `json:"schema_version"`
	Gate          string        `json:"gate"`
	Result        Outcome       `json:"result"` // pass, fail or error
	Cause         string        `json:"cause,omitempty"`
	Degraded      bool          `json:"degraded"`
	Profile       string        `json:"profile,omitempty"`
	BaseSHA       string        `json:"base_sha"`
	HeadSHA       string        `json:"head_sha"`
	TreeSHA       string        `json:"tree_sha,omitempty"`
	RulesHash     string        `json:"rules_hash"`
	Stages        []StageResult `json:"stages"`
	StartedAt     time.Time     `json:"started_at"`
	FinishedAt    time.Time     `json:"finished_at"`
}

// Stage returns the named stage, or nil.
func (r *Result) Stage(id string) *StageResult {
	for i := range r.Stages {
		if r.Stages[i].Stage == id {
			return &r.Stages[i]
		}
	}
	return nil
}

// Runner runs steps in order.
type Runner struct {
	// Gate names the run ("behaviour").
	Gate    string
	Profile string
	Steps   []GateStep
	// RulesHash is stamped on the result and every stage.
	RulesHash string
	// StepTimeout bounds each step (30m when zero).
	StepTimeout time.Duration
	// Degraded marks a local run (the stop hook's).
	Degraded bool
	// StopOnError skips the remaining steps after an enforced error.
	StopOnError bool
	Now         func() time.Time
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

// Run runs every step against cs in box and returns the result. It never
// returns a partial result without a verdict: a step that panics or overruns
// its deadline is an Error.
func (r *Runner) Run(ctx context.Context, cs ChangeSet, box *Box) *Result {
	gateName := r.Gate
	if gateName == "" {
		gateName = "behaviour"
	}
	ctx, span := trace.Start(ctx, trace.KindStage, "gate."+gateName,
		trace.WithAttrs(map[string]any{"head_sha": cs.HeadSHA, "base_sha": cs.BaseSHA, "rules_hash": r.RulesHash}))
	res := &Result{SchemaVersion: "1", Gate: gateName, Profile: r.Profile, BaseSHA: cs.BaseSHA, HeadSHA: cs.HeadSHA,
		TreeSHA: cs.TreeSHA, RulesHash: r.RulesHash, Degraded: r.Degraded, StartedAt: r.now()}
	stop := false
	for _, st := range r.Steps {
		sr := StageResult{Stage: st.ID(), Mode: st.Mode(), RulesHash: r.RulesHash, InputDigest: InputDigest(st, cs, r.RulesHash)}
		if sr.Mode == "" {
			sr.Mode = Enforce
		}
		sr.Counts = sr.Mode == Enforce
		if stop {
			sr.Outcome, sr.Detail = Skipped, "skipped after an earlier stage could not run"
			res.Stages = append(res.Stages, sr)
			continue
		}
		start := time.Now()
		out := r.runStep(ctx, st, cs, box)
		sr.Duration = time.Since(start)
		sr.Outcome, sr.Detail, sr.Reproduce, sr.Checks, sr.Data = out.Outcome, out.Detail, out.Reproduce, out.Checks, out.Data
		res.Stages = append(res.Stages, sr)
		if sr.Counts && sr.Outcome == Error && r.StopOnError {
			stop = true
		}
	}
	res.Result, res.Cause = verdict(res.Stages)
	res.FinishedAt = r.now()
	span.SetAttr("result", string(res.Result))
	span.End(nil)
	return res
}

func (r *Runner) runStep(ctx context.Context, st GateStep, cs ChangeSet, box *Box) (out StepOutcome) {
	timeout := r.StepTimeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	sctx, span := trace.Start(ctx, trace.KindStep, "gate.step."+st.ID(), trace.WithAttrs(map[string]any{"mode": string(st.Mode())}))
	sctx, cancel := context.WithTimeout(sctx, timeout)
	defer func() {
		cancel()
		if c, ok := st.(Cleaner); ok {
			cctx, ccancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
			func() {
				defer func() { _ = recover() }()
				c.Cleanup(cctx, box)
			}()
			ccancel()
		}
		span.SetAttr("outcome", string(out.Outcome))
		span.End(nil)
	}()
	done := make(chan StepOutcome, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- StepOutcome{Outcome: Error, Detail: fmt.Sprintf("step panicked: %v", p)}
			}
		}()
		done <- st.Run(sctx, cs, box)
	}()
	select {
	case out = <-done:
		if out.Outcome == "" {
			out = StepOutcome{Outcome: Error, Detail: "step returned no outcome"}
		}
		if sctx.Err() != nil && out.Outcome == Pass {
			out = StepOutcome{Outcome: Error, Detail: "step passed after its deadline"}
		}
		return out
	case <-sctx.Done():
		return StepOutcome{Outcome: Error, Detail: fmt.Sprintf("step timed out after %s", timeout)}
	}
}

// verdict applies the modes: only enforced stages count; any Fail fails,
// otherwise any Error is error; Pass and Skipped pass.
func verdict(stages []StageResult) (Outcome, string) {
	var failed, errored []string
	for _, s := range stages {
		if !s.Counts {
			continue
		}
		switch s.Outcome {
		case Fail:
			failed = append(failed, s.Stage)
		case Error:
			errored = append(errored, s.Stage)
		}
	}
	switch {
	case len(failed) > 0:
		return Fail, "failed: " + strings.Join(failed, ",")
	case len(errored) > 0:
		return Error, "not_tested: " + strings.Join(errored, ",")
	default:
		return Pass, ""
	}
}

/* ───────────────────────── digests ───────────────────────── */

// Canonical returns v as JSON with object keys sorted and no insignificant
// whitespace (it round-trips through a generic value so struct field order
// does not matter).
func Canonical(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	return json.Marshal(generic)
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// HashRules is the rules_hash of a rule set: SHA-256 of its canonical JSON.
func HashRules(rules any) (string, error) {
	b, err := Canonical(rules)
	if err != nil {
		return "", err
	}
	return sha(b), nil
}

// InputDigest is a stage's input_digest: SHA-256 over the canonical JSON of
// the step id and mode, the rules hash, the change set (base, head, tree,
// files and changed lines) and the step's own inputs.
func InputDigest(st GateStep, cs ChangeSet, rulesHash string) string {
	in := map[string]any{"step": st.ID(), "mode": st.Mode(), "rules_hash": rulesHash,
		"base_sha": cs.BaseSHA, "head_sha": cs.HeadSHA, "tree_sha": cs.TreeSHA, "files": cs.Files}
	if d, ok := st.(Digester); ok {
		in["inputs"] = d.DigestInputs(cs)
	}
	b, err := Canonical(in)
	if err != nil {
		return ""
	}
	return sha(b)
}
