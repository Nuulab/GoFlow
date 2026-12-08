package identity

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
)

func writeProblem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="goflow-factory"`)
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status, "code": code, "detail": detail})
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// Resolve identifies the caller of r without writing a response, except to
// slide or clear the session cookie. It returns nil, nil for an anonymous
// request and ErrInvalidToken for a bearer token that is not valid.
func (a *Auth) Resolve(w http.ResponseWriter, r *http.Request) (*Principal, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, tok, ok := strings.Cut(h, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			return nil, ErrInvalidToken
		}
		return a.VerifyToken(r.Context(), strings.TrimSpace(tok))
	}
	if a.meta == nil && len(a.cfg.SessionKey) == 0 {
		return nil, nil
	}
	return a.sessionFrom(w, r)
}

// Middleware resolves the caller (session cookie, personal access token or
// service account token) and puts it in the request context (FromContext).
// It does not require one: wrap handlers with Require for that. A bad
// bearer token answers 401; a cookie-authenticated write whose Origin is not
// PublicOrigin answers 403 (CSRF).
func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Resolve(w, r)
		switch {
		case errors.Is(err, ErrInvalidToken):
			writeProblem(w, http.StatusUnauthorized, "invalid_token", "The token is invalid, expired or revoked.")
			return
		case err != nil:
			writeProblem(w, http.StatusInternalServerError, "identity_unavailable", "Could not check the caller.")
			return
		}
		if p != nil && p.Kind == KindSession && unsafeMethod(r.Method) && a.cfg.PublicOrigin != "" {
			if r.Header.Get("Origin") != a.cfg.PublicOrigin {
				writeProblem(w, http.StatusForbidden, "bad_origin", "A signed-in write must come from the factory's own origin.")
				return
			}
		}
		if p != nil {
			r = r.WithContext(WithPrincipal(r.Context(), p))
		}
		next.ServeHTTP(w, r)
	})
}

// Requirement narrows Require.
type Requirement func(*Principal) (ok bool, code string)

// Kinds allows only these caller kinds.
func Kinds(kinds ...Kind) Requirement {
	return func(p *Principal) (bool, string) {
		return slices.Contains(kinds, p.Kind), "kind_not_allowed"
	}
}

// Scope requires a scope (sessions have every scope).
func Scope(scope string) Requirement {
	return func(p *Principal) (bool, string) { return p.HasScope(scope), "missing_scope" }
}

// Role requires a person with role.
func Role(role string) Requirement {
	return func(p *Principal) (bool, string) {
		return p.IsPerson() && slices.Contains(p.Roles, role), "missing_role"
	}
}

// Require answers 401 to an anonymous request and 403 to a caller that
// fails a requirement. Use it inside Middleware.
func Require(next http.Handler, reqs ...Requirement) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := FromContext(r.Context())
		if !ok {
			writeProblem(w, http.StatusUnauthorized, "unauthenticated", "Sign in or present a token.")
			return
		}
		for _, req := range reqs {
			if ok, code := req(p); !ok {
				writeProblem(w, http.StatusForbidden, code, "This caller may not do that.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ModelAccess guards a route that reaches a model (a gateway, an agent run):
// a personal access token is a factory token, not model access, so it is
// refused with 403; so is an anonymous request (401).
func ModelAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := FromContext(r.Context())
		if !ok {
			writeProblem(w, http.StatusUnauthorized, "unauthenticated", "Sign in or present a token.")
			return
		}
		if p.Kind == KindPAT {
			writeProblem(w, http.StatusForbidden, "token_not_model_access",
				"A personal access token is a factory token. It reaches no model and spends no budget.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
