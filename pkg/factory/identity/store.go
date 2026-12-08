package identity

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// LoginState is one sign-in in flight, kept server-side and used once.
type LoginState struct {
	Verifier  string    `json:"verifier"` // the PKCE code verifier
	Nonce     string    `json:"nonce"`
	ReturnTo  string    `json:"return_to"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Owner kinds of a token.
const (
	OwnerPerson  = "person"
	OwnerService = "service"
)

// Token is a stored personal access token or service token. Hash is the
// peppered SHA-256 of the secret; the secret itself is never stored.
type Token struct {
	ID         string     `json:"id"`
	OwnerKind  string     `json:"owner_kind"`
	OwnerID    string     `json:"owner_id"`
	Label      string     `json:"label"`
	Prefix     string     `json:"prefix"`
	Hash       string     `json:"-"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	RevokedBy  string     `json:"revoked_by,omitempty"`
}

// Live reports whether the token is neither revoked nor expired at now.
func (t *Token) Live(now time.Time) bool { return t.RevokedAt == nil && now.Before(t.ExpiresAt) }

// Status is "active", "expired" or "revoked".
func (t *Token) Status(now time.Time) string {
	switch {
	case t.RevokedAt != nil:
		return "revoked"
	case !now.Before(t.ExpiresAt):
		return "expired"
	}
	return "active"
}

// ServiceAccount is a named non-human caller with named actions (scopes).
type ServiceAccount struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Actions     []string   `json:"actions"`
	CreatedAt   time.Time  `json:"created_at"`
	DisabledAt  *time.Time `json:"disabled_at,omitempty"`
}

// Store keeps login states, tokens, service accounts and session
// revocations. Implementations must make CreateToken's limit check and
// TakeLoginState atomic.
type Store interface {
	PutLoginState(ctx context.Context, key string, st LoginState) error
	// TakeLoginState returns and deletes a state; nil, nil when unknown.
	TakeLoginState(ctx context.Context, key string) (*LoginState, error)

	// CreateToken stores t unless its owner already has maxLive live tokens
	// at now (ErrTokenLimit).
	CreateToken(ctx context.Context, t *Token, maxLive int, now time.Time) error
	// TokenByHash returns the token with that hash; nil, nil when unknown.
	TokenByHash(ctx context.Context, hash string) (*Token, error)
	ListTokens(ctx context.Context, ownerKind, ownerID string) ([]Token, error)
	GetToken(ctx context.Context, id string) (*Token, error) // ErrNotFound
	// RevokeToken sets RevokedAt once (a second revoke changes nothing).
	RevokeToken(ctx context.Context, id string, at time.Time, by string) error
	TouchToken(ctx context.Context, id string, at time.Time) error

	// PutServiceAccount creates (unique name) or replaces an account.
	PutServiceAccount(ctx context.Context, sa *ServiceAccount) error
	GetServiceAccount(ctx context.Context, id string) (*ServiceAccount, error) // ErrNotFound
	ListServiceAccounts(ctx context.Context) ([]ServiceAccount, error)

	RevokeSession(ctx context.Context, sessionID string, until time.Time) error
	SessionRevoked(ctx context.Context, sessionID string) (bool, error)
	// RevokeSessionsBefore ends every session of a person issued before t.
	RevokeSessionsBefore(ctx context.Context, personID string, t time.Time) error
	SessionsRevokedBefore(ctx context.Context, personID string) (time.Time, error)
}

// MemoryStore is an in-process Store.
type MemoryStore struct {
	mu        sync.Mutex
	states    map[string]LoginState
	tokens    map[string]*Token
	byHash    map[string]string
	accounts  map[string]*ServiceAccount
	revoked   map[string]time.Time
	revokedTo map[string]time.Time
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{states: map[string]LoginState{}, tokens: map[string]*Token{}, byHash: map[string]string{},
		accounts: map[string]*ServiceAccount{}, revoked: map[string]time.Time{}, revokedTo: map[string]time.Time{}}
}

func (m *MemoryStore) PutLoginState(_ context.Context, key string, st LoginState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for k, s := range m.states { // sweep expired states
		if now.After(s.ExpiresAt) {
			delete(m.states, k)
		}
	}
	m.states[key] = st
	return nil
}

func (m *MemoryStore) TakeLoginState(_ context.Context, key string) (*LoginState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.states[key]
	if !ok {
		return nil, nil
	}
	delete(m.states, key)
	return &st, nil
}

func cloneToken(t *Token) Token {
	c := *t
	c.Scopes = append([]string(nil), t.Scopes...)
	return c
}

func (m *MemoryStore) CreateToken(_ context.Context, t *Token, maxLive int, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	live := 0
	for _, x := range m.tokens {
		if x.OwnerKind == t.OwnerKind && x.OwnerID == t.OwnerID && x.Live(now) {
			live++
		}
	}
	if maxLive > 0 && live >= maxLive {
		return ErrTokenLimit
	}
	if _, dup := m.byHash[t.Hash]; dup {
		return fmt.Errorf("%w: duplicate token", ErrInvalid)
	}
	c := cloneToken(t)
	m.tokens[t.ID] = &c
	m.byHash[t.Hash] = t.ID
	return nil
}

func (m *MemoryStore) TokenByHash(_ context.Context, hash string) (*Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byHash[hash]
	if !ok {
		return nil, nil
	}
	c := cloneToken(m.tokens[id])
	return &c, nil
}

func (m *MemoryStore) ListTokens(_ context.Context, ownerKind, ownerID string) ([]Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Token
	for _, t := range m.tokens {
		if t.OwnerKind == ownerKind && t.OwnerID == ownerID {
			out = append(out, cloneToken(t))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *MemoryStore) GetToken(_ context.Context, id string) (*Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := cloneToken(t)
	return &c, nil
}

func (m *MemoryStore) RevokeToken(_ context.Context, id string, at time.Time, by string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[id]
	if !ok {
		return ErrNotFound
	}
	if t.RevokedAt == nil {
		t.RevokedAt, t.RevokedBy = &at, by
	}
	return nil
}

func (m *MemoryStore) TouchToken(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tokens[id]; ok {
		t.LastUsedAt = &at
	}
	return nil
}

func (m *MemoryStore) PutServiceAccount(_ context.Context, sa *ServiceAccount) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, x := range m.accounts {
		if x.Name == sa.Name && id != sa.ID {
			return fmt.Errorf("%w: service account %q exists", ErrInvalid, sa.Name)
		}
	}
	c := *sa
	c.Actions = append([]string(nil), sa.Actions...)
	m.accounts[sa.ID] = &c
	return nil
}

func (m *MemoryStore) GetServiceAccount(_ context.Context, id string) (*ServiceAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sa, ok := m.accounts[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := *sa
	c.Actions = append([]string(nil), sa.Actions...)
	return &c, nil
}

func (m *MemoryStore) ListServiceAccounts(_ context.Context) ([]ServiceAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ServiceAccount
	for _, sa := range m.accounts {
		c := *sa
		c.Actions = append([]string(nil), sa.Actions...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *MemoryStore) RevokeSession(_ context.Context, sid string, until time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[sid] = until
	return nil
}

func (m *MemoryStore) SessionRevoked(_ context.Context, sid string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.revoked[sid]
	return ok, nil
}

func (m *MemoryStore) RevokeSessionsBefore(_ context.Context, personID string, t time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revokedTo[personID] = t
	return nil
}

func (m *MemoryStore) SessionsRevokedBefore(_ context.Context, personID string) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revokedTo[personID], nil
}
