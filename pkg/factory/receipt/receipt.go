// Package receipt signs and verifies QA receipts: the statement that one
// exact head commit passed, or did not pass, a quality gate.
//
// It is a pure library with
//
//   - CanonicalJSON: keys sorted by UTF-8 bytes, no whitespace, integers
//     only (a float is refused), so a statement hashes the same everywhere;
//   - Statement, signed behind a domain tag (DefaultDomainTag,
//     "goflow-qa-receipt-v1\n", configurable) with Ed25519;
//   - Verifier, with a fixed verification order: version, scope,
//     id format, key id recomputed, trusted key, issue time within the
//     skew, signature, staleness. Each failure is its own *Error code;
//   - key files (PKCS#8 PEM, mode 0600) and key ids (the first 16 hex
//     characters of the SHA-256 of the public key).
//
// SignDetached and VerifyDetached sign any canonical-JSON value under any
// domain tag, for statements of your own shape (audit checkpoints use them).
//
// The package does no I/O beyond the key file helpers and needs nothing
// else from GoFlow.
package receipt

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"time"
)

// DefaultDomainTag prefixes the canonical JSON of a statement in the signed
// bytes, so a receipt signature can never be replayed as another kind of
// signature made with the same key.
const DefaultDomainTag = "goflow-qa-receipt-v1\n"

// SchemaVersion is the statement version Sign writes and Verify accepts by
// default.
const SchemaVersion = "1.0"

// DefaultSkew is how far in the future an issue time may be.
const DefaultSkew = 60 * time.Second

// Scope is what a receipt judges.
type Scope string

const (
	ScopeCheckpoint  Scope = "checkpoint"
	ScopeMission     Scope = "mission"
	ScopePullRequest Scope = "pull_request"
)

// Verdict is a receipt's overall result.
type Verdict string

const (
	VerdictPass        Verdict = "pass"
	VerdictFail        Verdict = "fail"
	VerdictError       Verdict = "error"
	VerdictNotTestable Verdict = "not_testable"
)

// Stage is one stage of the gate as the receipt records it. Results and
// evidence are carried by hash, never by body.
type Stage struct {
	Name         string `json:"stage"`
	Mode         string `json:"mode,omitempty"` // enforce or report
	Required     bool   `json:"required"`
	Result       string `json:"result"` // pass, fail, error, skipped, not_required
	InputDigest  string `json:"input_digest,omitempty"`
	ResultSHA256 string `json:"result_sha256,omitempty"`
	SignerKeyID  string `json:"signer_key_id,omitempty"`
}

// Statement is the signed body of a receipt.
type Statement struct {
	SchemaVersion string `json:"schema_version"`
	ReceiptID     string `json:"receipt_id"` // a UUID
	Scope         Scope  `json:"scope"`
	ProjectKey    string `json:"project_key"`
	Repository    string `json:"repository,omitempty"`
	// Subject fields: checkpoint scope needs MissionKey and CheckpointKey,
	// mission scope MissionKey only, pull_request scope PullRequestNumber only.
	MissionKey        string `json:"mission_key,omitempty"`
	CheckpointKey     string `json:"checkpoint_key,omitempty"`
	PullRequestNumber int64  `json:"pull_request_number,omitempty"`
	Attempt           int64  `json:"attempt,omitempty"`
	BaseSHA           string `json:"base_sha,omitempty"`
	HeadSHA           string `json:"head_sha"` // the exact commit judged
	TreeSHA           string `json:"tree_sha,omitempty"`
	Tier              string `json:"tier,omitempty"`
	// RulesHash is the policy package's effective hash of the rules in force.
	RulesHash string  `json:"rules_hash,omitempty"`
	Stages    []Stage `json:"stages,omitempty"`
	Verdict   Verdict `json:"verdict"`
	KeyID     string  `json:"key_id"`
	// IssuedAt is signed in whole seconds, UTC.
	IssuedAt time.Time `json:"issued_at"`
	// Extra carries fields of your own; integers and strings only.
	Extra map[string]any `json:"extra,omitempty"`
}

// Receipt is a statement and its signature.
type Receipt struct {
	Statement Statement `json:"statement"`
	// Signature is the base64 (standard) Ed25519 signature over the domain
	// tag and the statement's canonical JSON.
	Signature string `json:"signature"`
}

/* ───────────────────────── signing ───────────────────────── */

// Signer signs statements with one Ed25519 key.
type Signer struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
	id   string
	tag  string
	now  func() time.Time
}

// SignerOption configures NewSigner.
type SignerOption func(*Signer)

