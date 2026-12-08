package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Token prefixes.
const (
	PATPrefix     = "gfp_" // personal access token
	ServicePrefix = "gfs_" // service account token
)

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// newSecret returns prefix + 32 random bytes in base62 (43 characters).
func newSecret(prefix string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	n := new(big.Int).SetBytes(b)
	var out []byte
	base := big.NewInt(62)
	mod := new(big.Int)
	for i := 0; i < 43; i++ {
		n.DivMod(n, base, mod)
		out = append(out, base62[mod.Int64()])
	}
	return prefix + string(out)
}

// HashToken is the stored form of a token: hex HMAC-SHA256 of the whole
// token under the pepper (a peppered SHA-256).
func HashToken(pepper []byte, token string) string {
	m := hmac.New(sha256.New, pepper)
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

// tokenPrefix is the first 8 characters after the type prefix: shown in
// lists and audit rows.
func tokenPrefix(secret string) string {
	_, rest, _ := strings.Cut(secret, "_")
	if len(rest) > 8 {
		rest = rest[:8]
	}
	return rest
}

func newID() string { return strings.ToLower(randomToken(12)) }

/* ───────────────────────── personal access tokens ───────────────────────── */

// CreateAccessToken creates a personal access token for personID and returns
// the secret, which is shown once and never stored. label is 1 to 60
// characters; scopes default to the first of PATScopes and must be among
// them; ttl defaults to TokenTTL and may not exceed MaxTokenTTL. A person may
// hold at most MaxLiveTokens live tokens (ErrTokenLimit).
func (a *Auth) CreateAccessToken(ctx context.Context, personID, label string, scopes []string, ttl time.Duration) (string, *Token, error) {
	label = strings.TrimSpace(label)
	if personID == "" || len([]rune(label)) < 1 || len([]rune(label)) > 60 {
		return "", nil, fmt.Errorf("%w: a token needs a person and a label of 1 to 60 characters", ErrInvalid)
	}
	if len(scopes) == 0 {
		scopes = a.cfg.PATScopes[:1]
	}
	for _, s := range scopes {
		if !slices.Contains(a.cfg.PATScopes, s) {
			return "", nil, fmt.Errorf("%w: scope %q is not allowed on a personal access token", ErrInvalid, s)
		}
	}
	if ttl <= 0 {
		ttl = a.cfg.TokenTTL
	}
	if ttl > a.cfg.MaxTokenTTL {
		return "", nil, fmt.Errorf("%w: a token lives at most %s", ErrInvalid, a.cfg.MaxTokenTTL)
	}
	return a.createToken(ctx, OwnerPerson, personID, label, PATPrefix, scopes, ttl, a.cfg.MaxLiveTokens)
}

func (a *Auth) createToken(ctx context.Context, ownerKind, ownerID, label, prefix string, scopes []string, ttl time.Duration, maxLive int) (string, *Token, error) {
	secret := newSecret(prefix)
	now := a.cfg.Now()
	t := &Token{ID: newID(), OwnerKind: ownerKind, OwnerID: ownerID, Label: label, Prefix: tokenPrefix(secret),
		Hash: HashToken(a.cfg.Pepper, secret), Scopes: append([]string(nil), scopes...), CreatedAt: now, ExpiresAt: now.Add(ttl)}
	if err := a.cfg.Store.CreateToken(ctx, t, maxLive, now); err != nil {
		return "", nil, err
	}
	out := *t
	out.Hash = ""
	return secret, &out, nil
}

// ListAccessTokens lists a person's tokens, without their hashes.
func (a *Auth) ListAccessTokens(ctx context.Context, personID string) ([]Token, error) {
	ts, err := a.cfg.Store.ListTokens(ctx, OwnerPerson, personID)
	for i := range ts {
		ts[i].Hash = ""
	}
	return ts, err
}

// RevokeAccessToken revokes one of personID's tokens; by is who revoked it
// (the person, an admin, or "" for the system). Revoking twice changes
// nothing. A token of someone else answers ErrNotFound.
func (a *Auth) RevokeAccessToken(ctx context.Context, personID, tokenID, by string) error {
	t, err := a.cfg.Store.GetToken(ctx, tokenID)
	if err != nil {
		return err
	}
	if t.OwnerKind != OwnerPerson || t.OwnerID != personID {
		return ErrNotFound
	}
	return a.cfg.Store.RevokeToken(ctx, tokenID, a.cfg.Now(), by)
}

// DisablePerson revokes every token and session of a person (when a person
// is disabled).
func (a *Auth) DisablePerson(ctx context.Context, personID, by string) error {
	ts, err := a.cfg.Store.ListTokens(ctx, OwnerPerson, personID)
	if err != nil {
		return err
	}
	now := a.cfg.Now()
	for _, t := range ts {
		if t.RevokedAt == nil {
			if err := a.cfg.Store.RevokeToken(ctx, t.ID, now, by); err != nil {
				return err
			}
		}
	}
	return a.RevokeAllSessions(ctx, personID)
}

/* ───────────────────────── service accounts ───────────────────────── */

var serviceNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{2,40}$`)

// CreateServiceAccount creates a named non-human caller with its actions
// (the scopes its tokens carry).
func (a *Auth) CreateServiceAccount(ctx context.Context, name, description string, actions []string) (*ServiceAccount, error) {
	if !serviceNameRe.MatchString(name) {
		return nil, fmt.Errorf("%w: service account name must match %s", ErrInvalid, serviceNameRe)
	}
	if len(actions) == 0 {
		return nil, fmt.Errorf("%w: a service account needs at least one action", ErrInvalid)
	}
	sa := &ServiceAccount{ID: newID(), Name: name, Description: description, Actions: append([]string(nil), actions...), CreatedAt: a.cfg.Now()}
	if err := a.cfg.Store.PutServiceAccount(ctx, sa); err != nil {
		return nil, err
	}
	return sa, nil
}

// CreateServiceToken mints a token for a service account (shown once). Its
// scopes are the account's actions.
func (a *Auth) CreateServiceToken(ctx context.Context, accountID, label string, ttl time.Duration) (string, *Token, error) {
	sa, err := a.cfg.Store.GetServiceAccount(ctx, accountID)
	if err != nil {
		return "", nil, err
	}
	if sa.DisabledAt != nil {
		return "", nil, fmt.Errorf("%w: service account %s is disabled", ErrInvalid, sa.Name)
	}
	if ttl <= 0 {
		ttl = a.cfg.ServiceTokenTTL
	}
	if label == "" {
		label = sa.Name
	}
	return a.createToken(ctx, OwnerService, sa.ID, label, ServicePrefix, sa.Actions, ttl, 0)
}

// RotateServiceToken revokes every live token of the account and mints a
// new one.
func (a *Auth) RotateServiceToken(ctx context.Context, accountID, by string) (string, *Token, error) {
	ts, err := a.cfg.Store.ListTokens(ctx, OwnerService, accountID)
	if err != nil {
		return "", nil, err
	}
	now := a.cfg.Now()
	for _, t := range ts {
		if t.Live(now) {
			if err := a.cfg.Store.RevokeToken(ctx, t.ID, now, by); err != nil {
				return "", nil, err
			}
		}
	}
	return a.CreateServiceToken(ctx, accountID, "", 0)
}

// DisableServiceAccount stops the account: its tokens are refused from now on.
func (a *Auth) DisableServiceAccount(ctx context.Context, accountID string) error {
	sa, err := a.cfg.Store.GetServiceAccount(ctx, accountID)
	if err != nil {
		return err
	}
	now := a.cfg.Now()
	sa.DisabledAt = &now
	return a.cfg.Store.PutServiceAccount(ctx, sa)
}

// ListServiceAccounts lists every account.
func (a *Auth) ListServiceAccounts(ctx context.Context) ([]ServiceAccount, error) {
	return a.cfg.Store.ListServiceAccounts(ctx)
}

/* ───────────────────────── verification ───────────────────────── */

// VerifyToken resolves a bearer token (gfp_ or gfs_) to its principal. A
// revoked or expired token, a disabled account or a person LookupPerson
// refuses all answer ErrInvalidToken. last_used_at is updated at most once a
// minute.
func (a *Auth) VerifyToken(ctx context.Context, secret string) (*Principal, error) {
	if !strings.HasPrefix(secret, PATPrefix) && !strings.HasPrefix(secret, ServicePrefix) {
		return nil, ErrInvalidToken
	}
	t, err := a.cfg.Store.TokenByHash(ctx, HashToken(a.cfg.Pepper, secret))
	if err != nil {
		return nil, err
	}
	now := a.cfg.Now()
	if t == nil || !t.Live(now) {
		return nil, ErrInvalidToken
	}
	// The prefix must match the owner kind (a gfs_ secret is never a PAT).
	if (t.OwnerKind == OwnerPerson) != strings.HasPrefix(secret, PATPrefix) {
		return nil, ErrInvalidToken
	}
	p := &Principal{TokenID: t.ID, TokenPrefix: t.Prefix, Scopes: append([]string(nil), t.Scopes...)}
	switch t.OwnerKind {
	case OwnerPerson:
		p.Kind, p.PersonID = KindPAT, t.OwnerID
		if a.cfg.LookupPerson != nil {
			person, err := a.cfg.LookupPerson(ctx, t.OwnerID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, err
			}
			if person == nil {
				return nil, ErrInvalidToken
			}
			p.Email, p.Name, p.Roles = person.Email, person.Name, person.Roles
		}
	case OwnerService:
		sa, err := a.cfg.Store.GetServiceAccount(ctx, t.OwnerID)
		if errors.Is(err, ErrNotFound) || (err == nil && sa.DisabledAt != nil) {
			return nil, ErrInvalidToken
		}
		if err != nil {
			return nil, err
		}
		p.Kind, p.ServiceAccount = KindService, sa.Name
	default:
		return nil, ErrInvalidToken
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= time.Minute {
		_ = a.cfg.Store.TouchToken(ctx, t.ID, now)
	}
	return p, nil
}
