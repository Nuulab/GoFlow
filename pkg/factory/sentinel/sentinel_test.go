package sentinel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/audit"
	"github.com/nuulab/goflow/pkg/factory/receipt"
)

var (
	ctx   = context.Background()
	start = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	quiet = slog.New(slog.NewTextHandler(io.Discard, nil))
)

const headA = "8d41e07c2b9a6f5e4d3c2b1a0f9e8d7c6b5a4f3e"

type capture struct {
	mu    sync.Mutex
	pages []Page
}

func (c *capture) Notify(_ context.Context, p Page) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pages = append(c.pages, p)
	return nil
}

func (c *capture) take() []Page {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.pages
	c.pages = nil
	return out
}

type world struct {
	now  time.Time
	snap Snapshot
	err  error
}

func (w *world) clock() time.Time { return w.now }

func (w *world) source() Source {
	return SourceFunc(func(context.Context) (*Snapshot, error) {
		if w.err != nil {
			return nil, w.err
		}
		s := w.snap
		return &s, nil
	})
}

func healthy(now time.Time) Snapshot {
	claimed := now.Add(-time.Minute)
	return Snapshot{
		TakenAt: now, TokensSpent: 100, GatesPassed: 5, Merged: 2,
		Jobs:   []Job{{ID: "j1", QueuedAt: now.Add(-time.Minute)}, {ID: "j2", QueuedAt: now.Add(-time.Hour), ClaimedAt: &claimed}},
		Timers: []Timer{{Name: "main_health", PeriodSeconds: 600, LastRun: now.Add(-5 * time.Minute)}},
	}
}

func rulesOf(a []Alert) []string {
	var out []string
	for _, x := range a {
		out = append(out, x.Rule)
	}
	return out
}

