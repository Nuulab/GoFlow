// Package audit is an append-only, hash-chained audit log with signed
// checkpoints.
//
// It provides the audit_event hash chain and audit_checkpoint:
//
//   - every Event belongs to a chain (ChainKey: a project id, or
//     "install") and carries ChainSeq (from 1, no gaps), PrevHash (the
//     previous event's Hash; 32 zero bytes for the first), PayloadHash and
//     Hash, computed as ComputeHash documents, so an edited, deleted or
//     reordered event is detectable afterwards;
//   - Log.Checkpoint verifies a chain from its previous checkpoint and signs
//     its head (Ed25519, domain tag CheckpointDomainTag); Log.Run does it on
//     a period;
//   - VerifyChain (pure) and Log.Verify walk a chain from a checkpoint and
//     report the first break with its kind: gap, prev_hash_mismatch,
//     payload_hash_mismatch, hash_mismatch or checkpoint_mismatch;
//   - sinks: MemorySink and FileSink (JSON Lines), and Export/ReadExport for
//     the write-once copy an outside verifier (the sentinel) reads.
//
// Payloads (Before, After, Detail) are hashed as canonical JSON (the receipt
// package's rules: sorted keys, no whitespace, integers only).
package audit

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/nuulab/goflow/pkg/factory/receipt"
)

// InstallChain is the chain key of events that belong to no project.
const InstallChain = "install"

// Outcome is what happened to the recorded action.
type Outcome string

const (
	OutcomeAllowed Outcome = "allowed"
	OutcomeRefused Outcome = "refused"
	OutcomeShadow  Outcome = "shadow" // what an automated action in shadow mode would have done
)

// Event is one audit row.
type Event struct {
	ID         string    `json:"id"`
	OccurredAt time.Time `json:"occurred_at"`
	// ActorKind is person, agent, runner, service, gateway or system.
	ActorKind string `json:"actor_kind,omitempty"`
	// Actor is the actor string, e.g. "person:<id>", "system:mcp-gatekeeper".
	Actor string `json:"actor"`
	// Action is "<entity>.<verb>", e.g. "mcp.tool_call".
	Action     string         `json:"action"`
	Outcome    Outcome        `json:"outcome"`
	Target     string         `json:"target,omitempty"`
	EntityType string         `json:"entity_type,omitempty"`
	EntityID   string         `json:"entity_id,omitempty"`
	ProjectID  string         `json:"project_id,omitempty"`
	Before     map[string]any `json:"before,omitempty"`
	After      map[string]any `json:"after,omitempty"`
	Detail     map[string]any `json:"detail,omitempty"`
	// RulesHash is the policy effective hash when a rule decided the action.
	RulesHash string `json:"rules_hash,omitempty"`
	// RequestID and TraceID are outside the hash.
	RequestID string `json:"request_id,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`

	// The chain columns, set by Log.Append.
	ChainKey    string `json:"chain_key"`
	ChainSeq    uint64 `json:"chain_seq"`
	PrevHash    string `json:"prev_hash"`
	PayloadHash string `json:"payload_hash"`
	Hash        string `json:"hash"`
}

// ZeroHash is the PrevHash of a chain's first event (32 zero bytes, hex).
var ZeroHash = hex.EncodeToString(make([]byte, 32))

// ComputePayloadHash returns the SHA-256 of the canonical JSON of
// {"before", "after", "detail"}.
func ComputePayloadHash(e *Event) ([32]byte, error) {
	canon, err := receipt.CanonicalJSON(map[string]any{"before": e.Before, "after": e.After, "detail": e.Detail})
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(canon), nil
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ComputeHash returns the SHA-256 over, in this order and each followed by
// one 0x00 byte: chain_key (UTF-8), chain_seq (8 bytes big-endian),
// prev_hash (32 bytes), occurred_at (microseconds since the Unix epoch, 8
// bytes big-endian), actor, action, outcome, entity_type (empty when none),
// entity_id (the 16 bytes of a UUID, the UTF-8 of any other id, nothing when
// none), rules_hash (0x01 and its UTF-8 when present, nothing when not),
// and payload (32 bytes). Fixed widths and separators mean no two events
// hash the same by moving bytes between fields. RequestID and TraceID are
// outside the hash.
func ComputeHash(e *Event, payload [32]byte) ([32]byte, error) {
	prev, err := hex.DecodeString(e.PrevHash)
	if err != nil || len(prev) != 32 {
		return [32]byte{}, fmt.Errorf("audit: prev_hash %q is not 32 bytes of hex", e.PrevHash)
	}
	var b bytes.Buffer
	field := func(p []byte) { b.Write(p); b.WriteByte(0) }
	u64 := func(v uint64) []byte { var x [8]byte; binary.BigEndian.PutUint64(x[:], v); return x[:] }
	field([]byte(e.ChainKey))
	field(u64(e.ChainSeq))
	field(prev)
	field(u64(uint64(e.OccurredAt.UnixMicro())))
	field([]byte(e.Actor))
	field([]byte(e.Action))
	field([]byte(e.Outcome))
	field([]byte(e.EntityType))
	switch {
	case e.EntityID == "":
		field(nil)
	case uuidPattern.MatchString(e.EntityID):
		raw, _ := hex.DecodeString(stripDashes(e.EntityID))
		field(raw)
	default:
		field([]byte(e.EntityID))
	}
	if e.RulesHash != "" {
		field(append([]byte{0x01}, e.RulesHash...))
	} else {
		field(nil)
	}
	field(payload[:])
	return sha256.Sum256(b.Bytes()), nil
}

func stripDashes(s string) string {
	out := make([]byte, 0, 32)
	for i := 0; i < len(s); i++ {
		if s[i] != '-' {
			out = append(out, s[i])
		}
	}
	return string(out)
}

// normalizePayload deep-copies a payload through canonical JSON (refusing
// floats) so later changes to the caller's maps cannot change a stored
// event, and so a stored event hashes the same after a JSON round trip.
func normalizePayload(m map[string]any) (map[string]any, error) {
	if m == nil {
		return nil, nil
	}
	canon, err := receipt.CanonicalJSON(m)
	if err != nil {
		return nil, err
	}
	return decodeMap(canon)
}

func decodeMap(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// decodeEvent reads one event with numbers kept exact.
func decodeEvent(raw []byte) (Event, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var e Event
	err := dec.Decode(&e)
	return e, err
}

// newID returns a UUIDv7.
func newID(now time.Time) string {
	var u [16]byte
	_, _ = rand.Read(u[:])
	ms := uint64(now.UnixMilli())
	u[0], u[1], u[2], u[3], u[4], u[5] = byte(ms>>40), byte(ms>>32), byte(ms>>24), byte(ms>>16), byte(ms>>8), byte(ms)
	u[6] = u[6]&0x0f | 0x70
	u[8] = u[8]&0x3f | 0x80
	h := hex.EncodeToString(u[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
