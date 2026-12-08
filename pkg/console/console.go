package console

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

// Authentication modes.
const (
	// ModePassword requires signing in with the configured password.
	ModePassword = "password"
	// ModeOff disables authentication entirely.
	ModeOff = "off"
)

// Environment variables read by [ConfigFromEnv].
const (
	EnvAuth     = "GOFLOW_CONSOLE_AUTH"
	EnvPassword = "GOFLOW_CONSOLE_PASSWORD"
	EnvSecret   = "GOFLOW_CONSOLE_SECRET"
)

// Defaults applied by [New] to zero-valued [Config] fields.
const (
	DefaultPrefix        = "/console"
	DefaultSessionTTL    = 12 * time.Hour
	DefaultMaxAttempts   = 5
	DefaultAttemptWindow = 15 * time.Minute
)

// CookieName is the name of the console session cookie.
const CookieName = "goflow_console"

// maxTrackedIPs caps the memory used by the login rate limiter.
const maxTrackedIPs = 10000

// Config configures a [Console].
type Config struct {
	// Mode is "password" (default when empty) or "off". Read from
	// GOFLOW_CONSOLE_AUTH by ConfigFromEnv. Only the exact word "off"
	// (case-insensitive, surrounding space ignored) disables authentication;
	// any other value means "password".
	Mode string
	// Password for password mode (GOFLOW_CONSOLE_PASSWORD). Empty in password
	// mode means the console is locked.
	Password string
	// Secret signs session cookies (GOFLOW_CONSOLE_SECRET). Empty means 32
	// random bytes generated per process.
	Secret []byte
	// Prefix is where the console is mounted. Default "/console".
	Prefix string
	// SessionTTL is the lifetime of a session cookie. Default 12h.
	SessionTTL time.Duration
	// Assets overrides the embedded UI build. It must be rooted at the dist
	// contents (index.html at its root). Intended for tests.
	Assets fs.FS
	// Now returns the current time. Optional; defaults to time.Now.
	Now func() time.Time
	// TrustProxyHeaders makes the login rate limiter key clients by the first
	// X-Forwarded-For entry instead of the connection's remote address. Enable
	// it only behind a reverse proxy that sets that header.
	TrustProxyHeaders bool
	// MaxAttempts is the number of failed sign-ins allowed per client IP per
	// AttemptWindow. Default 5.
	MaxAttempts int
	// AttemptWindow is the rate-limit window for failed sign-ins. Default 15m.
	AttemptWindow time.Duration
}

// ConfigFromEnv returns a Config populated from GOFLOW_CONSOLE_AUTH,
// GOFLOW_CONSOLE_PASSWORD and GOFLOW_CONSOLE_SECRET. Other fields are left at
// their zero values, so [New] applies the defaults.
func ConfigFromEnv() Config {
	cfg := Config{
		Mode:     os.Getenv(EnvAuth),
		Password: os.Getenv(EnvPassword),
	}
	if s := os.Getenv(EnvSecret); s != "" {
		cfg.Secret = []byte(s)
	}
	return cfg
}

// Console serves the GoFlow Console UI and its session API. Create one with
// [New]; it is safe for concurrent use.
type Console struct {
	mode       string
	password   string
	pwDigest   [sha256.Size]byte
	macKey     []byte
	prefix     string // e.g. "/console"; "" when mounted at the root
	base       string // prefix + "/"
	ttl        time.Duration
	assets     fs.FS
	now        func() time.Time
	trustProxy bool
	limiter    *limiter
	etags      sync.Map // asset path -> ETag
}

// New returns a Console for cfg, applying defaults to zero-valued fields.
func New(cfg Config) *Console {
	c := &Console{
		mode:       normaliseMode(cfg.Mode),
		password:   cfg.Password,
		prefix:     normalisePrefix(cfg.Prefix),
		ttl:        cfg.SessionTTL,
		assets:     cfg.Assets,
		now:        cfg.Now,
		trustProxy: cfg.TrustProxyHeaders,
	}
	c.base = c.prefix + "/"
	if c.ttl <= 0 {
		c.ttl = DefaultSessionTTL
	}
	if c.assets == nil {
		c.assets = embeddedAssets()
	}
	if c.now == nil {
		c.now = time.Now
	}

	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}
	window := cfg.AttemptWindow
	if window <= 0 {
		window = DefaultAttemptWindow
	}
	c.limiter = newLimiter(maxAttempts, window, maxTrackedIPs)

	secret := cfg.Secret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			panic("console: generating session secret: " + err.Error())
		}
	}
	// Bind the session MAC to the password so that changing the password
	// invalidates every outstanding session.
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("goflow-console-session:" + c.password))
	c.macKey = m.Sum(nil)
	c.pwDigest = sha256.Sum256([]byte(c.password))

	switch {
	case c.mode == ModeOff:
		log.Printf("goflow: console authentication is OFF (%s=off); anyone who can reach %s can operate this server", EnvAuth, c.base)
	case c.password == "":
		log.Printf("goflow: console is locked: set %s to enable the console", EnvPassword)
	}
	return c
}

// Handler returns New(cfg).Handler().
func Handler(cfg Config) http.Handler {
	return New(cfg).Handler()
}

// Mode reports the normalised authentication mode: [ModePassword] or [ModeOff].
func (c *Console) Mode() string { return c.mode }

// locked reports whether the console is in password mode with no password.
func (c *Console) locked() bool {
	return c.mode == ModePassword && c.password == ""
}

// Handler returns the http.Handler serving everything under the prefix. It
// expects full request paths, so mount it without stripping the prefix:
//
//	mux.Handle("/console/", c.Handler())
//	mux.Handle("/console", c.Handler())
func (c *Console) Handler() http.Handler {
	return http.HandlerFunc(c.serveHTTP)
}

func (c *Console) serveHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if c.prefix != "" && p == c.prefix {
		target := c.base
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		code := http.StatusPermanentRedirect
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			code = http.StatusMovedPermanently
		}
		http.Redirect(w, r, target, code)
		return
	}
	if !strings.HasPrefix(p, c.base) {
		http.NotFound(w, r)
		return
	}

	// Relative path below the prefix, cleaned, without a leading slash.
	rel := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(p, c.base)), "/")

	switch {
	case rel == "api/session":
		c.serveSession(w, r)
	case rel == "api" || strings.HasPrefix(rel, "api/"):
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
	default:
		c.serveStatic(w, r, rel)
	}
}

// normaliseMode maps a configured mode to ModePassword or ModeOff.
func normaliseMode(mode string) string {
	switch m := strings.ToLower(strings.TrimSpace(mode)); m {
	case ModeOff:
		return ModeOff
	case "", ModePassword:
		return ModePassword
	default:
		log.Printf("goflow: unknown %s value %q; using %q mode", EnvAuth, mode, ModePassword)
		return ModePassword
	}
}

// normalisePrefix returns the prefix with a leading slash and no trailing
// slash; "" means the console is mounted at the root.
func normalisePrefix(prefix string) string {
	if strings.TrimSpace(prefix) == "" {
		return DefaultPrefix
	}
	p := path.Clean("/" + strings.TrimSpace(prefix))
	if p == "/" {
		return ""
	}
	return p
}
