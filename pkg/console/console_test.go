package console

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

const (
	testPassword = "correct horse battery staple"
	indexHTML    = `<!doctype html><html><head><title>GoFlow Console</title></head><body><div id="root"></div></body></html>`
	appJS        = `console.log("goflow")`
)

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":               {Data: []byte(indexHTML)},
		"assets/app-abc123.js":     {Data: []byte(appJS)},
		"favicon.svg":              {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
		"._index.html":             {Data: []byte("appledouble")},
		"assets/._app-abc123.js":   {Data: []byte("appledouble")},
		".env":                     {Data: []byte("SECRET=1")},
		"assets/.hidden/style.css": {Data: []byte("body{}")},
	}
}

// clock is a race-safe fake time source.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type testServer struct {
	c     *Console
	h     http.Handler
	clock *clock
}

func newTestServer(t *testing.T, cfg Config) *testServer {
	t.Helper()
	clk := newClock()
	if cfg.Assets == nil {
		cfg.Assets = testAssets()
	}
	if cfg.Now == nil {
		cfg.Now = clk.Now
	}
	if cfg.Secret == nil {
		cfg.Secret = []byte("test-secret")
	}
	c := New(cfg)
	return &testServer{c: c, h: c.Handler(), clock: clk}
}

func passwordServer(t *testing.T) *testServer {
	return newTestServer(t, Config{Password: testPassword})
}

type reqOpt func(*http.Request)

func withRemote(addr string) reqOpt { return func(r *http.Request) { r.RemoteAddr = addr } }
func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }
func withCookie(ck *http.Cookie) reqOpt {
	return func(r *http.Request) { r.AddCookie(ck) }
}

func newRequest(method, target, body string, opts ...reqOpt) *http.Request {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, rd)
	r.Host = "goflow.example.com"
	r.RemoteAddr = "192.0.2.1:40000"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

func (s *testServer) do(method, target, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, newRequest(method, target, body, opts...))
	return w
}

func (s *testServer) login(password string, opts ...reqOpt) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"password": password})
	return s.do(http.MethodPost, "/console/api/session", string(b), opts...)
}

func sessionCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, ck := range w.Result().Cookies() {
		if ck.Name == CookieName {
			return ck
		}
	}
	t.Fatalf("no %s cookie in response; Set-Cookie=%q", CookieName, w.Header().Values("Set-Cookie"))
	return nil
}

func decodeState(t *testing.T, w *httptest.ResponseRecorder) sessionState {
	t.Helper()
	var st sessionState
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode session state %q: %v", w.Body.String(), err)
	}
	return st
}

func decodeError(t *testing.T, w *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var e errorBody
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	return e
}

func assertJSON(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, status, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

func TestConfigFromEnv(t *testing.T) {
	tests := []struct {
		auth     string
		wantMode string
	}{
		{"", ModePassword},
		{"password", ModePassword},
		{"OFF", ModeOff},
		{"  off\n", ModeOff},
		{"none", ModePassword},
		{"disabled", ModePassword},
		{"garbage", ModePassword},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.auth), func(t *testing.T) {
			t.Setenv(EnvAuth, tt.auth)
			t.Setenv(EnvPassword, "pw")
			t.Setenv(EnvSecret, "s3cret")
			cfg := ConfigFromEnv()
			if cfg.Mode != tt.auth || cfg.Password != "pw" || string(cfg.Secret) != "s3cret" {
				t.Fatalf("ConfigFromEnv() = %+v", cfg)
			}
			cfg.Assets = testAssets()
			if got := New(cfg).Mode(); got != tt.wantMode {
				t.Errorf("Mode() = %q, want %q", got, tt.wantMode)
			}
		})
	}

	t.Run("empty secret", func(t *testing.T) {
		t.Setenv(EnvSecret, "")
		if cfg := ConfigFromEnv(); cfg.Secret != nil {
			t.Errorf("Secret = %q, want nil", cfg.Secret)
		}
	})
}

