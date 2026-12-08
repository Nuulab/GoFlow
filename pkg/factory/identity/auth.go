package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// Auth signs people in and resolves callers.
type Auth struct {
	cfg   Config
	meta  *providerMeta // nil without an Issuer
	keys  *keySet
	oauth oauth2.Config
}

// New returns an Auth. With an Issuer it runs OIDC discovery now (the
// provider's /.well-known/openid-configuration); its signing keys are read
// from jwks_uri when the first ID token arrives.
func New(ctx context.Context, cfg Config) (*Auth, error) {
	if err := cfg.defaults(); err != nil {
		return nil, err
	}
	a := &Auth{cfg: cfg}
	if cfg.Issuer != "" {
		hc := cfg.HTTPClient
		if hc == nil {
			hc = &http.Client{Timeout: 30 * time.Second}
		}
		meta, err := discover(ctx, hc, cfg.Issuer)
		if err != nil {
			return nil, fmt.Errorf("identity: oidc discovery: %w", err)
		}
		a.meta = meta
		a.keys = &keySet{uri: meta.JWKSURI, hc: hc}
		a.oauth = oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret,
			Endpoint:    oauth2.Endpoint{AuthURL: meta.AuthorizationEndpoint, TokenURL: meta.TokenEndpoint},
			RedirectURL: cfg.RedirectURL, Scopes: cfg.Scopes}
	}
	return a, nil
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (a *Auth) httpCtx(ctx context.Context) context.Context {
	if a.cfg.HTTPClient != nil {
		return context.WithValue(ctx, oauth2.HTTPClient, a.cfg.HTTPClient)
	}
	return ctx
}

/* ───────────────────────── session cookie ───────────────────────── */

type session struct {
	SID     string   `json:"sid"`
	Person  string   `json:"pid"`
	Email   string   `json:"em,omitempty"`
	Name    string   `json:"nm,omitempty"`
	Roles   []string `json:"ro,omitempty"`
	Issued  int64    `json:"iat"`
	Expires int64    `json:"exp"`  // absolute
	Seen    int64    `json:"seen"` // last activity (idle limit)
}

func (a *Auth) sign(payload []byte) string {
	m := hmac.New(sha256.New, a.cfg.SessionKey)
	m.Write([]byte("goflow-session-v1."))
	m.Write(payload)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (a *Auth) encodeSession(s session) string {
	payload, _ := json.Marshal(s)
	p := base64.RawURLEncoding.EncodeToString(payload)
	return p + "." + a.sign([]byte(p))
}

func (a *Auth) decodeSession(v string) (*session, bool) {
	p, sig, ok := strings.Cut(v, ".")
	if !ok || len(a.cfg.SessionKey) == 0 {
		return nil, false
	}
	want := a.sign([]byte(p))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return nil, false
	}
	var s session
	if json.Unmarshal(raw, &s) != nil || s.SID == "" || s.Person == "" {
		return nil, false
	}
	return &s, true
}

func (a *Auth) setCookie(w http.ResponseWriter, value string, expires time.Time) {
	c := &http.Cookie{Name: a.cfg.CookieName, Value: value, Path: "/", HttpOnly: true,
		Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteStrictMode}
	if value == "" {
		c.MaxAge = -1
	} else {
		c.Expires = expires
	}
	http.SetCookie(w, c)
}

// IssueSession starts a session for p and sets its cookie (the callback calls
// it; tests and trusted sign-in flows may too).
func (a *Auth) IssueSession(w http.ResponseWriter, p *Person) (sessionID string) {
	now := a.cfg.Now()
	s := session{SID: randomToken(18), Person: p.ID, Email: p.Email, Name: p.Name, Roles: p.Roles,
		Issued: now.Unix(), Expires: now.Add(a.cfg.SessionTTL).Unix(), Seen: now.Unix()}
	a.setCookie(w, a.encodeSession(s), time.Unix(s.Expires, 0))
	return s.SID
}

// sessionFrom validates the session cookie and slides its idle window.
func (a *Auth) sessionFrom(w http.ResponseWriter, r *http.Request) (*Principal, error) {
	c, err := r.Cookie(a.cfg.CookieName)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	s, ok := a.decodeSession(c.Value)
	now := a.cfg.Now()
	if !ok || now.Unix() >= s.Expires || now.Sub(time.Unix(s.Seen, 0)) > a.cfg.IdleTTL {
		a.setCookie(w, "", time.Time{})
		return nil, nil
	}
	ctx := r.Context()
	if revoked, err := a.cfg.Store.SessionRevoked(ctx, s.SID); err != nil {
		return nil, err
	} else if revoked {
		a.setCookie(w, "", time.Time{})
		return nil, nil
	}
	if before, err := a.cfg.Store.SessionsRevokedBefore(ctx, s.Person); err != nil {
		return nil, err
	} else if !before.IsZero() && s.Issued <= before.Unix() {
		a.setCookie(w, "", time.Time{})
		return nil, nil
	}
	if now.Sub(time.Unix(s.Seen, 0)) > a.cfg.SessionRefreshAt {
		s.Seen = now.Unix()
		a.setCookie(w, a.encodeSession(*s), time.Unix(s.Expires, 0))
	}
	return &Principal{Kind: KindSession, PersonID: s.Person, Email: s.Email, Name: s.Name, Roles: s.Roles, SessionID: s.SID}, nil
}

// RevokeSession ends one session (sign out).
func (a *Auth) RevokeSession(ctx context.Context, sessionID string) error {
	return a.cfg.Store.RevokeSession(ctx, sessionID, a.cfg.Now().Add(a.cfg.SessionTTL))
}

