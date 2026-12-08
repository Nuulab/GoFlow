package modelgw

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// TokenPrefix starts every run token, so secret scanners can find one.
const TokenPrefix = "gfrt_"

// ScopeModel is the scope a run token needs to call a model.
const ScopeModel = "model"

// DefaultAudience is the audience the gateway accepts.
const DefaultAudience = "goflow-modelgw"

// MaxTokenTTL is the longest a run token may live (four hours, no renewal).
const MaxTokenTTL = 4 * time.Hour

// RunClaims are what a run token allows: one job's routes, budget chain and
// limits, for one team and project, until it expires or is revoked.
type RunClaims struct {
	ID        string   `json:"jti"`
	Issuer    string   `json:"iss,omitempty"`
	Audience  string   `json:"aud"`
	Subject   string   `json:"sub,omitempty"` // the hire key
	IssuedAt  int64    `json:"iat"`
	NotBefore int64    `json:"nbf"`
	ExpiresAt int64    `json:"exp"`
	Scope     []string `json:"scope"`

	Team    string `json:"team"`
	Project string `json:"project,omitempty"`
	Mission string `json:"mission,omitempty"`
	Run     string `json:"run,omitempty"`
	Job     string `json:"job,omitempty"`
	JobKind string `json:"job_kind,omitempty"`
	Hire    string `json:"hire,omitempty"`
	Role    string `json:"role,omitempty"`

	// Routes the job may call (the request's model must be one of them).
	Routes []string `json:"routes"`
	// BudgetChain is charged on every call, innermost first (job, hire,
	// mission, project period, team day). Every budget must have room.
	BudgetChain []string `json:"budget_chain,omitempty"`
	// MaxOutputTokens caps max_tokens / max_output_tokens (0: no cap).
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`
	// Priority is the queue class: 0 (gates, fixes), 1 (builds), 2 (background).
	Priority int `json:"priority"`
}

// HasScope reports whether the claims carry a scope.
func (c *RunClaims) HasScope(s string) bool {
	for _, v := range c.Scope {
		if v == s {
			return true
		}
	}
	return false
}

// AllowsRoute reports whether a route id is one of the claims' routes.
func (c *RunClaims) AllowsRoute(id string) bool {
	for _, r := range c.Routes {
		if r == id {
			return true
		}
	}
	return false
}

// TokenError is a refused credential. Code is the problem code.
type TokenError struct {
	Code   string
	Status int
	Msg    string
}

func (e *TokenError) Error() string { return e.Code + ": " + e.Msg }

func tokenErr(code string, status int, format string, a ...any) *TokenError {
	return &TokenError{Code: code, Status: status, Msg: fmt.Sprintf(format, a...)}
}

// TokenSigner mints and verifies HMAC-SHA256 run tokens:
//
//	gfrt_<kid>.<base64url(claims JSON)>.<base64url(HMAC-SHA256)>
//
// The MAC covers "gfrt_v1.<kid>.<payload>". Keep previous keys with
// AddKey(kid, key, false) during a rotation so tokens already minted still
// verify. The signing key must be at least 32 bytes.
type TokenSigner struct {
	mu       sync.RWMutex
	keys     map[string][]byte
	current  string
	Audience string
	Issuer   string
	// Leeway tolerates clock skew on nbf and exp (default 30 s).
	Leeway time.Duration
	Now    func() time.Time
}

// NewTokenSigner returns a signer whose current key is kid.
func NewTokenSigner(kid string, key []byte) (*TokenSigner, error) {
	s := &TokenSigner{keys: map[string][]byte{}, Audience: DefaultAudience, Leeway: 30 * time.Second, Now: time.Now}
	if err := s.AddKey(kid, key, true); err != nil {
		return nil, err
	}
	return s, nil
}

// AddKey adds a verification key; current makes it the signing key.
func (s *TokenSigner) AddKey(kid string, key []byte, current bool) error {
	if len(key) < 32 {
		return errors.New("modelgw: a run-token key must be at least 32 bytes")
	}
	if kid == "" || strings.ContainsAny(kid, "._") {
		return errors.New("modelgw: key id must be non-empty and contain no '.' or '_'")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[kid] = append([]byte(nil), key...)
	if current {
		s.current = kid
	}
	return nil
}

func (s *TokenSigner) mac(kid, payload string) []byte {
	m := hmac.New(sha256.New, s.keys[kid])
	m.Write([]byte("gfrt_v1." + kid + "." + payload))
	return m.Sum(nil)
}

// Mint signs claims valid for ttl (capped at MaxTokenTTL). It fills ID (a
// random id when empty), IssuedAt, NotBefore, ExpiresAt, Audience, Issuer
// and, when empty, Scope = [model]; it returns the token and final claims.
func (s *TokenSigner) Mint(c RunClaims, ttl time.Duration) (string, RunClaims, error) {
	if ttl <= 0 || ttl > MaxTokenTTL {
		ttl = MaxTokenTTL
	}
	if c.Team == "" {
		return "", c, errors.New("modelgw: run token needs a team")
	}
	if len(c.Routes) == 0 {
		return "", c, errors.New("modelgw: run token needs at least one route")
	}
	if c.Priority < 0 || c.Priority > 2 {
		return "", c, errors.New("modelgw: priority must be 0, 1 or 2")
	}
	now := s.Now()
	if c.ID == "" {
		c.ID = randomID(16)
	}
	c.IssuedAt, c.NotBefore, c.ExpiresAt = now.Unix(), now.Unix(), now.Add(ttl).Unix()
	c.Audience = s.Audience
	if c.Issuer == "" {
		c.Issuer = s.Issuer
	}
	if len(c.Scope) == 0 {
		c.Scope = []string{ScopeModel}
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", c, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := base64.RawURLEncoding.EncodeToString(s.mac(s.current, payload))
	return TokenPrefix + s.current + "." + payload + "." + sig, c, nil
}

// Verify checks a token's MAC, audience and times. Revocation is checked by
// the caller (Server) against its Revoker.
func (s *TokenSigner) Verify(token string) (*RunClaims, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "not a run token")
	}
	parts := strings.Split(strings.TrimPrefix(token, TokenPrefix), ".")
	if len(parts) != 3 {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "malformed run token")
	}
	kid, payload, sig := parts[0], parts[1], parts[2]
	s.mu.RLock()
	_, known := s.keys[kid]
	var want []byte
	if known {
		want = s.mac(kid, payload)
	}
	s.mu.RUnlock()
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if !known || err != nil || !hmac.Equal(got, want) {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "run token signature is not valid")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "malformed run token payload")
	}
	var c RunClaims
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "malformed run token claims")
	}
	if c.Audience != s.Audience {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "run token is for another audience")
	}
	if s.Issuer != "" && c.Issuer != s.Issuer {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "run token is from another issuer")
	}
	now := s.Now()
	if now.Add(s.Leeway).Unix() < c.NotBefore || now.Add(-s.Leeway).Unix() >= c.ExpiresAt {
		return nil, tokenErr("run_token_expired", http.StatusUnauthorized, "run token is expired or not yet valid")
	}
	if c.ExpiresAt-c.IssuedAt > int64(MaxTokenTTL/time.Second) {
		return nil, tokenErr("run_token_invalid", http.StatusUnauthorized, "run token lifetime is over the maximum")
	}
	return &c, nil
}

// Revoker answers whether a token id is revoked.
type Revoker interface {
	Revoked(jti string) bool
}

// MemoryRevocations is an in-memory revocation list. Entries are dropped
// after the token would have expired anyway.
type MemoryRevocations struct {
	mu      sync.Mutex
	revoked map[string]time.Time // jti → when the entry may be forgotten
	now     func() time.Time
}

// NewMemoryRevocations returns an empty list.
func NewMemoryRevocations() *MemoryRevocations {
	return &MemoryRevocations{revoked: map[string]time.Time{}, now: time.Now}
}

// Revoke revokes a token id (forgotten after MaxTokenTTL).
func (m *MemoryRevocations) Revoke(jti string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.revoked[jti] = now.Add(MaxTokenTTL + time.Minute)
	for k, until := range m.revoked {
		if now.After(until) {
			delete(m.revoked, k)
		}
	}
}

// Revoked implements Revoker.
func (m *MemoryRevocations) Revoked(jti string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.revoked[jti]
	return ok
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// personalTokenPrefixes are personal access tokens: a person's own API
// credential, never model access.
var personalTokenPrefixes = []string{"gfp_", "gf_pat_", "goflow_pat_", "ghp_", "github_pat_"}

// providerKeyPrefixes look like real provider keys; a client that sends one
// is misconfigured, and the gateway refuses rather than forwards it.
var providerKeyPrefixes = []string{"sk-ant-", "sk-proj-", "sk-or-", "sk-", "AIza", "xai-", "gsk_"}

func isPersonalToken(t string) bool {
	for _, p := range personalTokenPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func looksLikeProviderKey(t string) bool {
	for _, p := range providerKeyPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}