// WithDomainTag replaces DefaultDomainTag.
func WithDomainTag(tag string) SignerOption { return func(s *Signer) { s.tag = tag } }

// WithClock sets the clock used for a statement with no IssuedAt.
func WithClock(now func() time.Time) SignerOption { return func(s *Signer) { s.now = now } }

// NewSigner wraps a private key.
func NewSigner(priv ed25519.PrivateKey, opts ...SignerOption) *Signer {
	pub := priv.Public().(ed25519.PublicKey)
	s := &Signer{priv: priv, pub: pub, id: KeyID(pub), tag: DefaultDomainTag, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// KeyID returns the signer's key id.
func (s *Signer) KeyID() string { return s.id }

// PublicKey returns the public half of the key.
func (s *Signer) PublicKey() ed25519.PublicKey { return s.pub }

// DomainTag returns the tag the signer signs under.
func (s *Signer) DomainTag() string { return s.tag }

// Sign stamps st with the signer's key id, the schema version (when empty)
// and the issue time (now, when zero; always truncated to whole seconds,
// UTC), and signs it.
func (s *Signer) Sign(st Statement) (*Receipt, error) {
	if st.SchemaVersion == "" {
		st.SchemaVersion = SchemaVersion
	}
	if st.IssuedAt.IsZero() {
		st.IssuedAt = s.now()
	}
	st.IssuedAt = st.IssuedAt.UTC().Truncate(time.Second)
	st.KeyID = s.id
	sig, err := SignDetached(s.priv, s.tag, st)
	if err != nil {
		return nil, err
	}
	return &Receipt{Statement: st, Signature: sig}, nil
}

// SignValue signs any value under the given domain tag with this key (see
// SignDetached).
func (s *Signer) SignValue(domainTag string, v any) (string, error) {
	return SignDetached(s.priv, domainTag, v)
}

// SignDetached signs domainTag + CanonicalJSON(v) and returns the base64
// signature.
func SignDetached(priv ed25519.PrivateKey, domainTag string, v any) (string, error) {
	msg, err := StatementBytes(domainTag, v)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg)), nil
}

// VerifyDetached checks a SignDetached signature. It returns ErrSignature
// for a signature that is not well formed or does not match, and
// ErrMalformed or ErrFloat when v cannot be encoded.
func VerifyDetached(pub ed25519.PublicKey, domainTag string, v any, sig string) error {
	raw, err := base64.StdEncoding.DecodeString(sig)
	if err != nil || len(raw) != ed25519.SignatureSize {
		return newError(CodeSignature, "not a base64 Ed25519 signature")
	}
	if len(pub) != ed25519.PublicKeySize {
		return newError(CodeUntrustedKey, "not an Ed25519 public key")
	}
	msg, err := StatementBytes(domainTag, v)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, msg, raw) {
		return newError(CodeSignature, "the signature does not match the statement")
	}
	return nil
}

/* ───────────────────────── verification ───────────────────────── */

// Verifier checks receipts. The zero value is not usable: Keys must hold at
// least one trusted key.
type Verifier struct {
	// Keys are the trusted public keys (active and retired); a key id not
	// in the set is never accepted.
	Keys KeySet
	// DomainTag defaults to DefaultDomainTag.
	DomainTag string
	// Versions accepted; default {SchemaVersion}.
	Versions []string
	// Skew is how far in the future IssuedAt may be; default DefaultSkew.
	Skew time.Duration
	// MaxAge, when set, makes a receipt older than this stale.
	MaxAge time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
}

var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	shaPattern   = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	hash64       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	knownScopes  = []Scope{ScopeCheckpoint, ScopeMission, ScopePullRequest}
	knownVerdict = []Verdict{VerdictPass, VerdictFail, VerdictError, VerdictNotTestable}
)

