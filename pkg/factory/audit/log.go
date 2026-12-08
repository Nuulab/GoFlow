package audit

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory/receipt"
)

// CheckpointDomainTag prefixes a checkpoint's canonical JSON in the signed
// bytes.
const CheckpointDomainTag = "goflow-audit-checkpoint-v1\n"

// Checkpoint is the signed head of one chain at one moment.
type Checkpoint struct {
	ChainKey string `json:"chain_key"`
	ChainSeq uint64 `json:"chain_seq"`
	// HeadHash is the Hash of the event at ChainSeq.
	HeadHash string `json:"head_hash"`
	// CreatedAt is signed in whole seconds, UTC.
	CreatedAt time.Time `json:"created_at"`
	KeyID     string    `json:"key_id"`
	Signature string    `json:"signature"`
}

func (c Checkpoint) statement() map[string]any {
	return map[string]any{
		"chain_key":  c.ChainKey,
		"chain_seq":  c.ChainSeq,
		"head_hash":  c.HeadHash,
		"created_at": c.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// Verify checks the checkpoint's signature with a trusted key.
func (c Checkpoint) Verify(keys receipt.KeySet) error {
	pub, ok := keys[c.KeyID]
	if !ok {
		return &ChainError{ChainKey: c.ChainKey, Seq: c.ChainSeq, Kind: BreakCheckpointSignature, Detail: "key " + c.KeyID + " is not trusted"}
	}
	if receipt.KeyID(pub) != c.KeyID {
		return &ChainError{ChainKey: c.ChainKey, Seq: c.ChainSeq, Kind: BreakCheckpointSignature, Detail: "key id " + c.KeyID + " is not the key's own"}
	}
	if err := receipt.VerifyDetached(pub, CheckpointDomainTag, c.statement(), c.Signature); err != nil {
		return &ChainError{ChainKey: c.ChainKey, Seq: c.ChainSeq, Kind: BreakCheckpointSignature, Detail: err.Error()}
	}
	return nil
}

// SignCheckpoint signs c (setting KeyID, Signature and whole-second
// CreatedAt) with s.
func SignCheckpoint(s *receipt.Signer, c Checkpoint) (Checkpoint, error) {
	c.CreatedAt = c.CreatedAt.UTC().Truncate(time.Second)
	c.KeyID = s.KeyID()
	sig, err := s.SignValue(CheckpointDomainTag, c.statement())
	if err != nil {
		return Checkpoint{}, err
	}
	c.Signature = sig
	return c, nil
}

/* ───────────────────────── breaks ───────────────────────── */

// BreakKind names how a chain is broken.
type BreakKind string

const (
	BreakGap                 BreakKind = "gap"
	BreakPrevHash            BreakKind = "prev_hash_mismatch"
	BreakPayloadHash         BreakKind = "payload_hash_mismatch"
	BreakHash                BreakKind = "hash_mismatch"
	BreakCheckpoint          BreakKind = "checkpoint_mismatch"
	BreakCheckpointSignature BreakKind = "checkpoint_signature_invalid"
	BreakCheckpointStale     BreakKind = "checkpoint_stale"
)

// ChainError reports the first broken sequence of a chain.
type ChainError struct {
	ChainKey string    `json:"chain_key"`
	Seq      uint64    `json:"chain_seq"`
	Kind     BreakKind `json:"kind"`
	Detail   string    `json:"detail,omitempty"`
}

func (e *ChainError) Error() string {
	s := fmt.Sprintf("audit_chain_broken: chain %s at %d: %s", e.ChainKey, e.Seq, e.Kind)
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

// ErrChainBroken matches every *ChainError with errors.Is.
var ErrChainBroken = errors.New("audit_chain_broken")

// Is makes errors.Is(err, ErrChainBroken) true.
func (e *ChainError) Is(target error) bool { return target == ErrChainBroken }

// VerifyChain walks one chain's events in order and returns the first
// break, or nil. With from nil the events must start at sequence 1. With a
// checkpoint they must start at its sequence, and that event's hash must
// be the checkpoint's head hash. (Check the checkpoint's signature with
// Checkpoint.Verify first.)
func VerifyChain(events []Event, from *Checkpoint) error {
	chain := ""
	if from != nil {
		chain = from.ChainKey
	} else if len(events) > 0 {
		chain = events[0].ChainKey
	}
	brk := func(seq uint64, k BreakKind, format string, a ...any) error {
		return &ChainError{ChainKey: chain, Seq: seq, Kind: k, Detail: fmt.Sprintf(format, a...)}
	}
	var prev *Event
	for i := range events {
		e := &events[i]
		switch {
		case e.ChainKey != chain:
			return brk(e.ChainSeq, BreakGap, "event of chain %q inside chain %q", e.ChainKey, chain)
		case prev == nil && from != nil:
			if e.ChainSeq != from.ChainSeq {
				return brk(from.ChainSeq, BreakCheckpoint, "the checkpointed event is missing (first event is %d)", e.ChainSeq)
			}
			if e.Hash != from.HeadHash {
				return brk(e.ChainSeq, BreakCheckpoint, "hash %s is not the checkpoint's %s", short(e.Hash), short(from.HeadHash))
			}
		case prev == nil:
			if e.ChainSeq != 1 {
				return brk(1, BreakGap, "the chain starts at %d", e.ChainSeq)
			}
			if e.PrevHash != ZeroHash {
				return brk(1, BreakPrevHash, "the first event's prev_hash is not zero")
			}
		default:
			if e.ChainSeq != prev.ChainSeq+1 {
				return brk(prev.ChainSeq+1, BreakGap, "next event is %d", e.ChainSeq)
			}
			if e.PrevHash != prev.Hash {
				return brk(e.ChainSeq, BreakPrevHash, "prev_hash %s, the previous hash is %s", short(e.PrevHash), short(prev.Hash))
			}
		}
		payload, err := ComputePayloadHash(e)
		if err != nil || hex.EncodeToString(payload[:]) != e.PayloadHash {
			return brk(e.ChainSeq, BreakPayloadHash, "the payload does not hash to %s", short(e.PayloadHash))
		}
		h, err := ComputeHash(e, payload)
		if err != nil || hex.EncodeToString(h[:]) != e.Hash {
			return brk(e.ChainSeq, BreakHash, "the event does not hash to %s", short(e.Hash))
		}
		prev = e
	}
	if from != nil && prev == nil {
		return brk(from.ChainSeq, BreakCheckpoint, "the checkpointed event is missing")
	}
	return nil
}

func short(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

/* ───────────────────────── the log ───────────────────────── */

// Log appends chained events to a sink and signs checkpoints.
type Log struct {
	sink   Sink
	now    func() time.Time
	signer *receipt.Signer

	mu sync.Mutex // serialises appends (and their head reads)
}

// Option configures a Log.
type Option func(*Log)

// WithClock sets the clock (default time.Now).
func WithClock(now func() time.Time) Option { return func(l *Log) { l.now = now } }

// WithSigner sets the checkpoint signing key. Without one, Checkpoint fails.
func WithSigner(s *receipt.Signer) Option { return func(l *Log) { l.signer = s } }

// New returns a log over sink.
func New(sink Sink, opts ...Option) *Log {
	l := &Log{sink: sink, now: time.Now}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Sink returns the log's sink.
func (l *Log) Sink() Sink { return l.sink }

// Append chains e and stores it. ChainKey defaults to ProjectID, then to
// InstallChain; ID and OccurredAt are set when empty; Outcome defaults to
// allowed. OccurredAt is kept in UTC microseconds, the precision it is
// hashed at. Actor and Action are required.
func (l *Log) Append(ctx context.Context, e Event) (Event, error) {
	if e.Actor == "" || e.Action == "" {
		return Event{}, errors.New("audit: an event needs an actor and an action")
	}
	if e.ChainKey == "" {
		e.ChainKey = e.ProjectID
	}
	if e.ChainKey == "" {
		e.ChainKey = InstallChain
	}
	if e.Outcome == "" {
		e.Outcome = OutcomeAllowed
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = l.now()
	}
	e.OccurredAt = e.OccurredAt.UTC().Truncate(time.Microsecond)
	if e.ID == "" {
		e.ID = newID(e.OccurredAt)
	}
	var err error
	if e.Before, err = normalizePayload(e.Before); err != nil {
		return Event{}, fmt.Errorf("audit: before: %w", err)
	}
	if e.After, err = normalizePayload(e.After); err != nil {
		return Event{}, fmt.Errorf("audit: after: %w", err)
	}
	if e.Detail, err = normalizePayload(e.Detail); err != nil {
		return Event{}, fmt.Errorf("audit: detail: %w", err)
	}
	payload, err := ComputePayloadHash(&e)
	if err != nil {
		return Event{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	head, ok, err := l.sink.Head(ctx, e.ChainKey)
	if err != nil {
		return Event{}, err
	}
	e.ChainSeq, e.PrevHash = 1, ZeroHash
	if ok {
		e.ChainSeq, e.PrevHash = head.ChainSeq+1, head.Hash
	}
	e.PayloadHash = hex.EncodeToString(payload[:])
	h, err := ComputeHash(&e, payload)
	if err != nil {
		return Event{}, err
	}
	e.Hash = hex.EncodeToString(h[:])
	if err := l.sink.Append(ctx, e); err != nil {
		return Event{}, err
	}
	return e, nil
}

// LatestCheckpoint returns a chain's newest checkpoint, or nil.
func (l *Log) LatestCheckpoint(ctx context.Context, chainKey string) (*Checkpoint, error) {
	cps, err := l.sink.Checkpoints(ctx, chainKey)
	if err != nil || len(cps) == 0 {
		return nil, err
	}
	return &cps[len(cps)-1], nil
}

// Verify walks a chain from a checkpoint (from nil: from sequence 1) to
// its head. It does not check the checkpoint's signature; see
// VerifyFromLatest.
func (l *Log) Verify(ctx context.Context, chainKey string, from *Checkpoint) error {
	seq := uint64(1)
	if from != nil {
		if from.ChainKey != chainKey {
			return fmt.Errorf("audit: checkpoint of chain %q given for chain %q", from.ChainKey, chainKey)
		}
		seq = from.ChainSeq
	}
	events, err := l.sink.Events(ctx, chainKey, seq)
	if err != nil {
		return err
	}
	if from == nil && len(events) == 0 {
		return nil
	}
	return VerifyChain(events, from)
}

// VerifyFromLatest verifies a chain from its newest checkpoint, whose
// signature must verify with keys; with no checkpoint, from sequence 1.
func (l *Log) VerifyFromLatest(ctx context.Context, chainKey string, keys receipt.KeySet) error {
	cp, err := l.LatestCheckpoint(ctx, chainKey)
	if err != nil {
		return err
	}
	if cp != nil {
		if err := cp.Verify(keys); err != nil {
			return err
		}
	}
	return l.Verify(ctx, chainKey, cp)
}

// Checkpoint verifies a chain from its previous checkpoint to its head and
// signs and stores a checkpoint of the head. It returns nil, nil when the
// chain is empty or its head has not moved since the last checkpoint. A
// chain that does not verify is not checkpointed: the *ChainError is
// returned.
func (l *Log) Checkpoint(ctx context.Context, chainKey string) (*Checkpoint, error) {
	if l.signer == nil {
		return nil, errors.New("audit: no checkpoint signer (WithSigner)")
	}
	prev, err := l.LatestCheckpoint(ctx, chainKey)
	if err != nil {
		return nil, err
	}
	head, ok, err := l.sink.Head(ctx, chainKey)
	if err != nil || !ok {
		return nil, err
	}
	if prev != nil && prev.ChainSeq == head.ChainSeq {
		return nil, nil
	}
	if err := l.Verify(ctx, chainKey, prev); err != nil {
		return nil, err
	}
	cp, err := SignCheckpoint(l.signer, Checkpoint{ChainKey: chainKey, ChainSeq: head.ChainSeq, HeadHash: head.Hash, CreatedAt: l.now()})
	if err != nil {
		return nil, err
	}
	if err := l.sink.AppendCheckpoint(ctx, cp); err != nil {
		return nil, err
	}
	return &cp, nil
}

// CheckpointAll checkpoints every chain whose head moved. It continues past
// a broken chain and returns the checkpoints made and every error, joined.
func (l *Log) CheckpointAll(ctx context.Context) ([]Checkpoint, error) {
	chains, err := l.sink.Chains(ctx)
	if err != nil {
		return nil, err
	}
	var out []Checkpoint
	var errs []error
	for _, c := range chains {
		cp, err := l.Checkpoint(ctx, c)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if cp != nil {
			out = append(out, *cp)
		}
	}
	return out, errors.Join(errs...)
}

// Run checkpoints every chain every period until ctx ends. onErr (may be
// nil) receives each failure, a broken chain included.
func (l *Log) Run(ctx context.Context, every time.Duration, onErr func(error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := l.CheckpointAll(ctx); err != nil && onErr != nil {
				onErr(err)
			}
		}
	}
}

/* ───────────────────────── export ───────────────────────── */

// ExportName is the conventional object name of an export:
// audit-events/<chain key>/<first seq>-<last seq>.jsonl.
func ExportName(chainKey string, first, last uint64) string {
	return fmt.Sprintf("audit-events/%s/%d-%d.jsonl", chainKey, first, last)
}

// Export writes a chain's events with fromSeq <= seq <= toSeq (toSeq 0:
// to the head) as JSON Lines, chain columns included, and returns the
// first and last sequence written (0, 0 when none).
func (l *Log) Export(ctx context.Context, w io.Writer, chainKey string, fromSeq, toSeq uint64) (first, last uint64, err error) {
	events, err := l.sink.Events(ctx, chainKey, fromSeq)
	if err != nil {
		return 0, 0, err
	}
	enc := json.NewEncoder(w)
	for _, e := range events {
		if toSeq != 0 && e.ChainSeq > toSeq {
			break
		}
		if err := enc.Encode(e); err != nil {
			return first, last, err
		}
		if first == 0 {
			first = e.ChainSeq
		}
		last = e.ChainSeq
	}
	return first, last, nil
}

// ReadExport reads events written by Export (numbers kept exact, so they
// hash as they were written).
func ReadExport(r io.Reader) ([]Event, error) {
	var out []Event
	err := scanLines(r, func(raw []byte) error {
		e, err := decodeEvent(raw)
		if err != nil {
			return err
		}
		out = append(out, e)
		return nil
	})
	return out, err
}
