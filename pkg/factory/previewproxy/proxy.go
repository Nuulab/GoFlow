// Package previewproxy is the authenticating reverse proxy in front of every
// preview stack. It is the only way into a preview.
//
// A person arrives at https://preview.<domain>/s/<stack>/...?goflow_ticket=T
// with a single-use ticket (60 seconds) that the control plane minted when
// they pressed Open preview. The proxy:
//
//  1. redeems the ticket with the Authorizer (single use, for that stack),
//  2. sets its own cookie, __Host-goflow_preview (Secure, HttpOnly,
//     SameSite=Lax, Path=/, HMAC-signed, naming the person, the stack, the
//     access level and an expiry), good for that one stack,
//  3. redirects to the same URL without the ticket, so it never stays in
//     the address bar, the history or a Referer;
//  4. on every request, verifies the cookie, asks the Authorizer whether the
//     person may still open the stack (cached briefly), refuses the browser
//     and code views to "app"-only access, strips its own cookie and any
//     client credentials, injects the stack's per-stack credentials (the
//     VNC password, the code view's token) and proxies to the stack's edge
//     with httputil.ReverseProxy (WebSockets included).
//
// The control plane's session cookie is never sent here: the proxy lives on
// its own origin. No sandbox reaches a preview.
package previewproxy

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// CookieName is the proxy's own cookie. The __Host- prefix makes the browser
// require Secure, Path=/ and no Domain.
const CookieName = "__Host-goflow_preview"

// TicketParam is the query parameter carrying the single-use ticket.
const TicketParam = "goflow_ticket"

// Access is what a person may use in a stack.
type Access string

const (
	AccessNone Access = ""
	AccessApp  Access = "app"  // the application only (read-level people)
	AccessFull Access = "full" // also the browser-in-the-box and the code view
)

// Grant is a redeemed ticket.
type Grant struct {
	Person string `json:"person"`
	Stack  string `json:"stack"`
	Access Access `json:"access"`
}

// ErrDenied is returned by an Authorizer that refuses.
var ErrDenied = errors.New("previewproxy: not allowed")

// Authorizer is the control plane's side.
type Authorizer interface {
	// Redeem exchanges a single-use ticket for a grant on stack. A spent,
	// expired or foreign ticket is an error.
	Redeem(ctx context.Context, stack, ticket string) (Grant, error)
	// Authorize says what person may do in stack now (AccessNone or an
	// error refuses).
	Authorize(ctx context.Context, person, stack string) (Access, error)
}

// Target is where a stack's edge listens and what to inject.
type Target struct {
	URL     *url.URL
	Headers map[string]string
}

// Router finds a stack's edge.
type Router interface {
	Route(ctx context.Context, stack string) (*Target, error)
}

// RouterFunc adapts a function (for example preview.Manager.Edge) to Router.
type RouterFunc func(ctx context.Context, stack string) (*Target, error)

// Route implements Router.
func (f RouterFunc) Route(ctx context.Context, stack string) (*Target, error) { return f(ctx, stack) }

// Proxy is the preview proxy.
type Proxy struct {
	// Host is the proxy's host name ("preview.example.com"); requests for
	// any other Host are refused. Empty: any.
	Host       string
	Authorizer Authorizer
	Router     Router
	// Key signs cookies (at least 32 bytes).
	Key []byte
	// CookieTTL bounds a cookie (8h); AuthTTL caches Authorize (30s).
	CookieTTL time.Duration
	AuthTTL   time.Duration
	// FullPrefixes are paths needing AccessFull ("/browser/", "/code/").
	FullPrefixes []string
	// Transport for upstream requests (optional).
	Transport http.RoundTripper
	Now       func() time.Time

	mu    sync.Mutex
	cache map[string]cachedAuth
	rp    *httputil.ReverseProxy
	once  sync.Once
}

type cachedAuth struct {
	access Access
	until  time.Time
}