// Verify checks r in the fixed order and returns the first failure:
//
//  1. version: schema_version is accepted (ErrVersion);
//  2. scope: the scope is known and its subject fields are exactly the
//     ones it needs (ErrScope);
//  3. id format: receipt_id is a UUID, the SHAs are hex, rules_hash is a
//     SHA-256, the verdict is known (ErrIDFormat);
//  4. key id: well formed, and recomputed from the trusted key it names
//     (ErrKeyID);
//  5. trusted key: the key id is in Keys (ErrUntrustedKey);
//  6. issue time: present and not after now + Skew (ErrIssuedAt);
//  7. signature over the domain tag and canonical JSON (ErrSignature);
//  8. staleness: currentHead, when given, is the statement's head, and the
//     receipt is younger than MaxAge, when set (ErrStale).
func (v *Verifier) Verify(r *Receipt, currentHead string) error {
	if r == nil {
		return newError(CodeMalformed, "no receipt")
	}
	st := &r.Statement
	versions := v.Versions
	if len(versions) == 0 {
		versions = []string{SchemaVersion}
	}
	if !slices.Contains(versions, st.SchemaVersion) {
		return newError(CodeVersion, fmt.Sprintf("schema_version %q", st.SchemaVersion))
	}
	if err := checkScope(st); err != nil {
		return err
	}
	if err := checkIDs(st); err != nil {
		return err
	}
	if !keyIDPattern.MatchString(st.KeyID) {
		return newError(CodeKeyID, fmt.Sprintf("key_id %q is not 16 hex characters", st.KeyID))
	}
	pub, trusted := v.Keys[st.KeyID]
	if trusted && KeyID(pub) != st.KeyID {
		return newError(CodeKeyID, fmt.Sprintf("key_id %s is not the id of the key it names", st.KeyID))
	}
	if !trusted {
		return newError(CodeUntrustedKey, st.KeyID)
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	skew := v.Skew
	if skew <= 0 {
		skew = DefaultSkew
	}
	t := now()
	if st.IssuedAt.IsZero() {
		return newError(CodeIssuedAt, "no issued_at")
	}
	if st.IssuedAt.After(t.Add(skew)) {
		return newError(CodeIssuedAt, fmt.Sprintf("issued_at %s is more than %s in the future", st.IssuedAt.UTC().Format(time.RFC3339), skew))
	}
	tag := v.DomainTag
	if tag == "" {
		tag = DefaultDomainTag
	}
	if err := VerifyDetached(pub, tag, st, r.Signature); err != nil {
		return err
	}
	if currentHead != "" && currentHead != st.HeadSHA {
		return newError(CodeStale, fmt.Sprintf("the receipt is for %s, the head is %s", short(st.HeadSHA), short(currentHead)))
	}
	if v.MaxAge > 0 && t.Sub(st.IssuedAt) > v.MaxAge {
		return newError(CodeStale, fmt.Sprintf("issued %s ago, older than %s", t.Sub(st.IssuedAt).Truncate(time.Second), v.MaxAge))
	}
	return nil
}

func checkScope(st *Statement) error {
	if !slices.Contains(knownScopes, st.Scope) {
		return newError(CodeScope, fmt.Sprintf("scope %q", st.Scope))
	}
	m, c, pr := st.MissionKey != "", st.CheckpointKey != "", st.PullRequestNumber != 0
	var ok bool
	switch st.Scope {
	case ScopeCheckpoint:
		ok = m && c && !pr
	case ScopeMission:
		ok = m && !c && !pr
	case ScopePullRequest:
		ok = !m && !c && st.PullRequestNumber > 0
	}
	if !ok {
		return newError(CodeScope, fmt.Sprintf("scope %s with mission_key=%q checkpoint_key=%q pull_request_number=%d", st.Scope, st.MissionKey, st.CheckpointKey, st.PullRequestNumber))
	}
	return nil
}

func checkIDs(st *Statement) error {
	switch {
	case !uuidPattern.MatchString(st.ReceiptID):
		return newError(CodeIDFormat, fmt.Sprintf("receipt_id %q is not a lowercase UUID", st.ReceiptID))
	case st.ProjectKey == "":
		return newError(CodeIDFormat, "no project_key")
	case !shaPattern.MatchString(st.HeadSHA):
		return newError(CodeIDFormat, fmt.Sprintf("head_sha %q", st.HeadSHA))
	case st.BaseSHA != "" && !shaPattern.MatchString(st.BaseSHA):
		return newError(CodeIDFormat, fmt.Sprintf("base_sha %q", st.BaseSHA))
	case st.TreeSHA != "" && !shaPattern.MatchString(st.TreeSHA):
		return newError(CodeIDFormat, fmt.Sprintf("tree_sha %q", st.TreeSHA))
	case st.RulesHash != "" && !hash64.MatchString(st.RulesHash):
		return newError(CodeIDFormat, fmt.Sprintf("rules_hash %q", st.RulesHash))
	case !slices.Contains(knownVerdict, st.Verdict):
		return newError(CodeIDFormat, fmt.Sprintf("verdict %q", st.Verdict))
	case st.Attempt < 0:
		return newError(CodeIDFormat, "negative attempt")
	}
	return nil
}

func short(sha string) string {
	if sha == "" {
		return "(none)"
	}
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
