package api

import (
	"crypto/subtle"
	"net/http"
	"path"
	"strings"

	"github.com/nuulab/goflow/pkg/workflowkit"
)

// authMiddleware enforces the API key when one is configured. Clients send it
// as "Authorization: Bearer <key>" or "X-API-Key: <key>"; WebSocket clients
// that can't set headers may use the "token" query parameter on /ws.
//
// Exempt: CORS preflights, GET /health, and the durable-workflow and
// Workflow Kit webhook routes (whose unguessable token is the credential).
//
// Workflow Kit tenant tokens ("gfwk_...", minted with the API key) are
// accepted instead of the API key ONLY on /api/workflow-kit/* — never on
// token minting, remote endpoints or the tenant list, and never on any other
// API. The kit handler then confines the request to the token's tenant.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	if s.apiKey == "" && s.access == nil {
		return next
	}
	want := []byte(s.apiKey)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || (r.Method == "POST" && canonical(r.URL.Path) && r.URL.RawPath == "" && strings.HasPrefix(r.URL.Path, "/webhooks/")) || r.URL.Path == "/health" || r.URL.Path == "/ready" ||
			strings.HasPrefix(r.URL.Path, "/.well-known/workflow/v1/webhook/") ||
			(s.workflowKit != nil && r.Method == http.MethodPost && canonical(r.URL.Path) &&
				strings.HasPrefix(r.URL.Path, workflowkit.HandlerPrefix+"/hooks/")) ||
			r.URL.Path == "/console" || strings.HasPrefix(r.URL.Path, "/console/") {
			// The console serves its own sign-in; its pages and session API
			// are not behind the API key.
			next.ServeHTTP(w, r)
			return
		}
		// A signed-in console session is a credential for the API, so the
		// browser never needs the API key. HasSession is false in off mode.
		if s.console != nil && s.console.HasSession(r) {
			next.ServeHTTP(w, r)
			return
		}
		got := credential(r)
		if s.workflowKit != nil && workflowkit.IsTenantToken(got) && tenantTokenRoute(r.URL.Path) {
			if claims, err := s.workflowKit.VerifyToken(got); err == nil {
				next.ServeHTTP(w, r.WithContext(workflowkit.WithClaims(r.Context(), claims)))
				return
			}
		}
		if got != "" && s.access != nil && s.access.serve(w, r, got, next) {
			return
		}
		if got == "" || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			s.setCORSHeaders(w, r)
			w.Header().Set("WWW-Authenticate", `Bearer realm="goflow"`)
			writeError(w, http.StatusUnauthorized, "unauthorized: missing or invalid API key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// canonical reports whether p is already a clean path (no "..", "//" or
// trailing "/."), so prefix checks can't be dodged by path tricks.
func canonical(p string) bool {
	return p != "" && path.Clean(p) == p
}

// tenantTokenRoute reports whether a Workflow Kit tenant token may be used on
// p: the kit API, except token minting and the API-key-only operator routes.
func tenantTokenRoute(p string) bool {
	if !canonical(p) {
		return false
	}
	rest, ok := strings.CutPrefix(p, workflowkit.HandlerPrefix+"/")
	if !ok || rest == "" {
		return false
	}
	switch first, _, _ := strings.Cut(rest, "/"); first {
	case "tokens", "remotes", "tenants":
		return false
	}
	return true
}

func credential(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		if token, ok := strings.CutPrefix(h, "Bearer "); ok {
			return strings.TrimSpace(token)
		}
	}
	if k := r.Header.Get("X-API-Key"); k != "" {
		return strings.TrimSpace(k)
	}
	if r.URL.Path == "/ws" {
		return r.URL.Query().Get("token")
	}
	return ""
}

// setCORSHeaders writes the CORS response headers for r. It is used by
// corsMiddleware and for responses produced outside a route (e.g. 401), so
// browsers can read them. Access-Control-Allow-Origin echoes an allowed
// Origin (with Vary: Origin) and is omitted for disallowed origins.
func (s *Server) setCORSHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	switch {
	case origin == "":
		h.Set("Access-Control-Allow-Origin", "*")
	case s.originAllowed(origin):
		h.Set("Access-Control-Allow-Origin", origin)
	}
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
	h.Set("Access-Control-Max-Age", "600")
}