func TestLivenessRules(t *testing.T) {
	w := &world{now: start}
	w.snap = healthy(start)
	note := &capture{}
	s, err := New(Config{Source: w.source(), Notifier: note, Now: w.clock, Logger: quiet, Rules: Rules{ConfirmTicks: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := s.Tick(ctx); err != nil || len(a) != 0 {
		t.Fatalf("healthy: %v %v", rulesOf(a), err)
	}
	claimedLong := start.Add(-3 * time.Hour)
	cases := []struct {
		name string
		mut  func(*Snapshot)
		want string
	}{
		{"stale", func(s *Snapshot) { s.TakenAt = start.Add(-11 * time.Minute) }, RuleSnapshotStale},
		{"unclaimed", func(s *Snapshot) { s.Jobs = append(s.Jobs, Job{ID: "j9", QueuedAt: start.Add(-31 * time.Minute)}) }, RuleJobUnclaimed},
		{"unfinished", func(s *Snapshot) {
			s.Jobs = append(s.Jobs, Job{ID: "j8", QueuedAt: claimedLong, ClaimedAt: &claimedLong})
		}, RuleJobUnfinished},
		{"timer stalled", func(s *Snapshot) { s.Timers[0].LastRun = start.Add(-21 * time.Minute) }, RuleTimerStalled},
		{"timer within twice its period", func(s *Snapshot) { s.Timers[0].LastRun = start.Add(-19 * time.Minute) }, ""},
	}
	for _, c := range cases {
		snap := healthy(start)
		c.mut(&snap)
		s2, _ := New(Config{Source: SourceFunc(func(context.Context) (*Snapshot, error) { return &snap, nil }), Notifier: note, Now: w.clock, Logger: quiet})
		a, _ := s2.Tick(ctx)
		got := strings.Join(rulesOf(a), ",")
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Unanswered.
	w.err = errors.New("connection refused")
	a, _ := s.Tick(ctx)
	if len(a) != 1 || a[0].Rule != RuleSnapshotUnanswered || !strings.Contains(a[0].Summary, "connection refused") {
		t.Fatalf("%+v", a)
	}
}

func TestNoProgress(t *testing.T) {
	w := &world{now: start}
	w.snap = healthy(start)
	s, _ := New(Config{Source: w.source(), Notifier: &capture{}, Now: w.clock, Logger: quiet, Rules: Rules{ProgressWindow: Duration(time.Hour)}})
	step := func(d time.Duration, tokens, passed, merged int64) []string {
		w.now = w.now.Add(d)
		w.snap.TakenAt, w.snap.TokensSpent, w.snap.GatesPassed, w.snap.Merged = w.now, tokens, passed, merged
		w.snap.Jobs, w.snap.Timers = nil, nil
		a, _ := s.Tick(ctx)
		return rulesOf(a)
	}
	if r := step(0, 100, 5, 2); len(r) != 0 {
		t.Fatal(r)
	}
	if r := step(30*time.Minute, 500, 5, 2); len(r) != 0 {
		t.Fatalf("inside the first window: %v", r)
	}
	if r := step(31*time.Minute, 900, 5, 2); len(r) != 1 || r[0] != RuleNoProgress {
		t.Fatalf("tokens with no progress: %v", r)
	}
	if r := step(10*time.Minute, 950, 6, 2); len(r) != 0 {
		t.Fatalf("a pass is progress: %v", r)
	}
	if r := step(61*time.Minute, 950, 6, 2); len(r) != 0 {
		t.Fatalf("no tokens spent is idle, not stuck: %v", r)
	}
}

func TestConfirmCooldownResolve(t *testing.T) {
	w := &world{now: start, err: errors.New("down")}
	note := &capture{}
	s, _ := New(Config{Source: w.source(), Notifier: note, Now: w.clock, Logger: quiet, Rules: Rules{Cooldown: Duration(time.Hour)}})
	tick := func(d time.Duration) []Page {
		w.now = w.now.Add(d)
		if _, err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		return note.take()
	}
	if p := tick(0); len(p) != 0 {
		t.Fatal("paged on the first sighting")
	}
	p := tick(time.Minute)
	if len(p) != 1 || p[0].Kind != Firing || p[0].Rule != RuleSnapshotUnanswered || !p[0].Since.Equal(start) {
		t.Fatalf("confirmed: %+v", p)
	}
	if p := tick(time.Minute); len(p) != 0 {
		t.Fatal("re-paged inside the cooldown")
	}
	if p := tick(time.Hour); len(p) != 1 || p[0].Kind != Firing {
		t.Fatalf("repage after the cooldown: %+v", p)
	}
	w.err = nil
	w.snap = healthy(w.now.Add(time.Minute))
	p = tick(time.Minute)
	if len(p) != 1 || p[0].Kind != Resolved {
		t.Fatalf("resolve: %+v", p)
	}
	if !strings.Contains(p[0].Text(), "RESOLVED") {
		t.Fatal(p[0].Text())
	}
	// A blip of one tick never pages.
	w.err = errors.New("blip")
	if p := tick(2 * time.Hour); len(p) != 0 {
		t.Fatal("one tick paged")
	}
	w.err = nil
	w.snap = healthy(w.now.Add(time.Minute))
	if p := tick(time.Minute); len(p) != 0 {
		t.Fatalf("an unpaged blip resolved: %+v", p)
	}
}

func TestNotifierFailureRetries(t *testing.T) {
	w := &world{now: start, err: errors.New("down")}
	fail := true
	var sent int
	n := NotifierFunc(func(context.Context, Page) error {
		if fail {
			return errors.New("smtp down")
		}
		sent++
		return nil
	})
	s, _ := New(Config{Source: w.source(), Notifier: n, Now: w.clock, Logger: quiet, Rules: Rules{ConfirmTicks: 1}})
	if _, err := s.Tick(ctx); err == nil {
		t.Fatal("notifier failure not reported")
	}
	fail = false
	w.now = w.now.Add(time.Minute)
	if _, err := s.Tick(ctx); err != nil || sent != 1 {
		t.Fatalf("not retried: %v %d", err, sent)
	}
}

func TestShadowAndState(t *testing.T) {
	w := &world{now: start, err: errors.New("down")}
	if _, err := New(Config{Source: w.source()}); err == nil {
		t.Fatal("no notifier outside shadow")
	}
	s, err := New(Config{Source: w.source(), Now: w.clock, Logger: quiet, Rules: Rules{Shadow: true, ConfirmTicks: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := s.Tick(ctx); err != nil || len(a) != 1 {
		t.Fatalf("shadow: %v %v", a, err)
	}
	// State survives a restart: the second process confirms the first one's sighting.
	path := filepath.Join(t.TempDir(), "state", "state.json")
	note := &capture{}
	s1, _ := New(Config{Source: w.source(), Notifier: note, Now: w.clock, Logger: quiet, StatePath: path})
	_, _ = s1.Tick(ctx)
	if len(note.take()) != 0 {
		t.Fatal("paged on the first tick")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state file: %v", err)
	}
	w.now = w.now.Add(5 * time.Minute)
	s2, err := New(Config{Source: w.source(), Notifier: note, Now: w.clock, Logger: quiet, StatePath: path})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s2.Tick(ctx)
	if p := note.take(); len(p) != 1 {
		t.Fatalf("the restarted sentinel did not confirm: %+v", p)
	}
}

func signedReceipt(t *testing.T, s *receipt.Signer, head string, verdict receipt.Verdict) receipt.Receipt {
	t.Helper()
	r, err := s.Sign(receipt.Statement{ReceiptID: "019a9001-1a2b-7c3d-8e4f-5a6b7c8d9e0f", Scope: receipt.ScopeMission, ProjectKey: "GF", MissionKey: "GF-M1", HeadSHA: head, Verdict: verdict, IssuedAt: start.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return *r
}

func TestReceipts(t *testing.T) {
	priv, _ := receipt.GenerateKey()
	signer := receipt.NewSigner(priv)
	rogue, _ := receipt.GenerateKey()
	rogueSigner := receipt.NewSigner(rogue)
	root := t.TempDir()
	write := func(head, name string, r receipt.Receipt) {
		_ = os.MkdirAll(filepath.Join(root, head), 0o700)
		raw, _ := json.Marshal(r)
		_ = os.WriteFile(filepath.Join(root, head, name), raw, 0o600)
	}
	heads := map[string]string{
		"good":     strings.Repeat("a", 40),
		"missing":  strings.Repeat("b", 40),
		"rogue":    strings.Repeat("c", 40),
		"wrong":    strings.Repeat("d", 40),
		"failing":  strings.Repeat("e", 40),
		"tampered": strings.Repeat("f", 40),
	}
	write(heads["good"], "r.json", signedReceipt(t, signer, heads["good"], receipt.VerdictPass))
	write(heads["rogue"], "r.json", signedReceipt(t, rogueSigner, heads["rogue"], receipt.VerdictPass))
	write(heads["wrong"], "r.json", signedReceipt(t, signer, heads["good"], receipt.VerdictPass))
	write(heads["failing"], "r.json", signedReceipt(t, signer, heads["failing"], receipt.VerdictFail))
	tr := signedReceipt(t, signer, heads["tampered"], receipt.VerdictFail)
	tr.Statement.Verdict = receipt.VerdictPass
	write(heads["tampered"], "r.json", tr)

	w := &world{now: start}
	w.snap = healthy(start)
	for _, h := range heads {
		w.snap.Merges = append(w.snap.Merges, Merge{HeadSHA: h, MergedAt: start.Add(-time.Minute), Project: "GF"})
	}
	s, err := New(Config{Source: w.source(), Notifier: &capture{}, Now: w.clock, Logger: quiet,
		Receipts: DirReceipts{Root: root}, ReceiptKeys: receipt.NewKeySet(signer.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.Tick(ctx)
	bad := map[string]string{}
	for _, x := range a {
		if x.Rule != RuleReceiptInvalid {
			t.Errorf("unexpected %s", x.Rule)
		}
		bad[x.Detail["head_sha"].(string)] = x.Summary
	}
	for name, h := range heads {
		_, flagged := bad[h]
		if flagged != (name != "good") {
			t.Errorf("%s: flagged=%v (%s)", name, flagged, bad[h])
		}
	}
	if !strings.Contains(bad[heads["rogue"]], "receipt_unknown_key") || !strings.Contains(bad[heads["wrong"]], "receipt_stale") ||
		!strings.Contains(bad[heads["tampered"]], "receipt_signature_invalid") || !strings.Contains(bad[heads["missing"]], "no receipt") {
		t.Errorf("reasons: %v", bad)
	}
	// A merge that names its receipt id must have exactly that receipt.
	w.snap.Merges = []Merge{{HeadSHA: heads["good"], ReceiptID: "019a9001-0000-7000-8000-000000000000"}}
	s2, _ := New(Config{Source: w.source(), Notifier: &capture{}, Now: w.clock, Logger: quiet, Receipts: DirReceipts{Root: root}, ReceiptKeys: receipt.NewKeySet(signer.PublicKey())})
	if a, _ := s2.Tick(ctx); len(a) != 1 {
		t.Fatalf("receipt id mismatch: %v", rulesOf(a))
	}
	if _, err := New(Config{Source: w.source(), Notifier: &capture{}, Receipts: DirReceipts{Root: root}}); err == nil {
		t.Fatal("receipts without keys")
	}
	if _, err := (DirReceipts{Root: root}).Receipts(ctx, Merge{HeadSHA: "../x"}); err == nil {
		t.Fatal("path traversal")
	}
}

// tamperAudit serves a sink's chains with one event altered.
type tamperAudit struct {
	*audit.MemorySink
	seq uint64
}

func (t tamperAudit) Events(ctx context.Context, chain string, from uint64) ([]audit.Event, error) {
	ev, err := t.MemorySink.Events(ctx, chain, from)
	for i := range ev {
		if ev[i].ChainSeq == t.seq {
			ev[i].Actor = "person:mallory"
		}
	}
	return ev, err
}

func TestAuditChain(t *testing.T) {
	priv, _ := receipt.GenerateKey()
	signer := receipt.NewSigner(priv)
	keys := receipt.NewKeySet(signer.PublicKey())
	w := &world{now: start}
	w.snap = healthy(start)
	sink := audit.NewMemorySink()
	clock := start.Add(-time.Hour)
	log := audit.New(sink, audit.WithSigner(signer), audit.WithClock(func() time.Time { clock = clock.Add(time.Second); return clock }))
	for i := 0; i < 4; i++ {
		_, _ = log.Append(ctx, audit.Event{Actor: "system:worker", Action: "x", ChainKey: "proj"})
	}
	if _, err := log.Checkpoint(ctx, "proj"); err != nil {
		t.Fatal(err)
	}
	_, _ = log.Append(ctx, audit.Event{Actor: "system:worker", Action: "y", ChainKey: "proj"})

	run := func(src AuditChains, k receipt.KeySet) []Alert {
		s, err := New(Config{Source: w.source(), Notifier: &capture{}, Now: w.clock, Logger: quiet, Audit: src, AuditKeys: k})
		if err != nil {
			t.Fatal(err)
		}
		a, _ := s.Tick(ctx)
		return a
	}
	if a := run(sink, keys); len(a) != 0 {
		t.Fatalf("intact chain: %+v", a)
	}
	a := run(tamperAudit{sink, 5}, keys)
	if len(a) != 1 || a[0].Rule != RuleAuditChainBroken || a[0].Detail["kind"] != string(audit.BreakHash) || a[0].Detail["seq"] != uint64(5) {
		t.Fatalf("tampered after the checkpoint: %+v", a)
	}
	// Tampering before the checkpoint is outside what is re-verified, but the
	// checkpointed row itself is checked.
	a = run(tamperAudit{sink, 4}, keys)
	if len(a) != 1 || a[0].Detail["kind"] != string(audit.BreakHash) {
		t.Fatalf("checkpointed row tampered: %+v", a)
	}
	other, _ := receipt.GenerateKey()
	a = run(sink, receipt.NewKeySet(receipt.NewSigner(other).PublicKey()))
	if len(a) != 1 || a[0].Detail["kind"] != string(audit.BreakCheckpointSignature) {
		t.Fatalf("untrusted checkpoint key: %+v", a)
	}
	// The head moved and the checkpoint is older than the limit.
	w.now = start.Add(3 * time.Hour)
	w.snap = healthy(w.now)
	a = run(sink, keys)
	if len(a) != 1 || a[0].Detail["kind"] != string(audit.BreakCheckpointStale) {
		t.Fatalf("stale checkpoint: %+v", a)
	}
	if _, err := New(Config{Source: w.source(), Notifier: &capture{}, Audit: sink}); err == nil {
		t.Fatal("audit without keys")
	}
}

func TestNotifiersAndSource(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	var sigs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		sigs = append(sigs, r.Header.Get("X-GoFlow-Signature"))
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/fail") {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	p := Page{Kind: Firing, Alert: Alert{Key: "k", Rule: RuleNoProgress, Severity: Critical, Summary: "stuck"}, At: start}
	n := Multi{&Webhook{URL: srv.URL + "/hook", Secret: "s3cret"}, &Slack{WebhookURL: srv.URL + "/slack", Channel: "#factory"}}
	if err := n.Notify(ctx, p); err != nil {
		t.Fatal(err)
	}
	m := hmac.New(sha256.New, []byte("s3cret"))
	m.Write(bodies[0])
	if sigs[0] != "sha256="+hex.EncodeToString(m.Sum(nil)) {
		t.Fatal("webhook signature")
	}
	var slack map[string]string
	_ = json.Unmarshal(bodies[1], &slack)
	if !strings.Contains(slack["text"], "no_progress") || slack["channel"] != "#factory" {
		t.Fatalf("slack body %s", bodies[1])
	}
	if err := (&Webhook{URL: srv.URL + "/fail"}).Notify(ctx, p); err == nil {
		t.Fatal("HTTP 500 accepted")
	}
	var sb strings.Builder
	_ = Writer{W: &sb}.Notify(ctx, p)
	if !strings.Contains(sb.String(), "FIRING") {
		t.Fatal(sb.String())
	}

	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ro-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(healthy(start))
	}))
	defer status.Close()
	snap, err := (&HTTPSource{URL: status.URL, Token: "ro-token"}).Snapshot(ctx)
	if err != nil || snap.TokensSpent != 100 || len(snap.Jobs) != 2 {
		t.Fatalf("%+v %v", snap, err)
	}
	if _, err := (&HTTPSource{URL: status.URL, Token: "wrong"}).Snapshot(ctx); err == nil {
		t.Fatal("401 accepted")
	}
}

func TestConfig(t *testing.T) {
	priv, _ := receipt.GenerateKey()
	pub := receipt.NewSigner(priv).PublicKey()
	dir := t.TempDir()
	pubFile := filepath.Join(dir, "audit.pub")
	_ = os.WriteFile(pubFile, receipt.MarshalPublicKeyPEM(pub), 0o644)
	yml := `
interval: 90s
status: {url: "https://factory.internal/progress", token_env: SENTINEL_TOKEN}
receipts_dir: ` + dir + `
audit_dir: ` + dir + `
trusted_keys:
  - {key_id: ` + receipt.KeyID(pub) + `, public_key: "` + base64.StdEncoding.EncodeToString(pub) + `"}
audit_keys: [{file: ` + pubFile + `}]
rules: {stale_after: 5m, progress_window: 3600, confirm_ticks: 3, shadow: true}
notify:
  slack: [{webhook_url_env: SLACK_URL}]
  webhooks: [{url: "https://pager.internal/hook", secret_env: HOOK_SECRET}]
`
	path := filepath.Join(dir, "sentinel.yaml")
	_ = os.WriteFile(path, []byte(yml), 0o600)
	fc, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"SENTINEL_TOKEN": "t", "SLACK_URL": "https://hooks.slack.test/x", "HOOK_SECRET": "h"}
	cfg, every, err := fc.Build(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if every != 90*time.Second || time.Duration(cfg.Rules.StaleAfter) != 5*time.Minute || time.Duration(cfg.Rules.ProgressWindow) != time.Hour ||
		cfg.Rules.ConfirmTicks != 3 || !cfg.Rules.Shadow || len(cfg.ReceiptKeys) != 1 || len(cfg.AuditKeys) != 1 || len(cfg.Notifier.(Multi)) != 2 {
		t.Fatalf("%+v", cfg)
	}
	if _, _, err := fc.Build(func(string) string { return "" }); err == nil {
		t.Fatal("missing credentials accepted")
	}
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"status":{"url":"x"},"rules":{"stale_afterr":"1m"}}`), 0o600)
	if _, err := LoadConfig(bad); err == nil {
		t.Fatal("a misspelt rule was accepted")
	}
	wrongID := filepath.Join(dir, "wrong.json")
	_ = os.WriteFile(wrongID, []byte(`{"status":{"url":"x"},"receipts_dir":"/x","trusted_keys":[{"key_id":"0000000000000000","public_key":"`+base64.StdEncoding.EncodeToString(pub)+`"}]}`), 0o600)
	fc2, _ := LoadConfig(wrongID)
	if _, _, err := fc2.Build(nil); err == nil {
		t.Fatal("a key under the wrong id was trusted")
	}
}
