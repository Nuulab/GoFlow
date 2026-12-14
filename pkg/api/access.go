package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/time/rate"
)

// Grant allows exact method/path pairs, or a subtree ending in /*.
// Tenant requests go only to that tenant's independently provisioned handler.
type Grant struct {
	TokensPerDay int64    `json:"tokens_per_day"`
	USDPerDay    float64  `json:"usd_per_day"`
	USDPerK      float64  `json:"usd_per_1k"`
	Tenant       string   `json:"tenant"`
	Routes       []string `json:"routes"`
	RPM          int      `json:"rpm"`
}
type principal struct {
	Grant
	limit  *rate.Limiter
	budget *usageBudget
}
type Access struct {
	mu           sync.RWMutex
	keys         map[[32]byte]principal
	subjects     map[string]principal
	verifier     *oidc.IDTokenVerifier
	tenants      map[string]http.Handler
	tenantLimits map[string]principal
}

func NewAccess(tenants map[string]http.Handler) *Access { return &Access{tenants: tenants} }
func makePrincipal(g Grant) principal {
	p := principal{Grant: g}
	if g.TokensPerDay > 0 || g.USDPerDay > 0 {
		p.budget = &usageBudget{grant: g}
	}
	p.Routes = append([]string(nil), g.Routes...)
	if g.RPM > 0 {
		p.limit = rate.NewLimiter(rate.Every(time.Minute/time.Duration(g.RPM)), g.RPM)
	}
	return p
}

// ReplaceKeys rotates the whole key set atomically. Unknown keys are denied.
func (a *Access) ReplaceKeys(keys map[string]Grant) {
	next := map[[32]byte]principal{}
	for k, g := range keys {
		if k != "" {
			next[sha256.Sum256([]byte(k))] = makePrincipal(g)
		}
	}
	a.mu.Lock()
	a.keys = next
	a.mu.Unlock()
}

// ConfigureOIDC verifies issuer, signature, expiry and audience before mapping subjects.
func (a *Access) ConfigureOIDC(ctx context.Context, issuer, audience string, subjects map[string]Grant) error {
	if audience == "" || !strings.HasPrefix(issuer, "https://") {
		return errors.New("OIDC needs HTTPS issuer and audience")
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return err
	}
	next := map[string]principal{}
	for sub, g := range subjects {
		next[sub] = makePrincipal(g)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.verifier = provider.Verifier(&oidc.Config{ClientID: audience})
	a.subjects = next
	return nil
}
func (a *Access) serve(w http.ResponseWriter, r *http.Request, key string, next http.Handler) bool {
	a.mu.RLock()
	p, ok := a.keys[sha256.Sum256([]byte(key))]
	verifier, subjects, limits := a.verifier, a.subjects, a.tenantLimits
	a.mu.RUnlock()
	if !ok && verifier != nil && strings.Count(key, ".") == 2 {
		if tok, err := verifier.Verify(r.Context(), key); err == nil {
			p, ok = subjects[tok.Subject]
		}
	}
	if !ok {
		return false
	}
	allowed := false
	for _, route := range p.Routes {
		value := r.Method + " " + r.URL.Path
		if route == value || strings.HasSuffix(route, "/*") && strings.HasPrefix(value, strings.TrimSuffix(route, "*")) {
			allowed = true
			break
		}
	}
	if p.Tenant != "" {
		next = a.tenants[p.Tenant]
	}
	if !allowed || next == nil || !canonical(r.URL.Path) || r.URL.RawPath != "" {
		writeError(w, 403, "access denied")
		return true
	}
	tenant := limits[p.Tenant]
	if (p.limit != nil && !p.limit.Allow()) || (tenant.limit != nil && !tenant.limit.Allow()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, "rate limit exceeded")
		return true
	}
	if (p.budget != nil || tenant.budget != nil) && r.Method == "POST" {
		switch r.URL.Path {
		case "/api/ai/generate", "/api/ai/stream", "/api/gateway/generate", "/api/ai/embed":
			budgets := []*usageBudget{}
			for _, b := range []*usageBudget{p.budget, tenant.budget} {
				if b == nil {
					continue
				}
				if !b.begin() {
					writeError(w, 429, "daily budget exhausted or generation in progress")
					return true
				}
				defer b.end()
				budgets = append(budgets, b)
			}
			r = r.WithContext(context.WithValue(r.Context(), budgetKey{}, budgets))
		}
	}
	if p.Tenant != "" {
		r = r.Clone(r.Context())
		r.Header.Del("Authorization")
		r.Header.Del("X-API-Key")
		r.Header.Del("Cookie")
		q := r.URL.Query()
		q.Del("token")
		r.URL.RawQuery = q.Encode()
	}
	next.ServeHTTP(w, r)
	return true
}

// SetTenantLimits sets shared limits across all keys and OIDC subjects for
// the same tenant. The individual grant still controls route permissions.
func (a *Access) SetTenantLimits(limits map[string]Grant) {
	next := map[string]principal{}
	for id, g := range limits {
		if id != "" {
			next[id] = makePrincipal(g)
		}
	}
	a.mu.Lock()
	a.tenantLimits = next
	a.mu.Unlock()
}
