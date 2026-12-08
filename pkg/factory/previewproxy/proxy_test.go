package previewproxy

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type env struct {
	proxy  *Proxy
	auth   *MemoryAuthorizer
	srv    *httptest.Server
	seen   []*http.Request
	mu     sync.Mutex
	access map[string]Access
	now    time.Time
}

func newEnv(t *testing.T) *env {
	e := &env{access: map[string]Access{"alice": AccessFull, "bob": AccessApp}, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.seen = append(e.seen, r.Clone(context.Background()))
		e.mu.Unlock()
		io.WriteString(w, "app:"+r.URL.Path)
	}))
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL)
	e.auth = &MemoryAuthorizer{Allow: func(p, s string) Access {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.access[p]
	}, Now: func() time.Time { return e.now }}
	e.proxy = &Proxy{Authorizer: e.auth, Key: []byte(strings.Repeat("k", 32)), AuthTTL: time.Nanosecond,
		Now: func() time.Time { return e.now },
		Router: RouterFunc(func(_ context.Context, stack string) (*Target, error) {
			if stack != "preview-gf-m1" {
				return nil, io.EOF
			}
			return &Target{URL: u, Headers: map[string]string{"X-Code-Token": "per-stack-secret"}}, nil
		})}
	e.srv = httptest.NewTLSServer(e.proxy)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	c := *e.srv.Client() // a copy: Client() returns one shared client
	c.Jar = jar
	return &c
}

func TestTicketExchangeAndProxy(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	tk, _ := e.auth.Issue("alice", "preview-gf-m1", AccessFull)
	resp, err := c.Get(e.srv.URL + "/s/preview-gf-m1/dashboard?x=1&" + TicketParam + "=" + tk)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "app:/dashboard" {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	// The redirect dropped the ticket; the upstream never saw it, nor the
	// proxy cookie, and got the injected credential.
	e.mu.Lock()
	last := e.seen[len(e.seen)-1]
	e.mu.Unlock()
	if strings.Contains(last.URL.RawQuery, TicketParam) || last.URL.Query().Get("x") != "1" {
		t.Fatalf("upstream query %q", last.URL.RawQuery)
	}
	if strings.Contains(last.Header.Get("Cookie"), CookieName) || last.Header.Get("X-Code-Token") != "per-stack-secret" {
		t.Fatalf("upstream headers %v", last.Header)
	}
	// The cookie works again; the ticket does not.
	resp, _ = c.Get(e.srv.URL + "/s/preview-gf-m1/code/")
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("second request %d", resp.StatusCode)
	}
	fresh := e.client()
	resp, _ = fresh.Get(e.srv.URL + "/s/preview-gf-m1/?" + TicketParam + "=" + tk)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("spent ticket: %d", resp.StatusCode)
	}
	// The cookie is for one stack only.
	resp, _ = c.Get(e.srv.URL + "/s/preview-other/")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("other stack: %d", resp.StatusCode)
	}
	// Revoked access applies at once (no long cache).
	e.mu.Lock()
	e.access["alice"] = AccessNone
	e.mu.Unlock()
	e.now = e.now.Add(time.Second)
	resp, _ = c.Get(e.srv.URL + "/s/preview-gf-m1/")
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("revoked: %d", resp.StatusCode)
	}
}

func TestCookieAttributesAndExpiry(t *testing.T) {
	e := newEnv(t)
	cc := *e.srv.Client()
	c := &cc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	tk, _ := e.auth.Issue("alice", "preview-gf-m1", AccessFull)
	resp, err := c.Get(e.srv.URL + "/s/preview-gf-m1/?" + TicketParam + "=" + tk)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || strings.Contains(resp.Header.Get("Location"), TicketParam) {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	sc := resp.Header.Get("Set-Cookie")
	for _, want := range []string{CookieName + "=", "Path=/", "Secure", "HttpOnly", "SameSite=Lax"} {
		if !strings.Contains(sc, want) {
			t.Fatalf("cookie %q lacks %s", sc, want)
		}
	}
	if strings.Contains(sc, "Domain=") {
		t.Fatal("__Host- cookie with a Domain")
	}
	// Tampered cookie.
	cookie := resp.Cookies()[0]
	req, _ := http.NewRequest("GET", e.srv.URL+"/s/preview-gf-m1/", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: cookie.Value[:len(cookie.Value)-2] + "xx"})
	resp, _ = c.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tampered: %d", resp.StatusCode)
	}
	// Expired cookie.
	e.now = e.now.Add(9 * time.Hour)
	req, _ = http.NewRequest("GET", e.srv.URL+"/s/preview-gf-m1/", nil)
	req.AddCookie(cookie)
	resp, _ = c.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired: %d", resp.StatusCode)
	}
}

func TestTicketExpiryAndAppAccess(t *testing.T) {
	e := newEnv(t)
	tk, _ := e.auth.Issue("bob", "preview-gf-m1", AccessApp)
	e.now = e.now.Add(61 * time.Second)
	resp, _ := e.client().Get(e.srv.URL + "/s/preview-gf-m1/?" + TicketParam + "=" + tk)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expired ticket: %d", resp.StatusCode)
	}
	tk, _ = e.auth.Issue("bob", "preview-gf-m1", AccessApp)
	c := e.client()
	resp, _ = c.Get(e.srv.URL + "/s/preview-gf-m1/?" + TicketParam + "=" + tk)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("app access: %d", resp.StatusCode)
	}
	for _, p := range []string{"/s/preview-gf-m1/browser/vnc.html", "/s/preview-gf-m1/code/"} {
		resp, _ = c.Get(e.srv.URL + p)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s for app access: %d", p, resp.StatusCode)
		}
	}
	// A ticket for one stack does not open another.
	tk, _ = e.auth.Issue("alice", "preview-gf-m2", AccessFull)
	resp, _ = e.client().Get(e.srv.URL + "/s/preview-gf-m1/?" + TicketParam + "=" + tk)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign ticket: %d", resp.StatusCode)
	}
}

func TestHostAndPathChecks(t *testing.T) {
	e := newEnv(t)
	e.proxy.Host = "preview.example.com"
	resp, _ := e.client().Get(e.srv.URL + "/s/preview-gf-m1/")
	resp.Body.Close()
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("wrong host: %d", resp.StatusCode)
	}
	e.proxy.Host = ""
	for _, p := range []string{"/", "/s/", "/s/UPPER/", "/s/../etc"} {
		resp, _ = e.client().Get(e.srv.URL + p)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
	short := &Proxy{Key: []byte("short")}
	rec := httptest.NewRecorder()
	short.ServeHTTP(rec, httptest.NewRequest("GET", "/s/x/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("short key: %d", rec.Code)
	}
}