// RevokeAllSessions ends every session of a person ("sign out everywhere").
func (a *Auth) RevokeAllSessions(ctx context.Context, personID string) error {
	return a.cfg.Store.RevokeSessionsBefore(ctx, personID, a.cfg.Now())
}

/* ───────────────────────── OIDC sign-in ───────────────────────── */

// SafeReturnTo keeps return_to only when it is a local path: it must start
// with one "/", with no scheme, host, "//" or backslash. Anything else is "/".
func SafeReturnTo(v string) string {
	if v == "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\\r\n") {
		return "/"
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return v
}

// LoginHandler starts sign-in: it stores a single-use state (with the PKCE
// verifier, a nonce and return_to) and redirects to the provider.
func (a *Auth) LoginHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.meta == nil {
			http.Error(w, "sign-in is not configured", http.StatusNotFound)
			return
		}
		state, nonce, verifier := randomToken(32), randomToken(24), oauth2.GenerateVerifier()
		if err := a.cfg.Store.PutLoginState(r.Context(), sha256Hex(state), LoginState{
			Verifier: verifier, Nonce: nonce, ReturnTo: SafeReturnTo(r.URL.Query().Get("return_to")),
			ExpiresAt: a.cfg.Now().Add(a.cfg.LoginStateTTL),
		}); err != nil {
			http.Error(w, "could not start sign-in", http.StatusInternalServerError)
			return
		}
		u := a.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("nonce", nonce))
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, u, http.StatusFound)
	})
}

// SignIn completes a callback: it takes the single-use state, exchanges the
// code with the PKCE verifier, verifies the ID token (signature, issuer,
// audience, expiry, nonce), checks the email and maps it to a person.
func (a *Auth) SignIn(ctx context.Context, state, code string) (*Person, string, error) {
	if a.meta == nil {
		return nil, "", errors.New("identity: sign-in is not configured")
	}
	st, err := a.cfg.Store.TakeLoginState(ctx, sha256Hex(state))
	if err != nil {
		return nil, "", err
	}
	if st == nil || a.cfg.Now().After(st.ExpiresAt) {
		return nil, "", ErrBadState
	}
	tok, err := a.oauth.Exchange(a.httpCtx(ctx), code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, "", fmt.Errorf("identity: code exchange: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, "", errors.New("identity: no id_token in the token response")
	}
	c, err := a.verifyIDToken(ctx, raw, st.Nonce)
	if err != nil {
		return nil, "", fmt.Errorf("identity: %w", err)
	}
	if c.EmailVerified != nil && !*c.EmailVerified {
		return nil, "", fmt.Errorf("%w: email not verified", ErrDomain)
	}
	if !a.domainAllowed(c.Email) {
		return nil, "", ErrDomain
	}
	p, err := a.cfg.ResolvePerson(ctx, *c)
	if err != nil {
		return nil, "", err
	}
	if p == nil || p.ID == "" {
		return nil, "", ErrNotProvisioned
	}
	if p.Subject == "" {
		p.Subject = c.Subject
	}
	return p, st.ReturnTo, nil
}

func (a *Auth) domainAllowed(email string) bool {
	if len(a.cfg.AllowedDomains) == 0 {
		return email != ""
	}
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	d := strings.ToLower(email[at+1:])
	for _, ok := range a.cfg.AllowedDomains {
		if strings.EqualFold(d, ok) {
			return true
		}
	}
	return false
}

// CallbackHandler completes sign-in, sets the session cookie and redirects
// to return_to. It is authenticated by the login state, not by a cookie.
func (a *Auth) CallbackHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			http.Error(w, "sign-in failed: "+oneLine(e), http.StatusBadRequest)
			return
		}
		p, returnTo, err := a.SignIn(r.Context(), q.Get("state"), q.Get("code"))
		switch {
		case errors.Is(err, ErrBadState):
			http.Error(w, "invalid_state", http.StatusBadRequest)
			return
		case errors.Is(err, ErrNotProvisioned):
			http.Error(w, "Your account is not set up in the factory. Ask an admin to add you.", http.StatusForbidden)
			return
		case errors.Is(err, ErrDomain):
			http.Error(w, "This email cannot sign in here.", http.StatusForbidden)
			return
		case err != nil:
			http.Error(w, "sign-in failed", http.StatusUnauthorized)
			return
		}
		a.IssueSession(w, p)
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, returnTo, http.StatusFound)
	})
}

// LogoutHandler (POST) revokes the session and clears the cookie.
func (a *Auth) LogoutHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if c, err := r.Cookie(a.cfg.CookieName); err == nil {
			if s, ok := a.decodeSession(c.Value); ok {
				_ = a.RevokeSession(r.Context(), s.SID)
			}
		}
		a.setCookie(w, "", time.Time{})
		w.WriteHeader(http.StatusNoContent)
	})
}

// Mount registers login, callback and logout under prefix (for example
// "/api/v1/auth"): GET prefix/login, GET prefix/callback, POST prefix/logout.
func (a *Auth) Mount(mux *http.ServeMux, prefix string) {
	prefix = strings.TrimRight(prefix, "/")
	mux.Handle("GET "+prefix+"/login", a.LoginHandler())
	mux.Handle("GET "+prefix+"/callback", a.CallbackHandler())
	mux.Handle("POST "+prefix+"/logout", a.LogoutHandler())
}

func oneLine(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
	if len(s) > 100 {
		s = s[:100]
	}
	return s
}