var reStack = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func (p *Proxy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

type ctxKey struct{}

type routed struct {
	target *Target
	rest   string
}

func (p *Proxy) init() {
	p.rp = &httputil.ReverseProxy{
		Transport:     p.Transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			rt := pr.In.Context().Value(ctxKey{}).(*routed)
			pr.SetURL(rt.target.URL)
			pr.Out.URL.Path = singleJoin(rt.target.URL.Path, rt.rest)
			pr.Out.URL.RawPath = ""
			pr.Out.Host = rt.target.URL.Host
			pr.SetXForwarded()
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
			for _, c := range pr.In.Cookies() {
				if c.Name != CookieName {
					pr.Out.AddCookie(c)
				}
			}
			for k, v := range rt.target.Headers {
				pr.Out.Header.Set(k, v)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Set("Referrer-Policy", "no-referrer")
			resp.Header.Set("X-Content-Type-Options", "nosniff")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "the preview is not reachable", http.StatusBadGateway)
		},
	}
}

func singleJoin(a, b string) string {
	if a == "" {
		a = "/"
	}
	return strings.TrimRight(a, "/") + "/" + strings.TrimLeft(b, "/")
}

// ServeHTTP implements http.Handler.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.once.Do(p.init)
	ctx, span := trace.Start(r.Context(), trace.KindInternal, "previewproxy.request")
	status := http.StatusOK
	defer func() { span.SetAttr("status", status); span.End(nil) }()
	refuse := func(code int, msg string) {
		status = code
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, msg, code)
	}
	if len(p.Key) < 32 {
		refuse(http.StatusInternalServerError, "preview proxy is misconfigured")
		return
	}
	if p.Host != "" && !strings.EqualFold(stripPort(r.Host), p.Host) {
		refuse(http.StatusMisdirectedRequest, "unknown host")
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/s/")
	if !ok {
		refuse(http.StatusNotFound, "not found")
		return
	}
	stack, sub, _ := strings.Cut(rest, "/")
	if !reStack.MatchString(stack) {
		refuse(http.StatusNotFound, "not found")
		return
	}
	span.SetAttr("stack", stack)

	// Ticket exchange.
	if ticket := r.URL.Query().Get(TicketParam); ticket != "" {
		g, err := p.Authorizer.Redeem(ctx, stack, ticket)
		if err != nil || g.Stack != stack || g.Person == "" || (g.Access != AccessApp && g.Access != AccessFull) {
			refuse(http.StatusForbidden, "this preview link has expired or was already used; open the preview again")
			return
		}
		ttl := p.CookieTTL
		if ttl <= 0 {
			ttl = 8 * time.Hour
		}
		http.SetCookie(w, &http.Cookie{Name: CookieName, Value: p.sign(g, p.now().Add(ttl)), Path: "/",
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())})
		clean := *r.URL
		q := clean.Query()
		q.Del(TicketParam)
		clean.RawQuery = q.Encode()
		clean.Scheme, clean.Host = "", ""
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		status = http.StatusSeeOther
		http.Redirect(w, r, clean.String(), http.StatusSeeOther)
		return
	}

	// Cookie.
	c, err := r.Cookie(CookieName)
	if err != nil {
		refuse(http.StatusUnauthorized, "open this preview from GoFlow")
		return
	}
	g, err := p.verify(c.Value)
	if err != nil || g.Stack != stack {
		refuse(http.StatusUnauthorized, "open this preview from GoFlow")
		return
	}
	access, err := p.authorize(ctx, g.Person, stack)
	if err != nil || access == AccessNone {
		refuse(http.StatusForbidden, "you may not open this preview")
		return
	}
	if access != AccessFull || g.Access != AccessFull {
		prefixes := p.FullPrefixes
		if prefixes == nil {
			prefixes = []string{"/browser/", "/code/"}
		}
		for _, pre := range prefixes {
			if strings.HasPrefix("/"+sub, pre) || "/"+sub+"/" == pre {
				refuse(http.StatusForbidden, "the browser and code views need operate or approve access")
				return
			}
		}
	}
	t, err := p.Router.Route(ctx, stack)
	if err != nil || t == nil || t.URL == nil {
		refuse(http.StatusNotFound, "this preview is not running")
		return
	}
	cw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	p.rp.ServeHTTP(cw, r.WithContext(context.WithValue(ctx, ctxKey{}, &routed{target: t, rest: sub})))
	status = cw.status
}

