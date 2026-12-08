// Package sentinel is an outside watchdog: it polls a read-only status
// source on a schedule and pages people when the factory stops making
// progress or its evidence stops verifying.
//
// Run it outside the failure domain it watches, with its own read-only
// credentials, its own notification credentials and its own state; it
// writes nothing to the factory. It pages when:
//
//   - the status snapshot is unanswered (snapshot_unanswered) or stale
//     (snapshot_stale);
//   - tokens were spent in the progress window with nothing passed or
//     merged (no_progress);
//   - queued jobs are never claimed (job_unclaimed) or claimed jobs never
//     finish (job_unfinished);
//   - a timer's last run is older than twice its period (timer_stalled);
//   - a head merged to main has no receipt that verifies with a trusted key
//     for exactly that head (receipt_invalid);
//   - an audit chain does not verify from its newest signed checkpoint, or
//     that checkpoint is too old (audit_chain_broken).
//
// An alert pages only after it is seen on ConfirmTicks ticks in a row, is
// re-paged at most every Cooldown while it fires, and sends a resolved page
// when it clears. In Shadow mode it logs what it would page instead.
package sentinel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory/audit"
	"github.com/nuulab/goflow/pkg/factory/receipt"
)

/* ───────────────────────── the snapshot ───────────────────────── */

// Snapshot is the read-only status the sentinel polls: ids, counts, stamps
// and ages, never content.
type Snapshot struct {
	// TakenAt is when the factory produced the snapshot.
	TakenAt time.Time `json:"taken_at"`
	// Cumulative counters (never reset); the sentinel compares two
	// snapshots a progress window apart.
	TokensSpent int64 `json:"tokens_spent"`
	GatesPassed int64 `json:"gates_passed"`
	Merged      int64 `json:"merged"`
	// Jobs are the open (queued or claimed) jobs.
	Jobs []Job `json:"jobs,omitempty"`
	// Timers are the factory's periodic timers.
	Timers []Timer `json:"timers,omitempty"`
	// Merges are the recent merges to main.
	Merges []Merge `json:"merges,omitempty"`
}

