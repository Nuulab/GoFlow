package console

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxLoginBody bounds the size of a sign-in request body.
const maxLoginBody = 4 << 10

// cookieVersion prefixes every session cookie value.
const cookieVersion = "v1"

// sessionState is the body of every successful session API response.
type sessionState struct {
	Mode               string `json:"mode"`
	Authenticated      bool   `json:"authenticated"`
	PasswordConfigured bool   `json:"password_configured"`
}

// errorBody is the body of every session API error response.
type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

// Authenticated reports whether r may use the console: always true when
// authentication is off, otherwise true only if r carries a valid, unexpired
// session cookie. In locked mode (password mode with no password) it is
// always false.
func (c *Console) Authenticated(r *http.Request) bool {
	if c.mode == ModeOff {
		return true
	}
	if c.locked() {
		return false
	}
	ck, err := r.Cookie(CookieName)
	if err != nil {
		return false
	}
	return c.verifySession(ck.Value)
}

// HasSession reports whether r carries a valid, unexpired console session
// cookie. Unlike Authenticated it is never true in off mode or when locked, so
// an API that accepts console sessions as a credential (alongside its own API
// key) can't be opened up just by turning console auth off.
func (c *Console) HasSession(r *http.Request) bool {
	if c.mode != ModePassword || c.locked() {
		return false
	}
	ck, err := r.Cookie(CookieName)
	if err != nil {
		return false
	}
	return c.verifySession(ck.Value)
}

func (c *Console) state(authenticated bool) sessionState {
	if c.mode == ModeOff {
		authenticated = true
	}
	return sessionState{
		Mode:               c.mode,
		Authenticated:      authenticated,
		PasswordConfigured: c.mode == ModePassword && c.password != "",
	}
}

// serveSession handles /api/session.
func (c *Console) serveSession(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, c.state(c.Authenticated(r)))
	case http.MethodPost:
		if !sameOrigin(r) {
			writeForbiddenOrigin(w)
			return
		}
		c.login(w, r)
	case http.MethodDelete:
		if !sameOrigin(r) {
			writeForbiddenOrigin(w)
			return
		}
		http.SetCookie(w, c.cookie(r, "", -1))
		writeJSON(w, http.StatusOK, c.state(false))
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, errorBody{Error: "method not allowed", Code: "method_not_allowed"})
	}
}

// login handles POST /api/session.
func (c *Console) login(w http.ResponseWriter, r *http.Request) {
	if c.mode == ModeOff {
		writeJSON(w, http.StatusOK, c.state(true))
		return
	}
	if c.locked() {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{
			Error: "console locked: set " + EnvPassword + " to enable the console",
			Code:  "console_locked",
		})
		return
	}

	now := c.now()
	ip := c.clientIP(r)
	if wait, blocked := c.limiter.blocked(ip, now); blocked {
		writeRateLimited(w, wait)
		return
	}

	var body struct {
		Password string `json:"password"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody))
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid request body", Code: "bad_request"})
		return
	}

	if !c.checkPassword(body.Password) {
		if wait, blocked := c.limiter.fail(ip, now); blocked {
			writeRateLimited(w, wait)
			return
		}
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "wrong password", Code: "invalid_password"})
		return
	}

	c.limiter.reset(ip)
	value, err := c.newSession(now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "could not create session", Code: "internal"})
		return
	}
	http.SetCookie(w, c.cookie(r, value, int(c.ttl/time.Second)))
	writeJSON(w, http.StatusOK, c.state(true))
}

// checkPassword compares SHA-256 digests in constant time, so neither the
// content nor the length of the configured password leaks through timing.
func (c *Console) checkPassword(given string) bool {
	d := sha256.Sum256([]byte(given))
	return subtle.ConstantTimeCompare(d[:], c.pwDigest[:]) == 1
}

// newSession returns a signed session cookie value expiring after the TTL:
// v1.<expUnix>.<nonceHex>.<base64url(mac)>.
func (c *Console) newSession(now time.Time) (string, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	payload := cookieVersion + "." + strconv.FormatInt(now.Add(c.ttl).Unix(), 10) + "." + hex.EncodeToString(nonce)
	return payload + "." + base64.RawURLEncoding.EncodeToString(c.mac(payload)), nil
}

// verifySession reports whether value is a well-formed, correctly signed and
// unexpired session cookie value.
func (c *Console) verifySession(value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 4 || parts[0] != cookieVersion {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false
	}
	if len(parts[2]) != 32 {
		return false
	}
	if _, err := hex.DecodeString(parts[2]); err != nil {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	if !hmac.Equal(got, c.mac(parts[0]+"."+parts[1]+"."+parts[2])) {
		return false
	}
	return c.now().Unix() < exp
}

func (c *Console) mac(payload string) []byte {
	m := hmac.New(sha256.New, c.macKey)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// cookie builds the session cookie. A negative maxAge deletes it.
func (c *Console) cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	ck := &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/", // also sent to the REST API, which accepts console sessions
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	}
	if maxAge < 0 {
		ck.Expires = time.Unix(0, 0)
	}
	return ck
}

// clientIP returns the key used for rate limiting r.
func (c *Console) clientIP(r *http.Request) string {
	if c.trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			if ip := strings.TrimSpace(first); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// sameOrigin implements the CSRF check for state-changing requests: if an
// Origin header is present its host must equal the request Host. Requests
// without Origin are allowed; SameSite=Strict protects browser sessions.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func writeForbiddenOrigin(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, errorBody{Error: "cross-origin request rejected", Code: "forbidden_origin"})
}

func writeRateLimited(w http.ResponseWriter, wait time.Duration) {
	secs := int64((wait + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
	writeJSON(w, http.StatusTooManyRequests, errorBody{Error: "too many attempts; try again later", Code: "rate_limited"})
}

// writeJSON writes v as an uncacheable JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
