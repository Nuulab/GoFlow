package gatekeeper

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Token errors. Each is wrapped with detail; match with errors.Is.
var (
	ErrTokenInvalid = errors.New("token_invalid")
	ErrTokenExpired = errors.New("token_expired")
	ErrTokenRevoked = errors.New("token_revoked")
)

// TokenPrefix starts every hire token, so secret scanners can find one.
const TokenPrefix = "gfmcp_"

// Audience is the audience every gatekeeper token carries.
const Audience = "goflow-gatekeeper"

// Claims are what a hire token grants.
type Claims struct {
	// ID is the token's id (jti), the handle for revocation.
	ID string `json:"jti"`
	// Hire is the agent the token was minted for.
	Hire    string `json:"hire"`
	Role    string `json:"role,omitempty"`
	Team    string `json:"team,omitempty"`
	Project string `json:"project,omitempty"`
	Run     string `json:"run,omitempty"`
	// Tools is the token's scope: tool selectors (exact or trailing "*").
	// A call outside them is refused before policy is even asked.
	Tools     []string `json:"tools"`
	Audience  string   `json:"aud"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
}

// Subjects are the policy subjects of the token: hire:, role:, team: and
// project: entries for the fields that are set.
func (c Claims) Subjects() []string {
	var s []string
	add := func(k, v string) {
		if v != "" {
			s = append(s, k+":"+v)
		}
	}
	add("hire", c.Hire)
	add("role", c.Role)
	add("team", c.Team)
	add("project", c.Project)
	return s
}

// Revocations records revoked tokens and hires. Tokens uses a memory one
// by default; supply your own (backed by a database) to share revocation
// between gatekeeper replicas.
type Revocations interface {
	IsRevoked(c Claims) bool
}

// MemoryRevocations is an in-memory Revocations.
type MemoryRevocations struct {
	mu     sync.RWMutex
	tokens map[string]bool
	hires  map[string]int64 // hire → revoked at (unix seconds)
}

// RevokeToken revokes one token.
func (m *MemoryRevocations) RevokeToken(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokens == nil {
		m.tokens = map[string]bool{}
	}
	m.tokens[id] = true
}

// RevokeHire revokes every token of a hire issued at or before at (firing
// an agent).
func (m *MemoryRevocations) RevokeHire(hire string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hires == nil {
		m.hires = map[string]int64{}
	}
	m.hires[hire] = at.Unix()
}

func (m *MemoryRevocations) IsRevoked(c Claims) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.tokens[c.ID] {
		return true
	}
	at, ok := m.hires[c.Hire]
	return ok && c.IssuedAt <= at
}

// Tokens mints and verifies hire tokens: HMAC-SHA256 signed, scoped to
// tools, with a TTL, revocable. A token is
// "gfmcp_" + base64url(claims JSON) + "." + base64url(mac).
type Tokens struct {
	key []byte
	rev Revocations
	now func() time.Time
}

// TokenOption configures NewTokens.
type TokenOption func(*Tokens)

// WithRevocations replaces the in-memory revocation list.
func WithRevocations(r Revocations) TokenOption { return func(t *Tokens) { t.rev = r } }

// WithTokenClock sets the clock (default time.Now).
func WithTokenClock(now func() time.Time) TokenOption { return func(t *Tokens) { t.now = now } }

// NewTokens returns a token authority over a master key of at least 32
// bytes; the signing key is derived from it under its own label, so the
// same master can also feed the permit key.
func NewTokens(master []byte, opts ...TokenOption) (*Tokens, error) {
	if len(master) < 32 {
		return nil, errors.New("gatekeeper: the token key must be at least 32 bytes")
	}
	t := &Tokens{key: deriveKey(master, "goflow-mcp-token-v1"), rev: &MemoryRevocations{}, now: time.Now}
	for _, o := range opts {
		o(t)
	}
	return t, nil
}

// Revocations returns the revocation list in use.
func (t *Tokens) Revocations() Revocations { return t.rev }

// Revoke revokes one token when the list is a *MemoryRevocations.
func (t *Tokens) Revoke(id string) {
	if m, ok := t.rev.(*MemoryRevocations); ok {
		m.RevokeToken(id)
	}
}

// RevokeHire revokes every token issued so far to a hire when the list is
// a *MemoryRevocations.
func (t *Tokens) RevokeHire(hire string) {
	if m, ok := t.rev.(*MemoryRevocations); ok {
		m.RevokeHire(hire, t.now())
	}
}

// Issue mints a token for c, valid for ttl. ID, Audience, IssuedAt and
// ExpiresAt are set. A hire is required.
func (t *Tokens) Issue(c Claims, ttl time.Duration) (string, Claims, error) {
	if c.Hire == "" {
		return "", Claims{}, errors.New("gatekeeper: a token needs a hire")
	}
	if ttl <= 0 {
		return "", Claims{}, errors.New("gatekeeper: a token needs a positive TTL")
	}
	now := t.now()
	c.ID = randomID()
	c.Audience = Audience
	c.IssuedAt = now.Unix()
	c.ExpiresAt = now.Add(ttl).Unix()
	payload, err := json.Marshal(c)
	if err != nil {
		return "", Claims{}, err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return TokenPrefix + body + "." + base64.RawURLEncoding.EncodeToString(mac(t.key, body)), c, nil
}

// Verify checks a token's MAC, audience, expiry and revocation, and
// returns its claims.
func (t *Tokens) Verify(token string) (Claims, error) {
	rest, ok := strings.CutPrefix(token, TokenPrefix)
	body, sig, ok2 := strings.Cut(rest, ".")
	if !ok || !ok2 {
		return Claims{}, fmt.Errorf("%w: not a gatekeeper token", ErrTokenInvalid)
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac(t.key, body)) {
		return Claims{}, fmt.Errorf("%w: bad signature", ErrTokenInvalid)
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: bad encoding", ErrTokenInvalid)
	}
	var c Claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return Claims{}, fmt.Errorf("%w: %v", ErrTokenInvalid, err)
	}
	if c.Audience != Audience || c.Hire == "" || c.ID == "" {
		return Claims{}, fmt.Errorf("%w: wrong audience or no hire", ErrTokenInvalid)
	}
	if now := t.now().Unix(); now >= c.ExpiresAt {
		return Claims{}, fmt.Errorf("%w: expired %ds ago", ErrTokenExpired, now-c.ExpiresAt)
	}
	if t.rev != nil && t.rev.IsRevoked(c) {
		return Claims{}, fmt.Errorf("%w: %s", ErrTokenRevoked, c.ID)
	}
	return c, nil
}

func mac(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

// deriveKey derives a purpose key from a master: HMAC-SHA256(master, label).
func deriveKey(master []byte, label string) []byte { return mac(master, label) }

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