// Job is one open job.
type Job struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind,omitempty"`
	QueuedAt  time.Time  `json:"queued_at"`
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`
}

// Timer is one periodic timer and its last run.
type Timer struct {
	Name          string    `json:"name"`
	PeriodSeconds int64     `json:"period_seconds"`
	LastRun       time.Time `json:"last_run"`
}

// Merge is one head merged to main.
type Merge struct {
	Project     string    `json:"project,omitempty"`
	HeadSHA     string    `json:"head_sha"`
	MergeCommit string    `json:"merge_commit,omitempty"`
	ReceiptID   string    `json:"receipt_id,omitempty"`
	MergedAt    time.Time `json:"merged_at"`
}

// Source answers the status snapshot.
type Source interface {
	Snapshot(ctx context.Context) (*Snapshot, error)
}

// Receipts finds the receipts stored for a merged head.
type Receipts interface {
	Receipts(ctx context.Context, m Merge) ([]receipt.Receipt, error)
}

// AuditChains reads the exported audit chains and their checkpoints.
// *audit.FileSink and *audit.MemorySink satisfy it.
type AuditChains interface {
	Chains(ctx context.Context) ([]string, error)
	Checkpoints(ctx context.Context, chainKey string) ([]audit.Checkpoint, error)
	Events(ctx context.Context, chainKey string, fromSeq uint64) ([]audit.Event, error)
}

/* ───────────────────────── rules and alerts ───────────────────────── */

// Duration is a time.Duration that reads "90s", "2h" or a number of seconds.
type Duration time.Duration

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := time.ParseDuration(s)
		*d = Duration(v)
		return err
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("sentinel: duration %s", b)
	}
	*d = Duration(time.Duration(n * float64(time.Second)))
	return nil
}

// Rules are the thresholds. Zero values take the defaults.
type Rules struct {
	StaleAfter       Duration `json:"stale_after,omitempty"`        // 10m
	ProgressWindow   Duration `json:"progress_window,omitempty"`    // 2h
	MinTokens        int64    `json:"min_tokens,omitempty"`         // 1
	ClaimTimeout     Duration `json:"claim_timeout,omitempty"`      // 30m
	FinishTimeout    Duration `json:"finish_timeout,omitempty"`     // 2h
	CheckpointMaxAge Duration `json:"checkpoint_max_age,omitempty"` // 2h
	SourceTimeout    Duration `json:"source_timeout,omitempty"`     // 30s
	ConfirmTicks     int      `json:"confirm_ticks,omitempty"`      // 2
	Cooldown         Duration `json:"cooldown,omitempty"`           // 1h
	// Shadow logs what would be paged and pages nothing.
	Shadow bool `json:"shadow,omitempty"`
}

func (r Rules) withDefaults() Rules {
	def := func(d *Duration, v time.Duration) {
		if *d <= 0 {
			*d = Duration(v)
		}
	}
	def(&r.StaleAfter, 10*time.Minute)
	def(&r.ProgressWindow, 2*time.Hour)
	def(&r.ClaimTimeout, 30*time.Minute)
	def(&r.FinishTimeout, 2*time.Hour)
	def(&r.CheckpointMaxAge, 2*time.Hour)
	def(&r.SourceTimeout, 30*time.Second)
	def(&r.Cooldown, time.Hour)
	if r.MinTokens <= 0 {
		r.MinTokens = 1
	}
	if r.ConfirmTicks <= 0 {
		r.ConfirmTicks = 2
	}
	return r
}

// Rule names.
const (
	RuleSnapshotUnanswered = "snapshot_unanswered"
	RuleSnapshotStale      = "snapshot_stale"
	RuleNoProgress         = "no_progress"
	RuleJobUnclaimed       = "job_unclaimed"
	RuleJobUnfinished      = "job_unfinished"
	RuleTimerStalled       = "timer_stalled"
	RuleReceiptInvalid     = "receipt_invalid"
	RuleAuditChainBroken   = "audit_chain_broken"
)

// Severity of an alert.
type Severity string

const (
	Critical Severity = "critical"
	Warning  Severity = "warning"
)

// Alert is one condition found on one tick.
type Alert struct {
	// Key identifies the condition across ticks (rule plus subject).
	Key      string         `json:"key"`
	Rule     string         `json:"rule"`
	Severity Severity       `json:"severity"`
	Summary  string         `json:"summary"`
	Detail   map[string]any `json:"detail,omitempty"`
}

// PageKind is firing or resolved.
type PageKind string

const (
	Firing   PageKind = "firing"
	Resolved PageKind = "resolved"
)

// Page is what a Notifier sends.
type Page struct {
	Kind PageKind `json:"kind"`
	Alert
	At time.Time `json:"at"`
	// Since is when the condition was first seen in this streak.
	Since time.Time `json:"since"`
}

// Text renders a page as one line for chat.
func (p Page) Text() string {
	icon := "🔴"
	if p.Kind == Resolved {
		icon = "✅"
	} else if p.Severity == Warning {
		icon = "🟠"
	}
	return fmt.Sprintf("%s [%s] %s %s: %s", icon, strings.ToUpper(string(p.Kind)), p.Severity, p.Rule, p.Summary)
}

// Notifier sends pages.
type Notifier interface {
	Notify(ctx context.Context, p Page) error
}

/* ───────────────────────── the sentinel ───────────────────────── */

// Config configures a Sentinel.
type Config struct {
	Source Source // required
	// Receipts and Audit are optional; without them those checks are off.
	Receipts Receipts
	Audit    AuditChains
	// ReceiptKeys are the trusted receipt keys (the sentinel's own list,
	// never one the factory serves). AuditKeys verify checkpoints.
	ReceiptKeys receipt.KeySet
	AuditKeys   receipt.KeySet
	// ReceiptDomainTag defaults to receipt.DefaultDomainTag.
	ReceiptDomainTag string
	Rules            Rules
	Notifier         Notifier // required unless Rules.Shadow
	// StatePath, when set, keeps the sentinel's own state (streaks, pages,
	// progress history, verified heads) in a JSON file across restarts.
	StatePath string
	Logger    *slog.Logger
	Now       func() time.Time
}

// Sentinel evaluates the rules each tick and pages.
type Sentinel struct {
	cfg   Config
	rules Rules

	mu    sync.Mutex
	state state
}

type alertState struct {
	Streak    int       `json:"streak"`
	Since     time.Time `json:"since"`
	Firing    bool      `json:"firing"`
	LastPaged time.Time `json:"last_paged"`
	Alert     Alert     `json:"alert"`
}

type progress struct {
	At     time.Time `json:"at"`
	Tokens int64     `json:"tokens"`
	Passed int64     `json:"passed"`
	Merged int64     `json:"merged"`
}

type state struct {
	Alerts   map[string]*alertState `json:"alerts"`
	History  []progress             `json:"history"`
	Verified map[string]time.Time   `json:"verified"` // merged heads whose receipt verified
}

// New validates cfg and loads the state file when one is set.
func New(cfg Config) (*Sentinel, error) {
	if cfg.Source == nil {
		return nil, errors.New("sentinel: a Source is required")
	}
	if cfg.Notifier == nil && !cfg.Rules.Shadow {
		return nil, errors.New("sentinel: a Notifier is required outside shadow mode")
	}
	if cfg.Receipts != nil && len(cfg.ReceiptKeys) == 0 {
		return nil, errors.New("sentinel: receipt checks need ReceiptKeys")
	}
	if cfg.Audit != nil && len(cfg.AuditKeys) == 0 {
		return nil, errors.New("sentinel: audit checks need AuditKeys")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	s := &Sentinel{cfg: cfg, rules: cfg.Rules.withDefaults(), state: state{Alerts: map[string]*alertState{}, Verified: map[string]time.Time{}}}
	if cfg.StatePath != "" {
		raw, err := os.ReadFile(cfg.StatePath)
		switch {
		case err == nil:
			if err := json.Unmarshal(raw, &s.state); err != nil {
				return nil, fmt.Errorf("sentinel: state %s: %w", cfg.StatePath, err)
			}
			if s.state.Alerts == nil {
				s.state.Alerts = map[string]*alertState{}
			}
			if s.state.Verified == nil {
				s.state.Verified = map[string]time.Time{}
			}
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
	}
	return s, nil
}

// Tick runs every check once, updates the alert state, sends the pages
// that are due and returns the alerts found this tick. A notifier failure
// is returned (joined) after every page was tried; the alert stays due.
func (s *Sentinel) Tick(ctx context.Context) ([]Alert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	alerts := s.detect(ctx, now)
	pages := s.advance(alerts, now)
	var errs []error
	for _, p := range pages {
		if s.rules.Shadow {
			s.cfg.Logger.Info("sentinel: shadow page", "kind", p.Kind, "rule", p.Rule, "key", p.Key, "summary", p.Summary)
			continue
		}
		if err := s.cfg.Notifier.Notify(ctx, p); err != nil {
			errs = append(errs, fmt.Errorf("sentinel: page %s: %w", p.Key, err))
			if st := s.state.Alerts[p.Key]; st != nil && p.Kind == Firing {
				st.LastPaged, st.Firing = time.Time{}, false // try again next tick
			}
		}
	}
	if err := s.save(); err != nil {
		errs = append(errs, err)
	}
	return alerts, errors.Join(errs...)
}

// Run ticks every interval until ctx ends, logging errors.
func (s *Sentinel) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := s.Tick(ctx); err != nil {
			s.cfg.Logger.Error("sentinel: tick", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// advance applies one tick's alerts to the state and returns the pages due.
func (s *Sentinel) advance(alerts []Alert, now time.Time) []Page {
	var pages []Page
	seen := map[string]bool{}
	for _, a := range alerts {
		seen[a.Key] = true
		st := s.state.Alerts[a.Key]
		if st == nil {
			st = &alertState{}
			s.state.Alerts[a.Key] = st
		}
		if st.Streak == 0 {
			st.Since = now
		}
		st.Streak++
		st.Alert = a
		cool := !st.LastPaged.IsZero() && now.Sub(st.LastPaged) < time.Duration(s.rules.Cooldown)
		if st.Streak >= s.rules.ConfirmTicks && !cool {
			st.Firing, st.LastPaged = true, now
			pages = append(pages, Page{Kind: Firing, Alert: a, At: now, Since: st.Since})
		} else if st.Streak >= s.rules.ConfirmTicks {
			st.Firing = true
		}
	}
	for _, key := range sortedKeys(s.state.Alerts) {
		st := s.state.Alerts[key]
		if seen[key] {
			continue
		}
		if st.Firing && !st.LastPaged.IsZero() {
			pages = append(pages, Page{Kind: Resolved, Alert: st.Alert, At: now, Since: st.Since})
		}
		st.Streak, st.Firing = 0, false
		if st.LastPaged.IsZero() || now.Sub(st.LastPaged) >= time.Duration(s.rules.Cooldown) {
			delete(s.state.Alerts, key)
		}
	}
	return pages
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Sentinel) save() error {
	if s.cfg.StatePath == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.cfg.StatePath), 0o700); err != nil {
		return err
	}
	tmp := s.cfg.StatePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.cfg.StatePath)
}

/* ───────────────────────── detection ───────────────────────── */

func (s *Sentinel) detect(ctx context.Context, now time.Time) []Alert {
	var alerts []Alert
	sctx, cancel := context.WithTimeout(ctx, time.Duration(s.rules.SourceTimeout))
	snap, err := s.cfg.Source.Snapshot(sctx)
	cancel()
	switch {
	case err != nil || snap == nil:
		msg := "no snapshot"
		if err != nil {
			msg = err.Error()
		}
		alerts = append(alerts, Alert{Key: RuleSnapshotUnanswered, Rule: RuleSnapshotUnanswered, Severity: Critical,
			Summary: "the status snapshot did not answer: " + truncate(msg, 200)})
	default:
		alerts = append(alerts, s.checkSnapshot(snap, now)...)
		if s.cfg.Receipts != nil {
			alerts = append(alerts, s.checkReceipts(ctx, snap.Merges)...)
		}
	}
	if s.cfg.Audit != nil {
		alerts = append(alerts, s.checkAudit(ctx, now)...)
	}
	return alerts
}

func (s *Sentinel) checkSnapshot(snap *Snapshot, now time.Time) []Alert {
	var alerts []Alert
	r := s.rules
	if age := now.Sub(snap.TakenAt); age > time.Duration(r.StaleAfter) {
		alerts = append(alerts, Alert{Key: RuleSnapshotStale, Rule: RuleSnapshotStale, Severity: Critical,
			Summary: fmt.Sprintf("the status snapshot is %s old (limit %s)", age.Truncate(time.Second), time.Duration(r.StaleAfter)),
			Detail:  map[string]any{"taken_at": snap.TakenAt}})
	}

	// Progress: compare with the newest recorded snapshot at least a window old.
	window := time.Duration(r.ProgressWindow)
	s.state.History = append(s.state.History, progress{At: snap.TakenAt, Tokens: snap.TokensSpent, Passed: snap.GatesPassed, Merged: snap.Merged})
	var base *progress
	for i := range s.state.History {
		if h := &s.state.History[i]; !snap.TakenAt.Before(h.At.Add(window)) {
			base = h
		}
	}
	if base != nil {
		dt, dp, dm := snap.TokensSpent-base.Tokens, snap.GatesPassed-base.Passed, snap.Merged-base.Merged
		if dt >= r.MinTokens && dp <= 0 && dm <= 0 {
			alerts = append(alerts, Alert{Key: RuleNoProgress, Rule: RuleNoProgress, Severity: Critical,
				Summary: fmt.Sprintf("%d tokens spent in %s with nothing passed or merged", dt, snap.TakenAt.Sub(base.At).Truncate(time.Minute)),
				Detail:  map[string]any{"tokens": dt, "since": base.At}})
		}
	}
	keep := s.state.History[:0]
	for _, h := range s.state.History {
		if snap.TakenAt.Sub(h.At) <= 2*window {
			keep = append(keep, h)
		}
	}
	s.state.History = keep

	var unclaimed, unfinished []string
	for _, j := range snap.Jobs {
		switch {
		case j.ClaimedAt == nil && now.Sub(j.QueuedAt) > time.Duration(r.ClaimTimeout):
			unclaimed = append(unclaimed, j.ID)
		case j.ClaimedAt != nil && now.Sub(*j.ClaimedAt) > time.Duration(r.FinishTimeout):
			unfinished = append(unfinished, j.ID)
		}
	}
	if len(unclaimed) > 0 {
		alerts = append(alerts, Alert{Key: RuleJobUnclaimed, Rule: RuleJobUnclaimed, Severity: Critical,
			Summary: fmt.Sprintf("%d jobs queued longer than %s without a claim: %s", len(unclaimed), time.Duration(r.ClaimTimeout), listOf(unclaimed)),
			Detail:  map[string]any{"jobs": unclaimed}})
	}
	if len(unfinished) > 0 {
		alerts = append(alerts, Alert{Key: RuleJobUnfinished, Rule: RuleJobUnfinished, Severity: Warning,
			Summary: fmt.Sprintf("%d jobs claimed longer than %s without finishing: %s", len(unfinished), time.Duration(r.FinishTimeout), listOf(unfinished)),
			Detail:  map[string]any{"jobs": unfinished}})
	}
	for _, t := range snap.Timers {
		period := time.Duration(t.PeriodSeconds) * time.Second
		if period <= 0 {
			continue
		}
		if age := now.Sub(t.LastRun); age > 2*period {
			alerts = append(alerts, Alert{Key: RuleTimerStalled + ":" + t.Name, Rule: RuleTimerStalled, Severity: Critical,
				Summary: fmt.Sprintf("timer %s last ran %s ago, more than twice its period %s", t.Name, age.Truncate(time.Second), period),
				Detail:  map[string]any{"timer": t.Name, "last_run": t.LastRun}})
		}
	}
	return alerts
}

func (s *Sentinel) checkReceipts(ctx context.Context, merges []Merge) []Alert {
	var alerts []Alert
	v := &receipt.Verifier{Keys: s.cfg.ReceiptKeys, DomainTag: s.cfg.ReceiptDomainTag, Now: s.cfg.Now}
	for _, m := range merges {
		if _, ok := s.state.Verified[m.HeadSHA]; ok {
			continue
		}
		problem := ""
		rs, err := s.cfg.Receipts.Receipts(ctx, m)
		switch {
		case err != nil:
			problem = "could not read its receipts: " + err.Error()
		case len(rs) == 0:
			problem = "no receipt was stored"
		default:
			problem = "no receipt verifies"
			for i := range rs {
				r := &rs[i]
				if m.ReceiptID != "" && r.Statement.ReceiptID != m.ReceiptID {
					continue
				}
				if err := v.Verify(r, m.HeadSHA); err != nil {
					problem = err.Error()
					continue
				}
				if r.Statement.Verdict != receipt.VerdictPass {
					problem = "its receipt's verdict is " + string(r.Statement.Verdict)
					continue
				}
				problem = ""
				break
			}
		}
		if problem == "" {
			s.state.Verified[m.HeadSHA] = m.MergedAt
			continue
		}
		alerts = append(alerts, Alert{Key: RuleReceiptInvalid + ":" + m.HeadSHA, Rule: RuleReceiptInvalid, Severity: Critical,
			Summary: fmt.Sprintf("head %s merged to main (%s) has no verifying receipt: %s", short(m.HeadSHA), m.Project, truncate(problem, 200)),
			Detail:  map[string]any{"head_sha": m.HeadSHA, "merge_commit": m.MergeCommit, "receipt_id": m.ReceiptID}})
	}
	// Forget heads verified long ago.
	for h, at := range s.state.Verified {
		if s.cfg.Now().Sub(at) > 30*24*time.Hour {
			delete(s.state.Verified, h)
		}
	}
	return alerts
}

func (s *Sentinel) checkAudit(ctx context.Context, now time.Time) []Alert {
	chains, err := s.cfg.Audit.Chains(ctx)
	if err != nil {
		return []Alert{{Key: RuleAuditChainBroken + ":read", Rule: RuleAuditChainBroken, Severity: Critical,
			Summary: "the audit export could not be read: " + truncate(err.Error(), 200)}}
	}
	var alerts []Alert
	for _, chain := range chains {
		brk := func(kind audit.BreakKind, seq uint64, msg string) {
			alerts = append(alerts, Alert{Key: RuleAuditChainBroken + ":" + chain, Rule: RuleAuditChainBroken, Severity: Critical,
				Summary: fmt.Sprintf("audit chain %s: %s", chain, msg),
				Detail:  map[string]any{"chain": chain, "kind": string(kind), "seq": seq}})
		}
		cps, err := s.cfg.Audit.Checkpoints(ctx, chain)
		if err != nil {
			brk(audit.BreakCheckpoint, 0, "checkpoints unreadable: "+err.Error())
			continue
		}
		var from *audit.Checkpoint
		seq := uint64(1)
		if len(cps) > 0 {
			from = &cps[len(cps)-1]
			seq = from.ChainSeq
			if err := from.Verify(s.cfg.AuditKeys); err != nil {
				brk(audit.BreakCheckpointSignature, from.ChainSeq, err.Error())
				continue
			}
		}
		events, err := s.cfg.Audit.Events(ctx, chain, seq)
		if err != nil {
			brk(audit.BreakGap, seq, "events unreadable: "+err.Error())
			continue
		}
		if err := audit.VerifyChain(events, from); err != nil {
			var ce *audit.ChainError
			if errors.As(err, &ce) {
				brk(ce.Kind, ce.Seq, err.Error())
			} else {
				brk(audit.BreakHash, seq, err.Error())
			}
			continue
		}
		// An idle chain is not checkpointed again, so a checkpoint is stale
		// only when events came after it (or none was ever made).
		maxAge := time.Duration(s.rules.CheckpointMaxAge)
		switch {
		case from != nil && len(events) > 1 && now.Sub(from.CreatedAt) > maxAge:
			brk(audit.BreakCheckpointStale, from.ChainSeq, fmt.Sprintf("the newest checkpoint is %s old (limit %s)", now.Sub(from.CreatedAt).Truncate(time.Minute), maxAge))
		case from == nil && len(events) > 0 && now.Sub(events[0].OccurredAt) > maxAge:
			brk(audit.BreakCheckpointStale, 0, fmt.Sprintf("no checkpoint, and the chain is %s old (limit %s)", now.Sub(events[0].OccurredAt).Truncate(time.Minute), maxAge))
		}
	}
	return alerts
}

func listOf(ids []string) string {
	if len(ids) > 5 {
		return strings.Join(ids[:5], ", ") + fmt.Sprintf(" and %d more", len(ids)-5)
	}
	return strings.Join(ids, ", ")
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
