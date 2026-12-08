package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

/* ───────────────────────── fake OIDC provider ───────────────────────── */

type grant struct {
	challenge, nonce, email, clientID, redirect string
	verified                                    bool
}

type fakeIdP struct {
	t        *testing.T
	srv      *httptest.Server
	key      *rsa.PrivateKey
	mu       sync.Mutex
	codes    map[string]grant
	tamper   func(claims map[string]any) // changes the next ID token
	jwksHits int
}

func newFakeIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{t: t, key: key, codes: map[string]grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize", "token_endpoint": f.srv.URL + "/token",
			"jwks_uri": f.srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.jwksHits++
		f.mu.Unlock()
		enc := base64.RawURLEncoding
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": enc.EncodeToString(f.key.N.Bytes()), "e": enc.EncodeToString(big.NewInt(int64(f.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		r.ParseForm()
		clientID, secret, ok := r.BasicAuth()
		if !ok {
			clientID, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		f.mu.Lock()
		g, found := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		tamper := f.tamper
		f.tamper = nil
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		switch {
		case !found, clientID != "factory", secret != "s3cret", r.Form.Get("grant_type") != "authorization_code",
			r.Form.Get("redirect_uri") != g.redirect:
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		case base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge:
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "PKCE verification failed"})
			return
		}
		claims := map[string]any{"iss": f.srv.URL, "sub": "sub-" + g.email, "aud": "factory", "email": g.email,
			"email_verified": g.verified, "name": "Ada Lovelace", "nonce": g.nonce,
			"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
		if tamper != nil {
			tamper(claims)
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600,
			"id_token": f.sign(claims)})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) sign(claims map[string]any) string {
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	c, _ := json.Marshal(claims)
	in := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	d := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, d[:])
	return in + "." + enc.EncodeToString(sig)
}

// authorize plays the provider's sign-in page: it reads the redirect the
// login handler made and registers a code for it.
func (f *fakeIdP) authorize(t *testing.T, location, email string, verified bool) (state, code string) {
	u, err := url.Parse(location)
	if err != nil || !strings.HasPrefix(location, f.srv.URL+"/authorize") {
		t.Fatalf("login redirect %q", location)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" ||
		q.Get("response_type") != "code" || !strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("authorize query %v", q)
	}
	code = "code-" + randomToken(6)
	f.mu.Lock()
	f.codes[code] = grant{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), email: email, verified: verified,
		clientID: q.Get("client_id"), redirect: q.Get("redirect_uri")}
	f.mu.Unlock()
	return q.Get("state"), code
}

/* ───────────────────────── harness ───────────────────────── */

type harness struct {
	auth    *Auth
	idp     *fakeIdP
	api     *httptest.Server
	store   *MemoryStore
	now     time.Time
	mu      sync.Mutex
	people  map[string]*Person // by email
	disable map[string]bool
}

func (h *harness) clock() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	h.now = h.now.Add(d)
	h.mu.Unlock()
}

