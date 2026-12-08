// Package identity signs people in to GoFlow Factory and resolves every
// caller of the factory API: a person with a session cookie, a person's
// personal access token, or a service account's token.
//
// It provides:
//
//   - OIDC sign-in with PKCE (S256), a nonce and a single-use, server-side
//     login state valid 10 minutes, so the callback is authenticated by that
//     state and not by a cookie; return_to must be a local path.
//   - A signed session cookie (HMAC-SHA256), httpOnly, Secure,
//     SameSite=Strict, named __Host-goflow_session, 12 hours idle and 7 days
//     absolute; revocable one by one or for a person everywhere.
//   - CSRF: a cookie-authenticated write must come from the public origin.
//   - Personal access tokens: gfp_ + 32 random bytes in base62, shown once,
//     stored only as a peppered SHA-256 (HMAC-SHA256 under a server pepper),
//     scoped, 30 days by default and 90 at most, at most five live per person,
//     revoked by the person, an admin or when the person is disabled. They
//     are accepted as Bearer tokens on the factory API and refused for model
//     access (ModelAccess).
//   - Service accounts with named actions and their own tokens (gfs_), which
//     act as system:service:<name> and never as a person.
//
// Storage is the Store interface; MemoryStore is included. The package does
// not depend on the factory root.
package identity

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Kind is how a caller authenticated.
type Kind string

const (
	KindSession Kind = "session" // a person, signed in with OIDC
	KindPAT     Kind = "pat"     // a person, on a personal access token
	KindService Kind = "service" // a service account
)

// Person is what the factory knows about a signed-in person.
type Person struct {
	ID      string   `json:"id"`
	Email   string   `json:"email"`
	Name    string   `json:"name,omitempty"`
	Subject string   `json:"subject,omitempty"` // the OIDC sub
	Roles   []string `json:"roles,omitempty"`
}