func TestGetSession(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want sessionState
	}{
		{"locked", Config{}, sessionState{Mode: ModePassword}},
		{"password", Config{Password: testPassword}, sessionState{Mode: ModePassword, PasswordConfigured: true}},
		{"off", Config{Mode: "off", Password: "ignored"}, sessionState{Mode: ModeOff, Authenticated: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestServer(t, tt.cfg)
			w := s.do(http.MethodGet, "/console/api/session", "")
			assertJSON(t, w, http.StatusOK)
			if got := decodeState(t, w); got != tt.want {
				t.Errorf("state = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLogin(t *testing.T) {
	s := passwordServer(t)

	w := s.login("wrong")
	assertJSON(t, w, http.StatusUnauthorized)
	if e := decodeError(t, w); e.Code != "invalid_password" || e.Error != "wrong password" {
		t.Errorf("error = %+v", e)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Errorf("wrong password set cookies: %v", w.Result().Cookies())
	}

	w = s.login(testPassword)
	assertJSON(t, w, http.StatusOK)
	if st := decodeState(t, w); st != (sessionState{Mode: ModePassword, Authenticated: true, PasswordConfigured: true}) {
		t.Errorf("state = %+v", st)
	}
	ck := sessionCookie(t, w)
	if !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" || ck.MaxAge != 43200 || ck.Secure {
		t.Errorf("cookie = %+v", ck)
	}
	if !strings.HasPrefix(ck.Value, "v1.") {
		t.Errorf("cookie value = %q", ck.Value)
	}

	w = s.do(http.MethodGet, "/console/api/session", "", withCookie(ck))
	assertJSON(t, w, http.StatusOK)
	if st := decodeState(t, w); !st.Authenticated {
		t.Errorf("GET with cookie: state = %+v", st)
	}
	if !s.c.Authenticated(newRequest(http.MethodGet, "/api/workflows", "", withCookie(ck))) {
		t.Error("Authenticated() = false with a valid cookie")
	}
	if s.c.Authenticated(newRequest(http.MethodGet, "/api/workflows", "")) {
		t.Error("Authenticated() = true without a cookie")
	}
}

func TestLoginSecureCookie(t *testing.T) {
	tests := []struct {
		name string
		opt  reqOpt
		want bool
	}{
		{"plain http", func(*http.Request) {}, false},
		{"tls", func(r *http.Request) { r.TLS = &tls.ConnectionState{} }, true},
		{"forwarded https", withHeader("X-Forwarded-Proto", "https"), true},
		{"forwarded http", withHeader("X-Forwarded-Proto", "http"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := passwordServer(t)
			w := s.login(testPassword, tt.opt)
			if got := sessionCookie(t, w).Secure; got != tt.want {
				t.Errorf("Secure = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoginBadBody(t *testing.T) {
	s := passwordServer(t)
	for _, body := range []string{"", "not json", `{"password":` + strings.Repeat(" ", 5000) + `"x"}`} {
		w := s.do(http.MethodPost, "/console/api/session", body)
		assertJSON(t, w, http.StatusBadRequest)
	}
}

func TestInvalidSessions(t *testing.T) {
	s := passwordServer(t)
	valid := sessionCookie(t, s.login(testPassword))

	authed := func(c *Console, value string) bool {
		return c.Authenticated(newRequest(http.MethodGet, "/", "", withCookie(&http.Cookie{Name: CookieName, Value: value})))
	}
	if !authed(s.c, valid.Value) {
		t.Fatal("valid cookie rejected")
	}

	parts := strings.Split(valid.Value, ".")
	flip := func(s string) string {
		b := []byte(s)
		if b[0] == 'A' {
			b[0] = 'B'
		} else {
			b[0] = 'A'
		}
		return string(b)
	}
	exp, _ := strconv.ParseInt(parts[1], 10, 64)
	tampered := map[string]string{
		"mac":         strings.Join([]string{parts[0], parts[1], parts[2], flip(parts[3])}, "."),
		"expiry":      strings.Join([]string{parts[0], strconv.FormatInt(exp+86400, 10), parts[2], parts[3]}, "."),
		"nonce":       strings.Join([]string{parts[0], parts[1], "00000000000000000000000000000000", parts[3]}, "."),
		"version":     strings.Join([]string{"v2", parts[1], parts[2], parts[3]}, "."),
		"extra part":  valid.Value + ".x",
		"empty":       "",
		"garbage":     "hello",
		"missing mac": strings.Join(parts[:3], ".") + ".",
	}
	for name, v := range tampered {
		if authed(s.c, v) {
			t.Errorf("%s: tampered cookie accepted", name)
		}
	}

	// Different secret, same password.
	other := newTestServer(t, Config{Password: testPassword, Secret: []byte("another-secret")})
	if authed(other.c, valid.Value) {
		t.Error("cookie accepted by a console with a different secret")
	}

	// Same secret, password changed.
	changed := newTestServer(t, Config{Password: "new password", Secret: []byte("test-secret")})
	if authed(changed.c, valid.Value) {
		t.Error("cookie accepted after the password changed")
	}

	// Same config again (e.g. a restart with a fixed secret) still accepts it.
	same := newTestServer(t, Config{Password: testPassword, Secret: []byte("test-secret")})
	if !authed(same.c, valid.Value) {
		t.Error("cookie rejected by an identically configured console")
	}

	// Expiry.
	s.clock.Advance(12*time.Hour - time.Second)
	if !authed(s.c, valid.Value) {
		t.Error("cookie rejected before expiry")
	}
	s.clock.Advance(time.Second)
	if authed(s.c, valid.Value) {
		t.Error("expired cookie accepted")
	}
}

func TestRandomSecretPerConsole(t *testing.T) {
	a := New(Config{Password: testPassword, Assets: testAssets()})
	b := New(Config{Password: testPassword, Assets: testAssets()})
	value, err := a.newSession(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !a.verifySession(value) {
		t.Fatal("console rejected its own session")
	}
	if b.verifySession(value) {
		t.Error("session accepted by a console with a different random secret")
	}
}

func TestLogout(t *testing.T) {
	s := passwordServer(t)
	ck := sessionCookie(t, s.login(testPassword))

	w := s.do(http.MethodDelete, "/console/api/session", "", withCookie(ck))
	assertJSON(t, w, http.StatusOK)
	if st := decodeState(t, w); st.Authenticated || !st.PasswordConfigured {
		t.Errorf("state = %+v", st)
	}
	cleared := sessionCookie(t, w)
	if cleared.MaxAge >= 0 || cleared.Value != "" || cleared.Path != "/" {
		t.Errorf("cleared cookie = %+v", cleared)
	}

	off := newTestServer(t, Config{Mode: "off"})
	w = off.do(http.MethodDelete, "/console/api/session", "")
	assertJSON(t, w, http.StatusOK)
	if st := decodeState(t, w); !st.Authenticated || st.Mode != ModeOff {
		t.Errorf("off mode logout state = %+v", st)
	}
}

func TestLockedMode(t *testing.T) {
	s := newTestServer(t, Config{Mode: "password"})
	w := s.login("")
	assertJSON(t, w, http.StatusServiceUnavailable)
	e := decodeError(t, w)
	if e.Code != "console_locked" || e.Error != "console locked: set GOFLOW_CONSOLE_PASSWORD to enable the console" {
		t.Errorf("error = %+v", e)
	}
	if s.c.Authenticated(newRequest(http.MethodGet, "/", "")) {
		t.Error("Authenticated() = true in locked mode")
	}

	// A session minted while a password was set is useless once it is removed.
	withPW := newTestServer(t, Config{Password: testPassword, Secret: []byte("k")})
	ck := sessionCookie(t, withPW.login(testPassword))
	locked := newTestServer(t, Config{Secret: []byte("k")})
	if locked.c.Authenticated(newRequest(http.MethodGet, "/", "", withCookie(ck))) {
		t.Error("Authenticated() = true in locked mode with a cookie")
	}
}

func TestOffMode(t *testing.T) {
	s := newTestServer(t, Config{Mode: " Off "})
	if s.c.Mode() != ModeOff {
		t.Fatalf("Mode() = %q", s.c.Mode())
	}
	if !s.c.Authenticated(newRequest(http.MethodGet, "/", "")) {
		t.Error("Authenticated() = false in off mode")
	}
	w := s.login("anything")
	assertJSON(t, w, http.StatusOK)
	if st := decodeState(t, w); st != (sessionState{Mode: ModeOff, Authenticated: true}) {
		t.Errorf("state = %+v", st)
	}
	if len(w.Result().Cookies()) != 0 {
		t.Error("off mode login set a cookie")
	}
}

func TestRateLimit(t *testing.T) {
	s := passwordServer(t)
	attacker := withRemote("198.51.100.7:5555")

	for i := 0; i < DefaultMaxAttempts; i++ {
		if w := s.login("wrong", attacker); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d", i+1, w.Code)
		}
		s.clock.Advance(time.Second)
	}

	w := s.login(testPassword, attacker)
	assertJSON(t, w, http.StatusTooManyRequests)
	if e := decodeError(t, w); e.Code != "rate_limited" || e.Error != "too many attempts; try again later" {
		t.Errorf("error = %+v", e)
	}
	retry, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || retry <= 0 || retry > int(DefaultAttemptWindow/time.Second) {
		t.Errorf("Retry-After = %q", w.Header().Get("Retry-After"))
	}
	if len(w.Result().Cookies()) != 0 {
		t.Error("rate limited login set a cookie")
	}

	// Another IP is unaffected.
	if w := s.login(testPassword, withRemote("203.0.113.9:1")); w.Code != http.StatusOK {
		t.Errorf("other IP: status %d", w.Code)
	}

	// Once the window has passed, the attacker IP may try again.
	s.clock.Advance(DefaultAttemptWindow)
	if w := s.login(testPassword, attacker); w.Code != http.StatusOK {
		t.Errorf("after window: status %d; body=%s", w.Code, w.Body.String())
	}
}

func TestRateLimitResetOnSuccess(t *testing.T) {
	s := passwordServer(t)
	for i := 0; i < DefaultMaxAttempts-1; i++ {
		s.login("wrong")
	}
	if w := s.login(testPassword); w.Code != http.StatusOK {
		t.Fatalf("login: status %d", w.Code)
	}
	// The counter was reset, so a full set of failures is allowed again.
	for i := 0; i < DefaultMaxAttempts; i++ {
		if w := s.login("wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d after reset: status %d", i+1, w.Code)
		}
	}
	if w := s.login(testPassword); w.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", w.Code)
	}
}

func TestRateLimitConfigurable(t *testing.T) {
	s := newTestServer(t, Config{Password: testPassword, MaxAttempts: 2, AttemptWindow: time.Minute})
	s.login("a")
	s.login("b")
	w := s.login(testPassword)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("status %d Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	s.clock.Advance(time.Minute)
	if w := s.login(testPassword); w.Code != http.StatusOK {
		t.Fatalf("after window: status %d", w.Code)
	}
}

func TestRateLimitProxyHeaders(t *testing.T) {
	xff := func(ip string) reqOpt { return withHeader("X-Forwarded-For", ip+", 10.0.0.1") }

	// Untrusted: X-Forwarded-For is ignored, so rotating it does not help.
	s := passwordServer(t)
	for i := 0; i < DefaultMaxAttempts; i++ {
		s.login("wrong", xff(fmt.Sprintf("10.1.1.%d", i)))
	}
	if w := s.login(testPassword, xff("10.9.9.9")); w.Code != http.StatusTooManyRequests {
		t.Errorf("untrusted proxy headers: status %d, want 429", w.Code)
	}

	// Trusted: clients are keyed by the first X-Forwarded-For entry.
	s = newTestServer(t, Config{Password: testPassword, TrustProxyHeaders: true})
	for i := 0; i < DefaultMaxAttempts; i++ {
		s.login("wrong", xff("10.1.1.1"))
	}
	if w := s.login(testPassword, xff("10.1.1.1")); w.Code != http.StatusTooManyRequests {
		t.Errorf("same forwarded client: status %d, want 429", w.Code)
	}
	if w := s.login(testPassword, xff("10.2.2.2")); w.Code != http.StatusOK {
		t.Errorf("different forwarded client: status %d, want 200", w.Code)
	}
}

func TestLimiterBounded(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newLimiter(5, time.Minute, 3)
	for i := 0; i < 10; i++ {
		l.fail(fmt.Sprintf("ip%d", i), now.Add(time.Duration(i)*time.Second))
	}
	if n := l.len(); n != 3 {
		t.Errorf("tracked IPs = %d, want 3", n)
	}
	// Expired entries are pruned.
	l.blocked("x", now.Add(time.Hour))
	if n := l.len(); n != 0 {
		t.Errorf("tracked IPs after expiry = %d, want 0", n)
	}
}

func TestCSRF(t *testing.T) {
	s := passwordServer(t)

	for _, origin := range []string{"https://evil.example.com", "null", "https://goflow.example.com:8443"} {
		w := s.login(testPassword, withHeader("Origin", origin))
		assertJSON(t, w, http.StatusForbidden)
		if len(w.Result().Cookies()) != 0 {
			t.Errorf("origin %q: cross-origin login set a cookie", origin)
		}
		w = s.do(http.MethodDelete, "/console/api/session", "", withHeader("Origin", origin))
		assertJSON(t, w, http.StatusForbidden)
	}

	for _, origin := range []string{"https://goflow.example.com", "http://goflow.example.com"} {
		if w := s.login(testPassword, withHeader("Origin", origin)); w.Code != http.StatusOK {
			t.Errorf("origin %q: status %d", origin, w.Code)
		}
	}
	if w := s.do(http.MethodDelete, "/console/api/session", "", withHeader("Origin", "https://goflow.example.com")); w.Code != http.StatusOK {
		t.Errorf("same-origin DELETE: status %d", w.Code)
	}
}

func TestSessionMethodNotAllowed(t *testing.T) {
	s := passwordServer(t)
	w := s.do(http.MethodPut, "/console/api/session", "{}")
	assertJSON(t, w, http.StatusMethodNotAllowed)
	if allow := w.Header().Get("Allow"); allow != "GET, POST, DELETE" {
		t.Errorf("Allow = %q", allow)
	}
}

func TestStatic(t *testing.T) {
	s := passwordServer(t)

	t.Run("redirect", func(t *testing.T) {
		w := s.do(http.MethodGet, "/console", "")
		if w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/console/" {
			t.Errorf("status %d Location %q", w.Code, w.Header().Get("Location"))
		}
		w = s.do(http.MethodGet, "/console?x=1", "")
		if w.Header().Get("Location") != "/console/?x=1" {
			t.Errorf("Location %q", w.Header().Get("Location"))
		}
	})

	assertIndex := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusOK || w.Body.String() != indexHTML {
			t.Fatalf("status %d body %q", w.Code, w.Body.String())
		}
		h := w.Header()
		want := map[string]string{
			"Content-Type":            "text/html; charset=utf-8",
			"Cache-Control":           "no-cache",
			"Content-Security-Policy": contentSecurityPolicy,
			"X-Content-Type-Options":  "nosniff",
			"X-Frame-Options":         "DENY",
			"Referrer-Policy":         "same-origin",
		}
		for k, v := range want {
			if got := h.Get(k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
	}

	t.Run("index", func(t *testing.T) { assertIndex(t, s.do(http.MethodGet, "/console/", "")) })
	t.Run("index.html", func(t *testing.T) { assertIndex(t, s.do(http.MethodGet, "/console/index.html", "")) })
	t.Run("spa fallback", func(t *testing.T) {
		assertIndex(t, s.do(http.MethodGet, "/console/traces/abc123", ""))
		assertIndex(t, s.do(http.MethodGet, "/console/workflows/", ""))
		assertIndex(t, s.do(http.MethodGet, "/console/assets", ""))
	})

	t.Run("hashed asset", func(t *testing.T) {
		w := s.do(http.MethodGet, "/console/assets/app-abc123.js", "")
		if w.Code != http.StatusOK || w.Body.String() != appJS {
			t.Fatalf("status %d body %q", w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Errorf("Content-Type = %q", ct)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("Cache-Control = %q", cc)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Error("missing nosniff")
		}
		if w.Header().Get("Content-Security-Policy") != "" {
			t.Error("CSP set on a non-HTML response")
		}
	})

	t.Run("root file", func(t *testing.T) {
		w := s.do(http.MethodGet, "/console/favicon.svg", "")
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" ||
			w.Header().Get("Cache-Control") != "public, max-age=3600" {
			t.Errorf("status %d headers %v", w.Code, w.Header())
		}
	})

	t.Run("not found", func(t *testing.T) {
		for _, p := range []string{
			"/console/assets/missing.js",
			"/console/foo.png",
			"/console/._index.html",
			"/console/assets/._app-abc123.js",
			"/console/.env",
			"/console/assets/.hidden/style.css",
			"/console/traces/.secret",
		} {
			if w := s.do(http.MethodGet, p, ""); w.Code != http.StatusNotFound {
				t.Errorf("%s: status %d, want 404", p, w.Code)
			}
		}
	})

	t.Run("api not found", func(t *testing.T) {
		for _, p := range []string{"/console/api/unknown", "/console/api", "/console/api/session/x"} {
			w := s.do(http.MethodGet, p, "")
			assertJSON(t, w, http.StatusNotFound)
			if e := decodeError(t, w); e.Error != "not found" {
				t.Errorf("%s: body %q", p, w.Body.String())
			}
		}
	})

	t.Run("method not allowed", func(t *testing.T) {
		for _, p := range []string{"/console/", "/console/assets/app-abc123.js", "/console/traces/x"} {
			w := s.do(http.MethodPost, p, "{}")
			if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s: status %d Allow %q", p, w.Code, w.Header().Get("Allow"))
			}
		}
	})

	t.Run("head", func(t *testing.T) {
		w := s.do(http.MethodHead, "/console/assets/app-abc123.js", "")
		if w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Errorf("status %d body len %d", w.Code, w.Body.Len())
		}
		if w.Header().Get("Content-Length") != strconv.Itoa(len(appJS)) {
			t.Errorf("Content-Length = %q", w.Header().Get("Content-Length"))
		}
	})

	t.Run("etag revalidation", func(t *testing.T) {
		etag := s.do(http.MethodGet, "/console/", "").Header().Get("ETag")
		if etag == "" {
			t.Fatal("no ETag")
		}
		if w := s.do(http.MethodGet, "/console/", "", withHeader("If-None-Match", etag)); w.Code != http.StatusNotModified {
			t.Errorf("status %d, want 304", w.Code)
		}
	})

	t.Run("outside prefix", func(t *testing.T) {
		if w := s.do(http.MethodGet, "/other", ""); w.Code != http.StatusNotFound {
			t.Errorf("status %d", w.Code)
		}
	})
}

func TestCustomPrefix(t *testing.T) {
	s := newTestServer(t, Config{Password: testPassword, Prefix: "/admin/ui/"})
	if w := s.do(http.MethodGet, "/admin/ui", ""); w.Header().Get("Location") != "/admin/ui/" {
		t.Errorf("Location %q", w.Header().Get("Location"))
	}
	if w := s.do(http.MethodGet, "/admin/ui/api/session", ""); w.Code != http.StatusOK {
		t.Errorf("session status %d", w.Code)
	}
	if w := s.do(http.MethodGet, "/admin/ui/x", ""); w.Code != http.StatusOK || w.Body.String() != indexHTML {
		t.Errorf("index status %d", w.Code)
	}
}

func TestMountedOnMux(t *testing.T) {
	c := New(Config{Password: testPassword, Assets: testAssets()})
	mux := http.NewServeMux()
	mux.Handle("/console/", c.Handler())
	mux.Handle("/console", c.Handler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/console")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != indexHTML || resp.Request.URL.Path != "/console/" {
		t.Errorf("status %d path %q body %q", resp.StatusCode, resp.Request.URL.Path, body)
	}
}

func TestConcurrentLogins(t *testing.T) {
	s := passwordServer(t)
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			ip := withRemote(fmt.Sprintf("10.0.0.%d:1", g))
			for i := 0; i < 10; i++ {
				pw := testPassword
				if i%3 == 0 {
					pw = "wrong"
				}
				w := s.login(pw, ip)
				switch {
				case pw == testPassword && w.Code != http.StatusOK:
					errs <- fmt.Errorf("goroutine %d: login status %d", g, w.Code)
					return
				case pw == testPassword:
					ck := w.Result().Cookies()[0]
					if !s.c.Authenticated(newRequest(http.MethodGet, "/", "", withCookie(ck))) {
						errs <- fmt.Errorf("goroutine %d: fresh cookie rejected", g)
						return
					}
				}
				s.do(http.MethodGet, "/console/", "")
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestEmbeddedAssets(t *testing.T) {
	c := New(Config{Password: testPassword})
	w := httptest.NewRecorder()
	c.Handler().ServeHTTP(w, newRequest(http.MethodGet, "/console/", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(w.Body.String(), `id="root"`) {
		t.Errorf("embedded index.html lacks the root element: %q", w.Body.String())
	}

	// AppleDouble files that may have been embedded are never served.
	w = httptest.NewRecorder()
	c.Handler().ServeHTTP(w, newRequest(http.MethodGet, "/console/._index.html", ""))
	if w.Code != http.StatusNotFound {
		t.Errorf("._index.html: status %d", w.Code)
	}

	// Handler is the convenience wrapper.
	w = httptest.NewRecorder()
	Handler(Config{Mode: "off"}).ServeHTTP(w, newRequest(http.MethodGet, "/console/api/session", ""))
	if st := decodeState(t, w); st.Mode != ModeOff {
		t.Errorf("Handler() state = %+v", st)
	}
}