func newHarness(t *testing.T) *harness {
	h := &harness{idp: newFakeIdP(t), store: NewMemoryStore(), now: time.Now(),
		people:  map[string]*Person{"ada@example.org": {ID: "p-ada", Email: "ada@example.org", Roles: []string{"sa"}}},
		disable: map[string]bool{}}
	mux := http.NewServeMux()
	h.api = httptest.NewServer(mux)
	t.Cleanup(h.api.Close)
	auth, err := New(context.Background(), Config{
		Issuer: h.idp.srv.URL, ClientID: "factory", ClientSecret: "s3cret", RedirectURL: h.api.URL + "/auth/callback",
		PublicOrigin: h.api.URL, SessionKey: []byte(strings.Repeat("k", 32)), InsecureCookies: true,
		AllowedDomains: []string{"example.org"}, Pepper: []byte("pepper-pepper-pepper"), Store: h.store, Now: h.clock,
		ResolvePerson: func(_ context.Context, c Claims) (*Person, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.people[c.Email], nil
		},
		LookupPerson: func(_ context.Context, id string) (*Person, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.disable[id] {
				return nil, nil
			}
			for _, p := range h.people {
				if p.ID == id {
					return p, nil
				}
			}
			return nil, ErrNotFound
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.auth = auth
	auth.Mount(mux, "/auth")
	me := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := FromContext(r.Context())
		json.NewEncoder(w).Encode(map[string]any{"kind": p.Kind, "actor": p.Actor(), "via": p.Via(), "email": p.Email})
	})
	mux.Handle("/api/me", auth.Middleware(Require(me)))
	mux.Handle("/api/work-orders", auth.Middleware(Require(me, Scope("work_orders"))))
	mux.Handle("/api/admin", auth.Middleware(Require(me, Kinds(KindSession), Role("admin"))))
	mux.Handle("/api/model", auth.Middleware(ModelAccess(me)))
	return h
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (h *harness) do(t *testing.T, method, path string, hdr map[string]string, cookie *http.Cookie) (*http.Response, map[string]any) {
	req, _ := http.NewRequest(method, h.api.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func sessionCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == "goflow_session" {
			return c
		}
	}
	return nil
}

// signIn runs login -> provider -> callback and returns the response.
func (h *harness) signIn(t *testing.T, returnTo, email string, verified bool) *http.Response {
	resp, _ := h.do(t, "GET", "/auth/login?return_to="+url.QueryEscape(returnTo), nil, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login %d", resp.StatusCode)
	}
	state, code := h.idp.authorize(t, resp.Header.Get("Location"), email, verified)
	resp, _ = h.do(t, "GET", "/auth/callback?state="+url.QueryEscape(state)+"&code="+code, nil, nil)
	return resp
}

/* ───────────────────────── tests ───────────────────────── */

func TestOIDCSignInWithPKCE(t *testing.T) {
	h := newHarness(t)
	resp := h.signIn(t, "/p/GF?tab=board", "ada@example.org", true)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/p/GF?tab=board" {
		t.Fatalf("callback %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	c := sessionCookie(resp)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie %+v", c)
	}
	r, body := h.do(t, "GET", "/api/me", nil, c)
	if r.StatusCode != 200 || body["kind"] != "session" || body["actor"] != "person:p-ada" || body["email"] != "ada@example.org" {
		t.Fatalf("%d %v", r.StatusCode, body)
	}
	// A session has every scope.
	if r, _ := h.do(t, "GET", "/api/work-orders", nil, c); r.StatusCode != 200 {
		t.Fatalf("session scope %d", r.StatusCode)
	}
	// Role requirement.
	if r, _ := h.do(t, "GET", "/api/admin", nil, c); r.StatusCode != 403 {
		t.Fatalf("admin %d", r.StatusCode)
	}
	if h.idp.jwksHits != 1 {
		t.Fatalf("jwks fetched %d times", h.idp.jwksHits)
	}
}

func TestSignInRefusals(t *testing.T) {
	h := newHarness(t)
	// Open redirects are cut to "/".
	if resp := h.signIn(t, "//evil.example/x", "ada@example.org", true); resp.Header.Get("Location") != "/" {
		t.Fatalf("open redirect %q", resp.Header.Get("Location"))
	}
	for _, v := range []string{"https://evil.example", "/\\evil", "javascript:alert(1)", ""} {
		if got := SafeReturnTo(v); got != "/" {
			t.Errorf("SafeReturnTo(%q) = %q", v, got)
		}
	}
	// Not provisioned, wrong domain, unverified email.
	if resp := h.signIn(t, "/", "bob@example.org", true); resp.StatusCode != 403 {
		t.Fatalf("unprovisioned %d", resp.StatusCode)
	}
	if resp := h.signIn(t, "/", "eve@evil.example", true); resp.StatusCode != 403 {
		t.Fatalf("domain %d", resp.StatusCode)
	}
	if resp := h.signIn(t, "/", "ada@example.org", false); resp.StatusCode != 403 {
		t.Fatalf("unverified %d", resp.StatusCode)
	}
	// The state is single-use and must exist.
	resp, _ := h.do(t, "GET", "/auth/login", nil, nil)
	state, code := h.idp.authorize(t, resp.Header.Get("Location"), "ada@example.org", true)
	if r, _ := h.do(t, "GET", "/auth/callback?state="+url.QueryEscape(state)+"&code="+code, nil, nil); r.StatusCode != 302 {
		t.Fatalf("first use %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/auth/callback?state="+url.QueryEscape(state)+"&code="+code, nil, nil); r.StatusCode != 400 {
		t.Fatalf("state reuse %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/auth/callback?state=forged&code=x", nil, nil); r.StatusCode != 400 {
		t.Fatalf("forged state %d", r.StatusCode)
	}
	// An expired state.
	resp, _ = h.do(t, "GET", "/auth/login", nil, nil)
	state, code = h.idp.authorize(t, resp.Header.Get("Location"), "ada@example.org", true)
	h.advance(11 * time.Minute)
	if r, _ := h.do(t, "GET", "/auth/callback?state="+url.QueryEscape(state)+"&code="+code, nil, nil); r.StatusCode != 400 {
		t.Fatalf("expired state %d", r.StatusCode)
	}
	h.advance(-11 * time.Minute)

	// ID token checks: nonce, audience, issuer, expiry.
	for name, tamper := range map[string]func(map[string]any){
		"nonce":    func(c map[string]any) { c["nonce"] = "other" },
		"audience": func(c map[string]any) { c["aud"] = "someone-else" },
		"issuer":   func(c map[string]any) { c["iss"] = "https://evil.example" },
		"expired":  func(c map[string]any) { c["exp"] = time.Now().Add(-10 * time.Minute).Unix() },
		"azp":      func(c map[string]any) { c["aud"] = []string{"factory", "other"}; c["azp"] = "other" },
	} {
		h.idp.tamper = tamper
		if resp := h.signIn(t, "/", "ada@example.org", true); resp.StatusCode != 401 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// PKCE: a code exchanged with another verifier is refused by the provider.
	resp, _ = h.do(t, "GET", "/auth/login", nil, nil)
	state, code = h.idp.authorize(t, resp.Header.Get("Location"), "ada@example.org", true)
	h.idp.mu.Lock()
	g := h.idp.codes[code]
	g.challenge = "not-the-challenge"
	h.idp.codes[code] = g
	h.idp.mu.Unlock()
	if r, _ := h.do(t, "GET", "/auth/callback?state="+url.QueryEscape(state)+"&code="+code, nil, nil); r.StatusCode != 401 {
		t.Fatalf("pkce %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/auth/callback?error=access_denied", nil, nil); r.StatusCode != 400 {
		t.Fatalf("idp error %d", r.StatusCode)
	}
}

func TestSessionLifecycleAndCSRF(t *testing.T) {
	h := newHarness(t)
	c := sessionCookie(h.signIn(t, "/", "ada@example.org", true))
	// CSRF: a cookie write needs the factory's Origin.
	if r, _ := h.do(t, "POST", "/api/me", nil, c); r.StatusCode != 403 {
		t.Fatalf("no origin %d", r.StatusCode)
	}
	if r, _ := h.do(t, "POST", "/api/me", map[string]string{"Origin": "https://evil.example"}, c); r.StatusCode != 403 {
		t.Fatalf("foreign origin %d", r.StatusCode)
	}
	if r, _ := h.do(t, "POST", "/api/me", map[string]string{"Origin": h.api.URL}, c); r.StatusCode != 200 {
		t.Fatalf("own origin %d", r.StatusCode)
	}
	// Tampering invalidates the cookie.
	bad := *c
	bad.Value = strings.Replace(c.Value, c.Value[:4], "AAAA", 1)
	if r, _ := h.do(t, "GET", "/api/me", nil, &bad); r.StatusCode != 401 {
		t.Fatalf("tampered %d", r.StatusCode)
	}
	// Activity slides the idle window; 13 idle hours end it.
	h.advance(11 * time.Hour)
	r, _ := h.do(t, "GET", "/api/me", nil, c)
	if r.StatusCode != 200 {
		t.Fatalf("within idle %d", r.StatusCode)
	}
	slid := sessionCookie(r)
	if slid == nil {
		t.Fatal("cookie not refreshed")
	}
	h.advance(11 * time.Hour)
	if r, _ := h.do(t, "GET", "/api/me", nil, slid); r.StatusCode != 200 {
		t.Fatalf("slid session %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/api/me", nil, c); r.StatusCode != 401 {
		t.Fatalf("stale cookie still valid: %d", r.StatusCode)
	}
	// Absolute limit: 7 days, however active.
	cur := slid
	for i := 0; i < 15; i++ {
		h.advance(11 * time.Hour)
		r, _ := h.do(t, "GET", "/api/me", nil, cur)
		if n := sessionCookie(r); n != nil && n.Value != "" {
			cur = n
		}
	}
	if r, _ := h.do(t, "GET", "/api/me", nil, cur); r.StatusCode != 401 {
		t.Fatalf("past absolute limit %d", r.StatusCode)
	}

	// Logout revokes the session server-side.
	c = sessionCookie(h.signIn(t, "/", "ada@example.org", true))
	if r, _ := h.do(t, "POST", "/auth/logout", nil, c); r.StatusCode != 204 {
		t.Fatalf("logout %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/api/me", nil, c); r.StatusCode != 401 {
		t.Fatalf("after logout %d", r.StatusCode)
	}
	// Sign out everywhere.
	c1 := sessionCookie(h.signIn(t, "/", "ada@example.org", true))
	h.advance(time.Second)
	if err := h.auth.RevokeAllSessions(context.Background(), "p-ada"); err != nil {
		t.Fatal(err)
	}
	if r, _ := h.do(t, "GET", "/api/me", nil, c1); r.StatusCode != 401 {
		t.Fatalf("after sign-out-everywhere %d", r.StatusCode)
	}
}

func TestPersonalAccessTokens(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secret, tok, err := h.auth.CreateAccessToken(ctx, "p-ada", "ada-laptop", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "gfp_") || len(secret) != 4+43 || tok.Prefix != secret[4:12] || tok.Hash != "" ||
		!tok.ExpiresAt.Equal(tok.CreatedAt.Add(30*24*time.Hour)) || tok.Scopes[0] != "work_orders" {
		t.Fatalf("%s %+v", secret, tok)
	}
	// Stored only as the peppered hash.
	stored, _ := h.store.GetToken(ctx, tok.ID)
	if stored.Hash != HashToken([]byte("pepper-pepper-pepper"), secret) || strings.Contains(stored.Hash, secret[4:]) {
		t.Fatal("token stored in the clear")
	}
	if HashToken([]byte("other-pepper-value"), secret) == stored.Hash {
		t.Fatal("pepper ignored")
	}
	bearer := map[string]string{"Authorization": "Bearer " + secret}
	r, body := h.do(t, "GET", "/api/work-orders", bearer, nil)
	if r.StatusCode != 200 || body["kind"] != "pat" || body["actor"] != "person:p-ada" || body["via"] != "access_token:"+tok.Prefix {
		t.Fatalf("%d %v", r.StatusCode, body)
	}
	// Bearer writes are not subject to the cookie CSRF check.
	if r, _ := h.do(t, "POST", "/api/work-orders", bearer, nil); r.StatusCode != 200 {
		t.Fatalf("bearer write %d", r.StatusCode)
	}
	// Refused for model access.
	if r, body := h.do(t, "GET", "/api/model", bearer, nil); r.StatusCode != 403 || body["code"] != "token_not_model_access" {
		t.Fatalf("model %d %v", r.StatusCode, body)
	}
	c := sessionCookie(h.signIn(t, "/", "ada@example.org", true))
	if r, _ := h.do(t, "GET", "/api/model", nil, c); r.StatusCode != 200 {
		t.Fatalf("session model %d", r.StatusCode)
	}
	// Role routes need a session.
	if r, _ := h.do(t, "GET", "/api/admin", bearer, nil); r.StatusCode != 403 {
		t.Fatalf("pat admin %d", r.StatusCode)
	}
	// Wrong scheme, wrong token.
	if r, _ := h.do(t, "GET", "/api/me", map[string]string{"Authorization": "Basic " + secret}, nil); r.StatusCode != 401 {
		t.Fatalf("basic %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/api/me", map[string]string{"Authorization": "Bearer gfp_nope"}, nil); r.StatusCode != 401 {
		t.Fatalf("unknown token %d", r.StatusCode)
	}

	// last_used_at.
	if st, _ := h.store.GetToken(ctx, tok.ID); st.LastUsedAt == nil {
		t.Fatal("last_used_at not set")
	}
	// List shows no hash; at most five live tokens.
	for i := 0; i < 4; i++ {
		if _, _, err := h.auth.CreateAccessToken(ctx, "p-ada", "m", nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := h.auth.CreateAccessToken(ctx, "p-ada", "sixth", nil, 0); !errors.Is(err, ErrTokenLimit) {
		t.Fatalf("limit: %v", err)
	}
	list, _ := h.auth.ListAccessTokens(ctx, "p-ada")
	if len(list) != 5 {
		t.Fatalf("%d tokens", len(list))
	}
	for _, tk := range list {
		if tk.Hash != "" {
			t.Fatal("hash listed")
		}
	}
	js, _ := json.Marshal(list)
	if strings.Contains(string(js), "hash") {
		t.Fatal("hash serialized")
	}
	// Validation.
	if _, _, err := h.auth.CreateAccessToken(ctx, "p-ada", "", nil, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal("empty label")
	}
	if _, _, err := h.auth.CreateAccessToken(ctx, "p-ada", "x", []string{"admin"}, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad scope")
	}
	if _, _, err := h.auth.CreateAccessToken(ctx, "p-ada", "x", nil, 91*24*time.Hour); !errors.Is(err, ErrInvalid) {
		t.Fatal("ttl over 90 days")
	}

	// Revoke: idempotent, refused at once; someone else's token is not found.
	if err := h.auth.RevokeAccessToken(ctx, "p-bob", tok.ID, "p-bob"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other's token: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := h.auth.RevokeAccessToken(ctx, "p-ada", tok.ID, "p-ada"); err != nil {
			t.Fatal(err)
		}
	}
	if r, _ := h.do(t, "GET", "/api/me", bearer, nil); r.StatusCode != 401 {
		t.Fatalf("revoked %d", r.StatusCode)
	}
	if _, _, err := h.auth.CreateAccessToken(ctx, "p-ada", "replacement", nil, 0); err != nil {
		t.Fatalf("a revoked token still counted: %v", err)
	}

	// Expiry.
	s2, _, _ := h.auth.CreateAccessToken(ctx, "p-carl", "short", nil, time.Hour)
	h.advance(2 * time.Hour)
	if r, _ := h.do(t, "GET", "/api/me", map[string]string{"Authorization": "Bearer " + s2}, nil); r.StatusCode != 401 {
		t.Fatalf("expired %d", r.StatusCode)
	}
	// A disabled person's tokens stop working (LookupPerson) and DisablePerson revokes them.
	s3, _, _ := h.auth.CreateAccessToken(ctx, "p-ada", "x", nil, 0)
	h.mu.Lock()
	h.disable["p-ada"] = true
	h.mu.Unlock()
	if r, _ := h.do(t, "GET", "/api/me", map[string]string{"Authorization": "Bearer " + s3}, nil); r.StatusCode != 401 {
		t.Fatalf("disabled person %d", r.StatusCode)
	}
	if err := h.auth.DisablePerson(ctx, "p-ada", ""); err != nil {
		t.Fatal(err)
	}
	for _, tk := range mustList(t, h, "p-ada") {
		if tk.RevokedAt == nil {
			t.Fatal("token left live after disable")
		}
	}
}

func mustList(t *testing.T, h *harness, pid string) []Token {
	l, err := h.auth.ListAccessTokens(context.Background(), pid)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestServiceAccounts(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.auth.CreateServiceAccount(ctx, "X", "", []string{"a"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad name")
	}
	sa, err := h.auth.CreateServiceAccount(ctx, "ci-evals", "the eval workflow", []string{"work_orders", "evals.submit"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.auth.CreateServiceAccount(ctx, "ci-evals", "", []string{"a"}); err == nil {
		t.Fatal("duplicate name")
	}
	secret, tok, err := h.auth.CreateServiceToken(ctx, sa.ID, "", 0)
	if err != nil || !strings.HasPrefix(secret, "gfs_") || tok.OwnerKind != OwnerService {
		t.Fatalf("%v %+v", err, tok)
	}
	bearer := map[string]string{"Authorization": "Bearer " + secret}
	r, body := h.do(t, "GET", "/api/work-orders", bearer, nil)
	if r.StatusCode != 200 || body["kind"] != "service" || body["actor"] != "system:service:ci-evals" {
		t.Fatalf("%d %v", r.StatusCode, body)
	}
	// Service accounts reach model routes (a relay, an eval) but never role routes.
	if r, _ := h.do(t, "GET", "/api/model", bearer, nil); r.StatusCode != 200 {
		t.Fatalf("service model %d", r.StatusCode)
	}
	// A gfs_ secret cannot pose as a PAT and vice versa: the prefix is checked.
	p, err := h.auth.VerifyToken(ctx, "gfp_"+strings.TrimPrefix(secret, "gfs_"))
	if err == nil {
		t.Fatalf("prefix swap accepted: %+v", p)
	}
	// Rotation revokes the old token.
	newSecret, _, err := h.auth.RotateServiceToken(ctx, sa.ID, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := h.do(t, "GET", "/api/me", bearer, nil); r.StatusCode != 401 {
		t.Fatalf("rotated %d", r.StatusCode)
	}
	if r, _ := h.do(t, "GET", "/api/me", map[string]string{"Authorization": "Bearer " + newSecret}, nil); r.StatusCode != 200 {
		t.Fatalf("new token %d", r.StatusCode)
	}
	// Disabled: refused.
	if err := h.auth.DisableServiceAccount(ctx, sa.ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := h.do(t, "GET", "/api/me", map[string]string{"Authorization": "Bearer " + newSecret}, nil); r.StatusCode != 401 {
		t.Fatalf("disabled account %d", r.StatusCode)
	}
	if _, _, err := h.auth.CreateServiceToken(ctx, sa.ID, "", 0); !errors.Is(err, ErrInvalid) {
		t.Fatal("token for a disabled account")
	}
	if list, _ := h.auth.ListServiceAccounts(ctx); len(list) != 1 || list[0].DisabledAt == nil {
		t.Fatalf("%+v", list)
	}
}

func TestTokensOnlyMode(t *testing.T) {
	a, err := New(context.Background(), Config{Pepper: []byte("pepper-pepper-pepper"), Store: NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	secret, _, _ := a.CreateAccessToken(context.Background(), "p1", "cli", nil, 0)
	srv := httptest.NewServer(a.Middleware(Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 200 {
		t.Fatalf("%d", resp.StatusCode)
	}
	if resp, _ := http.Get(srv.URL); resp.StatusCode != 401 {
		t.Fatalf("anonymous %d", resp.StatusCode)
	}
	rec := httptest.NewRecorder()
	a.LoginHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/login", nil))
	if rec.Code != 404 {
		t.Fatalf("login without issuer %d", rec.Code)
	}
	if _, err := New(context.Background(), Config{Pepper: []byte("short"), Store: NewMemoryStore()}); err == nil {
		t.Fatal("short pepper")
	}
	if _, err := New(context.Background(), Config{Issuer: "https://x", Pepper: []byte("pepper-pepper-pepper"), Store: NewMemoryStore()}); err == nil {
		t.Fatal("issuer without session key")
	}
}

func TestVerifySignatureAlgs(t *testing.T) {
	msg := []byte("header.payload")
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	d := sha256.Sum256(msg)
	r, s, _ := ecdsa.Sign(rand.Reader, ec, d[:])
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	if err := verifySignature("ES256", &ec.PublicKey, msg, sig); err != nil {
		t.Fatal(err)
	}
	if err := verifySignature("ES256", &ec.PublicKey, []byte("other"), sig); err == nil {
		t.Fatal("bad ES256 accepted")
	}
	if err := verifySignature("RS256", &ec.PublicKey, msg, sig); err == nil {
		t.Fatal("alg/key mismatch accepted")
	}
	if err := verifySignature("none", &ec.PublicKey, msg, nil); err == nil {
		t.Fatal("none accepted")
	}
	// JWK parsing refuses small RSA keys and off-curve points.
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	enc := base64.RawURLEncoding
	if _, err := (jwk{Kty: "RSA", N: enc.EncodeToString(small.N.Bytes()), E: "AQAB"}).publicKey(); err == nil {
		t.Fatal("1024-bit key accepted")
	}
	if _, err := (jwk{Kty: "EC", Crv: "P-256", X: enc.EncodeToString([]byte{1}), Y: enc.EncodeToString([]byte{2})}).publicKey(); err == nil {
		t.Fatal("off-curve point accepted")
	}
}