// Principal is the resolved caller of one request.
type Principal struct {
	Kind     Kind     `json:"kind"`
	PersonID string   `json:"person_id,omitempty"`
	Email    string   `json:"email,omitempty"`
	Name     string   `json:"name,omitempty"`
	Roles    []string `json:"roles,omitempty"`
	// ServiceAccount is the account name for KindService.
	ServiceAccount string `json:"service_account,omitempty"`
	TokenID        string `json:"token_id,omitempty"`
	TokenPrefix    string `json:"token_prefix,omitempty"`
	// Scopes limit token callers; a session has every scope.
	Scopes    []string `json:"scopes,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
}

// Actor is the audit actor: "person:<id>" for a person (with a session or a
// token: a call on a personal access token is the person's) and
// "system:service:<name>" for a service account.
func (p *Principal) Actor() string {
	if p.Kind == KindService {
		return "system:service:" + p.ServiceAccount
	}
	return "person:" + p.PersonID
}

// Via is the audit detail of a token call ("access_token:<prefix>"), or "".
func (p *Principal) Via() string {
	if p.TokenPrefix == "" {
		return ""
	}
	return "access_token:" + p.TokenPrefix
}

// IsPerson reports whether the caller acts as a person.
func (p *Principal) IsPerson() bool { return p.Kind == KindSession || p.Kind == KindPAT }

// HasScope reports whether the caller may use scope. A session may use every
// scope; a token only its own.
func (p *Principal) HasScope(scope string) bool {
	if p.Kind == KindSession {
		return true
	}
	return slices.Contains(p.Scopes, scope)
}

type ctxKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the request's caller, if any.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(*Principal)
	return p, ok && p != nil
}

// Errors.
var (
	ErrNotProvisioned = errors.New("identity: your account is not set up in the factory")
	ErrDomain         = errors.New("identity: email domain not allowed")
	ErrBadState       = errors.New("identity: unknown, expired or used login state")
	ErrTokenLimit     = errors.New("identity: token limit reached")
	ErrInvalidToken   = errors.New("identity: invalid, expired or revoked token")
	ErrNotFound       = errors.New("identity: not found")
	ErrInvalid        = errors.New("identity: invalid request")
)

// Claims are the ID token claims the factory reads.
type Claims struct {
	Issuer        string         `json:"iss"`
	Subject       string         `json:"sub"`
	Email         string         `json:"email"`
	EmailVerified *bool          `json:"email_verified,omitempty"`
	Name          string         `json:"name"`
	Raw           map[string]any `json:"-"`
}

// Config configures Auth.
type Config struct {
	// OIDC. Leave Issuer empty to run with tokens only (no sign-in).
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string   // the callback, e.g. https://factory.example.org/api/v1/auth/callback
	Scopes       []string // default openid, email, profile

	// PublicOrigin is the origin people use ("https://factory.example.org"):
	// cookie-authenticated writes must carry it as Origin.
	PublicOrigin string

	// SessionKey signs session cookies (at least 32 bytes).
	SessionKey []byte
	// InsecureCookies drops Secure and the __Host- prefix (local http only).
	InsecureCookies bool
	CookieName      string        // default __Host-goflow_session (goflow_session when insecure)
	SessionTTL      time.Duration // absolute, default 7 days
	IdleTTL         time.Duration // default 12 hours

	// AllowedDomains, when set, restricts sign-in to these email domains.
	AllowedDomains []string
	// ResolvePerson maps verified claims to a person; nil, nil refuses
	// sign-in (ErrNotProvisioned). Required for sign-in.
	ResolvePerson func(ctx context.Context, c Claims) (*Person, error)
	// LookupPerson reads a person by id for token callers; return nil to
	// refuse (a disabled person). Optional: without it a token resolves to
	// the person id alone.
	LookupPerson func(ctx context.Context, personID string) (*Person, error)

	// Pepper keys the token hashes (at least 16 bytes). Keep it out of the
	// database: a stolen table of hashes is then useless.
	Pepper []byte
	Store  Store
	// PATScopes are the scopes a personal access token may carry (default
	// "work_orders").
	PATScopes        []string
	MaxLiveTokens    int           // per person, default 5
	TokenTTL         time.Duration // default 30 days
	MaxTokenTTL      time.Duration // default 90 days
	ServiceTokenTTL  time.Duration // default 90 days
	HTTPClient       *http.Client
	Now              func() time.Time
	LoginStateTTL    time.Duration // default 10 minutes
	SessionRefreshAt time.Duration // re-issue a cookie older than this (default 5 minutes)
}

func (c *Config) defaults() error {
	if len(c.Pepper) < 16 {
		return errors.New("identity: Pepper must be at least 16 bytes")
	}
	if c.Store == nil {
		return errors.New("identity: Store is required")
	}
	if c.Issuer != "" {
		if len(c.SessionKey) < 32 {
			return errors.New("identity: SessionKey must be at least 32 bytes")
		}
		if c.ClientID == "" || c.RedirectURL == "" || c.ResolvePerson == nil {
			return errors.New("identity: sign-in needs ClientID, RedirectURL and ResolvePerson")
		}
	}
	if len(c.Scopes) == 0 {
		c.Scopes = []string{"openid", "email", "profile"}
	}
	if c.CookieName == "" {
		c.CookieName = "__Host-goflow_session"
		if c.InsecureCookies {
			c.CookieName = "goflow_session"
		}
	}
	if c.SessionTTL <= 0 {
		c.SessionTTL = 7 * 24 * time.Hour
	}
	if c.IdleTTL <= 0 {
		c.IdleTTL = 12 * time.Hour
	}
	if len(c.PATScopes) == 0 {
		c.PATScopes = []string{"work_orders"}
	}
	if c.MaxLiveTokens <= 0 {
		c.MaxLiveTokens = 5
	}
	if c.TokenTTL <= 0 {
		c.TokenTTL = 30 * 24 * time.Hour
	}
	if c.MaxTokenTTL <= 0 {
		c.MaxTokenTTL = 90 * 24 * time.Hour
	}
	if c.ServiceTokenTTL <= 0 {
		c.ServiceTokenTTL = 90 * 24 * time.Hour
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.LoginStateTTL <= 0 {
		c.LoginStateTTL = 10 * time.Minute
	}
	if c.SessionRefreshAt <= 0 {
		c.SessionRefreshAt = 5 * time.Minute
	}
	c.PublicOrigin = strings.TrimRight(c.PublicOrigin, "/")
	return nil
}
