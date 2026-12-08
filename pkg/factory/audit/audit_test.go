package audit

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/receipt"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

func newLog(t *testing.T, sink Sink) (*Log, *receipt.Signer) {
	t.Helper()
	priv, err := receipt.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	s := receipt.NewSigner(priv)
	c := &clock{t: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}
	return New(sink, WithClock(c.now), WithSigner(s)), s
}

func appendN(t *testing.T, l *Log, chain string, n int) []Event {
	t.Helper()
	var out []Event
	for i := 0; i < n; i++ {
		e, err := l.Append(context.Background(), Event{
			Actor: "system:worker", Action: "mission.advanced", ChainKey: chain,
			EntityType: "mission", EntityID: "019a9001-1a2b-7c3d-8e4f-5a6b7c8d9e0f",
			Detail: map[string]any{"step": i, "note": "ok"}, RulesHash: strings.Repeat("ab", 32),
		})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func TestAppendChains(t *testing.T) {
	l, _ := newLog(t, NewMemorySink())
	ctx := context.Background()
	evs := appendN(t, l, "", 3)
	if evs[0].ChainKey != InstallChain || evs[0].ChainSeq != 1 || evs[0].PrevHash != ZeroHash {
		t.Fatalf("first event %+v", evs[0])
	}
	for i := 1; i < 3; i++ {
		if evs[i].ChainSeq != uint64(i+1) || evs[i].PrevHash != evs[i-1].Hash {
			t.Fatalf("event %d not chained", i)
		}
	}
	// A project chain is its own chain.
	p, err := l.Append(ctx, Event{Actor: "person:p1", Action: "work_order.created", ProjectID: "proj-1"})
	if err != nil || p.ChainKey != "proj-1" || p.ChainSeq != 1 || p.Outcome != OutcomeAllowed || p.ID == "" {
		t.Fatalf("%+v %v", p, err)
	}
	if err := l.Verify(ctx, InstallChain, nil); err != nil {
		t.Fatal(err)
	}
	// Required fields and floats.
	if _, err := l.Append(ctx, Event{Action: "x"}); err == nil {
		t.Fatal("no actor accepted")
	}
	if _, err := l.Append(ctx, Event{Actor: "a", Action: "x", Detail: map[string]any{"ratio": 0.5}}); !errors.Is(err, receipt.ErrFloat) {
		t.Fatalf("float: %v", err)
	}
	// The caller's map is copied.
	d := map[string]any{"n": 1}
	e, _ := l.Append(ctx, Event{Actor: "a", Action: "x", Detail: d})
	d["n"] = 2
	if err := l.Verify(ctx, InstallChain, nil); err != nil {
		t.Fatalf("mutating the caller's map broke the chain: %v (%v)", err, e.Detail)
	}
}

func TestHashLayout(t *testing.T) {
	// Moving bytes between adjacent fields changes the hash.
	base := Event{ChainKey: "c", ChainSeq: 1, PrevHash: ZeroHash, OccurredAt: time.Unix(1, 0), Actor: "ab", Action: "c", Outcome: OutcomeAllowed}
	moved := base
	moved.Actor, moved.Action = "a", "bc"
	var p [32]byte
	h1, _ := ComputeHash(&base, p)
	h2, _ := ComputeHash(&moved, p)
	if h1 == h2 {
		t.Fatal("field boundaries are not separated")
	}
	// No rules hash and an empty one hash the same; a present one differs.
	withRules := base
	withRules.RulesHash = "x"
	h3, _ := ComputeHash(&withRules, p)
	if h3 == h1 {
		t.Fatal("rules_hash is outside the hash")
	}
	// A UUID entity id hashes as its 16 bytes, case-insensitively.
	u1, u2 := base, base
	u1.EntityID = "019A9001-1A2B-7C3D-8E4F-5A6B7C8D9E0F"
	u2.EntityID = "019a9001-1a2b-7c3d-8e4f-5a6b7c8d9e0f"
	a, _ := ComputeHash(&u1, p)
	b, _ := ComputeHash(&u2, p)
	if a != b {
		t.Fatal("uuid entity ids are not hashed as bytes")
	}
	// Request and trace ids are outside the hash.
	r := base
	r.RequestID, r.TraceID = "req", "trace"
	h4, _ := ComputeHash(&r, p)
	if h4 != h1 {
		t.Fatal("request_id is inside the hash")
	}
	bad := base
	bad.PrevHash = "zz"
	if _, err := ComputeHash(&bad, p); err == nil {
		t.Fatal("bad prev hash accepted")
	}
}

func TestVerifyBreaks(t *testing.T) {
	l, _ := newLog(t, NewMemorySink())
	evs := appendN(t, l, "c", 5)
	clone := func() []Event { return append([]Event(nil), evs...) }
	cases := []struct {
		name string
		mut  func([]Event) []Event
		from *Checkpoint
		seq  uint64
		kind BreakKind
	}{
		{"intact", func(e []Event) []Event { return e }, nil, 0, ""},
		{"deleted row", func(e []Event) []Event { return append(e[:2:2], e[3:]...) }, nil, 3, BreakGap},
		{"first row deleted", func(e []Event) []Event { return e[1:] }, nil, 1, BreakGap},
		{"reordered", func(e []Event) []Event { e[1], e[2] = e[2], e[1]; return e }, nil, 2, BreakGap},
		{"payload edited", func(e []Event) []Event { e[2].Detail = map[string]any{"step": 99}; return e }, nil, 3, BreakPayloadHash},
		{"actor edited", func(e []Event) []Event { e[3].Actor = "person:mallory"; return e }, nil, 4, BreakHash},
		{"time edited", func(e []Event) []Event { e[3].OccurredAt = e[3].OccurredAt.Add(time.Microsecond); return e }, nil, 4, BreakHash},
		{"outcome relabelled", func(e []Event) []Event { e[4].Outcome = OutcomeRefused; return e }, nil, 5, BreakHash},
		{"row rehashed but chain not", func(e []Event) []Event {
			e[2].Actor = "x"
			p, _ := ComputePayloadHash(&e[2])
			h, _ := ComputeHash(&e[2], p)
			e[2].Hash = hex.EncodeToString(h[:])
			return e
		}, nil, 4, BreakPrevHash},
		{"bad genesis", func(e []Event) []Event { e[0].PrevHash = strings.Repeat("11", 32); return e }, nil, 1, BreakPrevHash},
		{"from checkpoint", func(e []Event) []Event { return e[2:] }, &Checkpoint{ChainKey: "c", ChainSeq: 3, HeadHash: evs[2].Hash}, 0, ""},
		{"checkpoint hash differs", func(e []Event) []Event { return e[2:] }, &Checkpoint{ChainKey: "c", ChainSeq: 3, HeadHash: evs[1].Hash}, 3, BreakCheckpoint},
		{"checkpointed row missing", func(e []Event) []Event { return e[3:] }, &Checkpoint{ChainKey: "c", ChainSeq: 3, HeadHash: evs[2].Hash}, 3, BreakCheckpoint},
		{"everything after a checkpoint deleted", func(e []Event) []Event { return nil }, &Checkpoint{ChainKey: "c", ChainSeq: 3, HeadHash: evs[2].Hash}, 3, BreakCheckpoint},
		{"foreign chain row", func(e []Event) []Event { e[1].ChainKey = "d"; return e }, nil, 2, BreakGap},
	}
	for _, c := range cases {
		err := VerifyChain(c.mut(clone()), c.from)
		if c.kind == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		var ce *ChainError
		if !errors.As(err, &ce) || ce.Kind != c.kind || ce.Seq != c.seq || !errors.Is(err, ErrChainBroken) {
			t.Errorf("%s: got %v, want %s at %d", c.name, err, c.kind, c.seq)
		}
	}
}

func TestCheckpoints(t *testing.T) {
	ctx := context.Background()
	sink := NewMemorySink()
	l, s := newLog(t, sink)
	keys := receipt.NewKeySet(s.PublicKey())
	appendN(t, l, "c", 3)
	cp, err := l.Checkpoint(ctx, "c")
	if err != nil || cp == nil || cp.ChainSeq != 3 || cp.KeyID != s.KeyID() {
		t.Fatalf("%+v %v", cp, err)
	}
	if err := cp.Verify(keys); err != nil {
		t.Fatal(err)
	}
	// Nothing moved: no new checkpoint.
	if again, err := l.Checkpoint(ctx, "c"); again != nil || err != nil {
		t.Fatalf("%v %v", again, err)
	}
	appendN(t, l, "c", 2)
	appendN(t, l, "other", 1)
	made, err := l.CheckpointAll(ctx)
	if err != nil || len(made) != 2 {
		t.Fatalf("%v %v", made, err)
	}
	if err := l.VerifyFromLatest(ctx, "c", keys); err != nil {
		t.Fatal(err)
	}
	// A tampered checkpoint or an untrusted key fails.
	bad := made[0]
	bad.ChainSeq++
	if err := bad.Verify(keys); !errors.Is(err, ErrChainBroken) {
		t.Fatalf("tampered checkpoint: %v", err)
	}
	if err := made[0].Verify(receipt.KeySet{}); err == nil {
		t.Fatal("untrusted key accepted")
	}
	// A broken chain is not checkpointed.
	sink.mu.Lock()
	sink.events["c"][4].Actor = "person:mallory"
	sink.mu.Unlock()
	appendN(t, l, "c", 1)
	if cp, err := l.Checkpoint(ctx, "c"); cp != nil || !errors.Is(err, ErrChainBroken) {
		t.Fatalf("broken chain checkpointed: %v %v", cp, err)
	}
	// No signer.
	if _, err := New(sink).Checkpoint(ctx, "c"); err == nil {
		t.Fatal("checkpoint without a signer")
	}
}

func TestRun(t *testing.T) {
	sink := NewMemorySink()
	l, _ := newLog(t, sink)
	appendN(t, l, "c", 2)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx, 5*time.Millisecond, nil); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		cps, _ := sink.Checkpoints(context.Background(), "c")
		if len(cps) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run made no checkpoint")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestFileSinkAndExport(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "audit")
	sink, err := OpenFileSink(dir)
	if err != nil {
		t.Fatal(err)
	}
	l, s := newLog(t, sink)
	appendN(t, l, "c", 4)
	big := map[string]any{"id": int64(9007199254740993)} // beyond float64 precision
	if _, err := l.Append(ctx, Event{Actor: "a", Action: "x", ChainKey: "c", Detail: big}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Checkpoint(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(dir, EventsFile))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
	// Reopen: heads are recovered and the chain continues.
	sink2, err := OpenFileSink(dir)
	if err != nil {
		t.Fatal(err)
	}
	l2 := New(sink2, WithSigner(s))
	e, err := l2.Append(ctx, Event{Actor: "a", Action: "y", ChainKey: "c"})
	if err != nil || e.ChainSeq != 6 {
		t.Fatalf("%+v %v", e, err)
	}
	if err := l2.VerifyFromLatest(ctx, "c", receipt.NewKeySet(s.PublicKey())); err != nil {
		t.Fatal(err)
	}
	if chains, _ := sink2.Chains(ctx); len(chains) != 1 || chains[0] != "c" {
		t.Fatalf("chains %v", chains)
	}
	// Export from the checkpoint, read it back, verify outside the log.
	cps, _ := sink2.Checkpoints(ctx, "c")
	var buf bytes.Buffer
	first, last, err := l2.Export(ctx, &buf, "c", cps[0].ChainSeq, 0)
	if err != nil || first != 5 || last != 6 {
		t.Fatalf("%d-%d %v", first, last, err)
	}
	if ExportName("c", first, last) != "audit-events/c/5-6.jsonl" {
		t.Fatal(ExportName("c", first, last))
	}
	back, err := ReadExport(&buf)
	if err != nil || len(back) != 2 {
		t.Fatalf("%d %v", len(back), err)
	}
	if err := VerifyChain(back, &cps[0]); err != nil {
		t.Fatal(err)
	}
	// A bounded export.
	buf.Reset()
	if _, last, _ := l2.Export(ctx, &buf, "c", 1, 3); last != 3 {
		t.Fatalf("to 3: %d", last)
	}
	// Tamper with the file on disk: verification finds it.
	raw, _ := os.ReadFile(filepath.Join(dir, EventsFile))
	raw = bytes.Replace(raw, []byte(`"step":2`), []byte(`"step":7`), 1)
	_ = os.WriteFile(filepath.Join(dir, EventsFile), raw, 0o600)
	if err := l2.Verify(ctx, "c", nil); !errors.Is(err, ErrChainBroken) {
		t.Fatalf("tampered file verified: %v", err)
	}
}