func (p *Proxy) authorize(ctx context.Context, person, stack string) (Access, error) {
	ttl := p.AuthTTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	key := person + "\x00" + stack
	p.mu.Lock()
	if c, ok := p.cache[key]; ok && p.now().Before(c.until) {
		p.mu.Unlock()
		return c.access, nil
	}
	p.mu.Unlock()
	a, err := p.Authorizer.Authorize(ctx, person, stack)
	if err != nil {
		return AccessNone, err
	}
	p.mu.Lock()
	if p.cache == nil {
		p.cache = map[string]cachedAuth{}
	}
	p.cache[key] = cachedAuth{access: a, until: p.now().Add(ttl)}
	p.mu.Unlock()
	return a, nil
}

// sign encodes person|stack|access|exp with an HMAC-SHA256 tag.
func (p *Proxy) sign(g Grant, exp time.Time) string {
	payload := strings.Join([]string{g.Person, g.Stack, string(g.Access), strconv.FormatInt(exp.Unix(), 10)}, "|")
	m := hmac.New(sha256.New, p.Key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (p *Proxy) verify(v string) (Grant, error) {
	enc, tag, ok := strings.Cut(v, ".")
	if !ok {
		return Grant{}, errors.New("bad cookie")
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(enc)
	sum, err2 := base64.RawURLEncoding.DecodeString(tag)
	if err1 != nil || err2 != nil {
		return Grant{}, errors.New("bad cookie")
	}
	m := hmac.New(sha256.New, p.Key)
	m.Write(payload)
	if !hmac.Equal(m.Sum(nil), sum) {
		return Grant{}, errors.New("bad cookie signature")
	}
	f := strings.Split(string(payload), "|")
	if len(f) != 4 {
		return Grant{}, errors.New("bad cookie")
	}
	exp, err := strconv.ParseInt(f[3], 10, 64)
	if err != nil || p.now().Unix() >= exp {
		return Grant{}, errors.New("expired cookie")
	}
	return Grant{Person: f[0], Stack: f[1], Access: Access(f[2])}, nil
}

func stripPort(h string) string {
	if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h[i:], "]") {
		return h[:i]
	}
	return h
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(c int)           { s.status = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

/* ───────────────────────── in-memory authorizer ───────────────────────── */

// MemoryAuthorizer issues and redeems single-use tickets in memory and
// answers Authorize from Allow: for one-host deployments and tests. A real
// deployment asks the control plane instead.
type MemoryAuthorizer struct {
	// TicketTTL is 60s when zero.
	TicketTTL time.Duration
	// Allow says what a person may do in a stack.
	Allow func(person, stack string) Access
	Now   func() time.Time

	mu      sync.Mutex
	tickets map[string]ticket
}

type ticket struct {
	g   Grant
	exp time.Time
}

func (m *MemoryAuthorizer) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Issue mints a single-use ticket for person on stack.
func (m *MemoryAuthorizer) Issue(person, stack string, access Access) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := hex.EncodeToString(b)
	ttl := m.TicketTTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tickets == nil {
		m.tickets = map[string]ticket{}
	}
	m.tickets[t] = ticket{g: Grant{Person: person, Stack: stack, Access: access}, exp: m.now().Add(ttl)}
	return t, nil
}

// Redeem implements Authorizer: the ticket is spent whatever the outcome.
func (m *MemoryAuthorizer) Redeem(_ context.Context, stack, t string) (Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found *ticket
	var key string
	for k, v := range m.tickets {
		if subtle.ConstantTimeCompare([]byte(k), []byte(t)) == 1 {
			v := v
			found, key = &v, k
			break
		}
	}
	if found == nil {
		return Grant{}, fmt.Errorf("%w: unknown or spent ticket", ErrDenied)
	}
	delete(m.tickets, key)
	if !m.now().Before(found.exp) {
		return Grant{}, fmt.Errorf("%w: expired ticket", ErrDenied)
	}
	if found.g.Stack != stack {
		return Grant{}, fmt.Errorf("%w: ticket is for another stack", ErrDenied)
	}
	return found.g, nil
}

// Authorize implements Authorizer.
func (m *MemoryAuthorizer) Authorize(_ context.Context, person, stack string) (Access, error) {
	if m.Allow == nil {
		return AccessNone, ErrDenied
	}
	return m.Allow(person, stack), nil
}
