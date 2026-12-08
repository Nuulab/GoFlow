package modelgw

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/trace"
)

// SecretFunc resolves a secret reference (a provider key or a secret://
// base URL). Keys never leave the gateway process.
type SecretFunc func(ctx context.Context, ref string) (string, error)

// EnvSecrets reads env://NAME (or a bare NAME) from the environment.
func EnvSecrets(ctx context.Context, ref string) (string, error) {
	name := strings.TrimPrefix(ref, "env://")
	name = strings.TrimPrefix(name, "secret://")
	v := os.Getenv(name)
	if v == "" {
		return "", fmt.Errorf("secret %s is not set", name)
	}
	return v, nil
}

// ModelPolicy is a project's model policy.
type ModelPolicy struct {
	AllowedProviders []string `json:"allowed_providers,omitempty" yaml:"allowed_providers,omitempty"`
	AllowedRegions   []string `json:"allowed_regions,omitempty" yaml:"allowed_regions,omitempty"`
}

func (p ModelPolicy) allows(prov *Provider) bool {
	if len(p.AllowedProviders) > 0 && !containsFold(p.AllowedProviders, prov.Key) {
		return false
	}
	if len(p.AllowedRegions) > 0 && !containsFold(p.AllowedRegions, prov.DataRegion) {
		return false
	}
	return true
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// CallRecord is one model_call row.
type CallRecord struct {
	ID             string    `json:"id"`
	RequestID      string    `json:"request_id"`
	Time           time.Time `json:"time"`
	Endpoint       string    `json:"endpoint"`
	Mode           string    `json:"mode,omitempty"`
	Route          string    `json:"route,omitempty"`
	Provider       string    `json:"provider,omitempty"`
	Model          string    `json:"model,omitempty"`
	Adapter        string    `json:"adapter,omitempty"`
	Team           string    `json:"team,omitempty"`
	Project        string    `json:"project,omitempty"`
	Mission        string    `json:"mission,omitempty"`
	Run            string    `json:"run,omitempty"`
	Job            string    `json:"job,omitempty"`
	Hire           string    `json:"hire,omitempty"`
	Role           string    `json:"role,omitempty"`
	TokenID        string    `json:"token_id,omitempty"`
	Stream         bool      `json:"stream"`
	Status         string    `json:"status"` // ok, policy_refused, token_refused, budget_refused, queue_timeout, upstream_error, client_closed, revoked
	ErrorCode      string    `json:"error_code,omitempty"`
	HTTPStatus     int       `json:"http_status"`
	Usage          Usage     `json:"usage"`
	WeightedTokens int64     `json:"weighted_tokens"`
	SizeTier       string    `json:"size_tier,omitempty"`
	ReservedTokens int64     `json:"reserved_tokens"`
	QueueMs        int64     `json:"queue_ms"`
	LatencyMs      int64     `json:"latency_ms"`
	Strips         []string  `json:"strips,omitempty"`
	TranscriptRef  string    `json:"transcript_ref,omitempty"`
}

// Config configures a Server.
type Config struct {
	// Registry maps routes to providers and models (required).
	Registry *Registry
	// Signer verifies run tokens (required).
	Signer *TokenSigner
	// Revoker answers revocations from elsewhere (a database feed); the
	// server also keeps its own list for Revoke.
	Revoker Revoker
	// Budgets is the weighted-token ledger. Nil: budgets are not enforced
	// (development only). With a store, a token without a budget chain is
	// refused.
	Budgets BudgetStore
	// Policies maps a project to its model policy. A nil map allows every
	// provider; with a map, a project without an entry is refused.
	Policies map[string]ModelPolicy
	// Secrets resolves provider key references (default: EnvSecrets).
	Secrets SecretFunc
	// Gateway routes calls (default: a new pkg/gateway Gateway). The
	// registry's providers are registered into it, holding the keys.
	Gateway *gateway.Gateway
	// Transcripts receives every call's transcript (nil: none).
	Transcripts TranscriptSink
	// OnCall receives every call's record (nil: none).
	OnCall func(CallRecord)
	// Logger gets one line per call; never a body or a key (default: discard).
	Logger *slog.Logger
	// Tracer records llm and http spans (nil: the global trace recorder, if any).
	Tracer trace.Recorder
	// Concurrency: per team (default 8), per run token (default 4), queue
	// aging (60 s) and maximum wait (900 s). Per-route caps come from each
	// route's configured_limits.max_concurrent.
	TeamMaxInFlight  int
	TeamLimit        func(team string) int
	TokenMaxInFlight int
	QueueAging       time.Duration
	QueueMaxWait     time.Duration
	// MaxBodyBytes bounds a request body (default 32 MiB).
	MaxBodyBytes int64
	// DefaultMaxOutputTokens is reserved when a request sets no output cap
	// (default: the route's max_output_tokens, else 4096).
	DefaultMaxOutputTokens int
	// AnthropicBetas, when non-nil, is the allow-list of anthropic-beta
	// values forwarded upstream; others are removed. Nil forwards all.
	AnthropicBetas []string
	// ServiceToken guards /internal/v1/* (Authorization: Service <token>).
	// Empty disables the internal routes.
	ServiceToken string
	// Transport is the upstream HTTP transport (default: a clone of
	// http.DefaultTransport).
	Transport http.RoundTripper
}

// Server is the model gateway.
type Server struct {
	cfg        Config
	reg        *Registry
	gw         *gateway.Gateway
	limiter    *Limiter
	revoked    *MemoryRevocations
	redact     redactor
	transport  http.RoundTripper
	httpClient *http.Client
	log        *slog.Logger

	mu       sync.RWMutex
	keys     map[string]keyInfo // provider → key
	bases    map[string]string  // route id → resolved base URL
	paused   map[string]bool
	inflight map[string]map[*callHandle]struct{} // jti → calls
}

type keyInfo struct {
	key      string
	loadedAt time.Time
}

type callHandle struct{ cancel context.CancelFunc }

// New returns a Server and loads the provider keys.
func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.Registry == nil {
		return nil, errors.New("modelgw: Registry is required")
	}
	if cfg.Signer == nil {
		return nil, errors.New("modelgw: Signer is required")
	}
	if err := cfg.Registry.Validate(); err != nil {
		return nil, err
	}
	if cfg.Secrets == nil {
		cfg.Secrets = EnvSecrets
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 32 << 20
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.Gateway == nil {
		cfg.Gateway = gateway.New(gateway.Config{})
	}
	tr := cfg.Transport
	if tr == nil {
		tr = http.DefaultTransport.(*http.Transport).Clone()
	}
	routeMax := map[string]int{}
	for _, rt := range cfg.Registry.Routes {
		if rt.ConfiguredLimits.MaxConcurrent > 0 {
			routeMax[rt.ID] = rt.ConfiguredLimits.MaxConcurrent
		}
	}
	s := &Server{
		cfg: cfg, reg: cfg.Registry, gw: cfg.Gateway, revoked: NewMemoryRevocations(),
		limiter: NewLimiter(LimiterConfig{TeamMaxInFlight: cfg.TeamMaxInFlight, TokenMaxInFlight: cfg.TokenMaxInFlight,
			RouteMaxInFlight: routeMax, Aging: cfg.QueueAging, MaxWait: cfg.QueueMaxWait, TeamLimit: cfg.TeamLimit}),
		transport: tr, httpClient: &http.Client{Transport: tr}, log: cfg.Logger,
		keys: map[string]keyInfo{}, bases: map[string]string{}, paused: map[string]bool{},
		inflight: map[string]map[*callHandle]struct{}{},
	}
	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload reads every provider key and secret base URL again and registers
// the providers with pkg/gateway. A provider whose key cannot be read is
// left out (its routes answer provider_not_configured; /readyz fails).
func (s *Server) Reload(ctx context.Context) error {
	keys := map[string]keyInfo{}
	var all []string
	for i := range s.reg.Providers {
		p := &s.reg.Providers[i]
		if !p.enabled() {
			continue
		}
		k, err := s.cfg.Secrets(ctx, p.keyRef())
		if err != nil || k == "" {
			s.log.Warn("modelgw: provider key not loaded", "provider", p.Key, "ref", p.keyRef())
			continue
		}
		keys[p.Key] = keyInfo{key: k, loadedAt: time.Now()}
		all = append(all, k)
	}
	bases := map[string]string{}
	for i := range s.reg.Routes {
		rt := &s.reg.Routes[i]
		b, err := s.resolveBase(ctx, rt)
		if err != nil {
			return fmt.Errorf("modelgw: route %s: %w", rt.ID, err)
		}
		bases[rt.ID] = b
	}
	s.redact.set(all)
	s.mu.Lock()
	s.keys, s.bases = keys, bases
	s.mu.Unlock()
	for i := range s.reg.Providers {
		p := &s.reg.Providers[i]
		ki, ok := keys[p.Key]
		if !ok {
			continue
		}
		key := p.Key
		_, base := s.providerDefaults(key)
		s.gw.RegisterProvider(gateway.ProviderConfig{
			Name: key, APIKey: ki.key, BaseURL: base, CostPer1K: p.CostPer1K,
			Factory: func(model, apiKey string) core.LLM {
				return &upstreamClient{s: s, provider: key, model: model, key: apiKey}
			},
		})
	}
	return nil
}

func (s *Server) resolveBase(ctx context.Context, rt *Route) (string, error) {
	ref := rt.Upstream.BaseURLRef
	if strings.HasPrefix(ref, "secret://") {
		v, err := s.cfg.Secrets(ctx, ref)
		if err != nil {
			return "", err
		}
		if err := checkBaseURL(v); err != nil {
			return "", err
		}
		return v, nil
	}
	if ref != "" {
		return ref, nil
	}
	if p := s.reg.Provider(rt.ProviderKey); p != nil && p.BaseURL != "" {
		return p.BaseURL, nil
	}
	return defaultBaseURL(rt.Adapter), nil
}

// providerDefaults is the adapter and base URL of a provider's first route
// (used when the gateway is called outside a request).
func (s *Server) providerDefaults(provider string) (string, string) {
	for i := range s.reg.Routes {
		rt := &s.reg.Routes[i]
		if rt.ProviderKey == provider {
			s.mu.RLock()
			b := s.bases[rt.ID]
			s.mu.RUnlock()
			if b == "" {
				b = defaultBaseURL(rt.Adapter)
			}
			return rt.Adapter, b
		}
	}
	return AdapterOpenAIChat, defaultBaseURL(AdapterOpenAIChat)
}

func (s *Server) allowedBetas(in []string) []string {
	if s.cfg.AnthropicBetas == nil {
		return in
	}
	var out []string
	for _, v := range in {
		for _, b := range strings.Split(v, ",") {
			if b = strings.TrimSpace(b); containsFold(s.cfg.AnthropicBetas, b) {
				out = append(out, b)
			}
		}
	}
	return out
}

// Gateway returns the pkg/gateway Gateway that holds the provider keys
// (for provider stats; never hand it to untrusted code).
func (s *Server) Gateway() *gateway.Gateway { return s.gw }

// Revoke revokes a run token and cuts every call in flight on it at once.
func (s *Server) Revoke(jti string) {
	s.revoked.Revoke(jti)
	s.mu.Lock()
	calls := s.inflight[jti]
	delete(s.inflight, jti)
	s.mu.Unlock()
	for h := range calls {
		h.cancel()
	}
}

// PauseTeam refuses new calls for a team (team_paused, 503) until resumed.
// Pausing revokes nothing.
func (s *Server) PauseTeam(team string, paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if paused {
		s.paused[team] = true
	} else {
		delete(s.paused, team)
	}
}

func (s *Server) isRevoked(jti string) bool {
	if s.revoked.Revoked(jti) {
		return true
	}
	return s.cfg.Revoker != nil && s.cfg.Revoker.Revoked(jti)
}

func (s *Server) track(jti string, cancel context.CancelFunc) func() {
	h := &callHandle{cancel: cancel}
	s.mu.Lock()
	if s.inflight[jti] == nil {
		s.inflight[jti] = map[*callHandle]struct{}{}
	}
	s.inflight[jti][h] = struct{}{}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.inflight[jti], h)
		if len(s.inflight[jti]) == 0 {
			delete(s.inflight, jti)
		}
		s.mu.Unlock()
	}
}

// Handler serves the gateway:
//
//	POST /v1/messages                Anthropic Messages (streaming or not)
//	POST /v1/messages/count_tokens   prompt size estimate
//	POST /v1/chat/completions        OpenAI Chat Completions (also /openai/v1/...)
//	POST /v1/responses               OpenAI Responses (also /openai/v1/responses)
//	GET  /v1/models                  the token's routes
//	GET  /healthz, /readyz
//	/internal/v1/...                 operator routes (Service token)
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/messages", s.serveModel(endpointMessages))
	mux.HandleFunc("POST /v1/messages/count_tokens", s.serveCountTokens)
	mux.HandleFunc("POST /v1/chat/completions", s.serveModel(endpointChat))
	mux.HandleFunc("POST /openai/v1/chat/completions", s.serveModel(endpointChat))
	mux.HandleFunc("POST /v1/responses", s.serveModel(endpointResponses))
	mux.HandleFunc("POST /openai/v1/responses", s.serveModel(endpointResponses))
	mux.HandleFunc("GET /v1/models", s.serveModels)
	mux.HandleFunc("GET /openai/v1/models", s.serveModels)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /readyz", s.serveReady)
	mux.HandleFunc("POST /internal/v1/run-tokens/{jti}/revoke", s.internal(func(w http.ResponseWriter, r *http.Request) {
		s.Revoke(r.PathValue("jti"))
		writeJSON(w, http.StatusOK, map[string]any{"revoked": r.PathValue("jti")})
	}))
	mux.HandleFunc("POST /internal/v1/teams/{team}/pause", s.internal(func(w http.ResponseWriter, r *http.Request) {
		s.PauseTeam(r.PathValue("team"), true)
		writeJSON(w, http.StatusOK, map[string]any{"paused": r.PathValue("team")})
	}))
	mux.HandleFunc("POST /internal/v1/teams/{team}/resume", s.internal(func(w http.ResponseWriter, r *http.Request) {
		s.PauseTeam(r.PathValue("team"), false)
		writeJSON(w, http.StatusOK, map[string]any{"resumed": r.PathValue("team")})
	}))
	mux.HandleFunc("POST /internal/v1/keys/reload", s.internal(func(w http.ResponseWriter, r *http.Request) {
		if err := s.Reload(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": s.redact.string(err.Error())})
			return
		}
		s.writeRedacted(w, s.status())
	}))
	mux.HandleFunc("GET /internal/v1/status", s.internal(func(w http.ResponseWriter, r *http.Request) {
		s.writeRedacted(w, s.status())
	}))
	mux.HandleFunc("GET /internal/v1/headroom", s.internal(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.limiter.Snapshot())
	}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]string{"type": "not_found", "message": "no such route"}})
	})
	return mux
}

func (s *Server) internal(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if s.cfg.ServiceToken == "" || !strings.HasPrefix(auth, "Service ") ||
			subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(auth, "Service ")), []byte(s.cfg.ServiceToken)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"type": "unauthorized", "message": "service credential required"}})
			return
		}
		h(w, r)
	}
}

// writeRedacted writes JSON with every held key redacted: provider stats
// keep the last upstream error text, which an upstream may have filled
// with a key.
func (s *Server) writeRedacted(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "status could not be encoded"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.redact.bytes(b))
}

func (s *Server) status() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	type keyView struct {
		Provider    string    `json:"provider"`
		Ref         string    `json:"ref"`
		Fingerprint string    `json:"fingerprint"`
		LoadedAt    time.Time `json:"loaded_at"`
	}
	var keys []keyView
	for _, p := range s.reg.Providers {
		ki, ok := s.keys[p.Key]
		kv := keyView{Provider: p.Key, Ref: p.keyRef()}
		if ok {
			sum := sha256.Sum256([]byte(ki.key))
			kv.Fingerprint, kv.LoadedAt = hex.EncodeToString(sum[:])[:12], ki.loadedAt
		}
		keys = append(keys, kv)
	}
	var paused []string
	for t := range s.paused {
		paused = append(paused, t)
	}
	sort.Strings(paused)
	return map[string]any{"keys": keys, "providers": s.gw.Providers(), "paused_teams": paused, "routes": len(s.reg.Routes)}
}

func (s *Server) serveReady(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var missing []string
	for _, rt := range s.reg.Routes {
		if rt.Status != "active" {
			continue
		}
		if _, ok := s.keys[rt.ProviderKey]; !ok {
			missing = appendOnce(missing, rt.ProviderKey)
		}
	}
	if len(missing) > 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ready": false, "missing_keys": missing})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ready": true})
}

// ---------- authentication ----------

// authenticate checks the credential: a run token in Authorization: Bearer
// or x-api-key (the Anthropic SDK's header). Personal access tokens and
// anything that looks like a provider key are refused, never forwarded.
func (s *Server) authenticate(r *http.Request) (*RunClaims, *apiError) {
	if r.Header.Get("OpenAI-Organization") != "" || r.Header.Get("anthropic-api-key") != "" {
		return nil, newAPIError(http.StatusBadRequest, "key_header_not_allowed", "provider credential headers are not accepted")
	}
	bearer := ""
	if a := r.Header.Get("Authorization"); a != "" {
		if !strings.HasPrefix(a, "Bearer ") {
			return nil, newAPIError(http.StatusUnauthorized, "run_token_invalid", "Authorization must be a Bearer run token")
		}
		bearer = strings.TrimSpace(strings.TrimPrefix(a, "Bearer "))
	}
	xkey := strings.TrimSpace(r.Header.Get("x-api-key"))
	for _, t := range []string{bearer, xkey} {
		if t == "" {
			continue
		}
		if isPersonalToken(t) {
			return nil, newAPIError(http.StatusUnauthorized, "personal_access_token_refused", "a personal access token is not model access")
		}
		if !strings.HasPrefix(t, TokenPrefix) && looksLikeProviderKey(t) {
			return nil, newAPIError(http.StatusBadRequest, "key_header_not_allowed", "the gateway does not accept provider keys; use a run token")
		}
	}
	if bearer != "" && xkey != "" && bearer != xkey {
		return nil, newAPIError(http.StatusBadRequest, "key_header_not_allowed", "send one credential, not two")
	}
	tok := firstNonEmpty(bearer, xkey)
	if tok == "" {
		return nil, newAPIError(http.StatusUnauthorized, "run_token_missing", "a run token is required")
	}
	claims, err := s.cfg.Signer.Verify(tok)
	if err != nil {
		var te *TokenError
		if errors.As(err, &te) {
			return nil, newAPIError(te.Status, te.Code, "%s", te.Msg)
		}
		return nil, newAPIError(http.StatusUnauthorized, "run_token_invalid", "run token is not valid")
	}
	if s.isRevoked(claims.ID) {
		return nil, newAPIError(http.StatusUnauthorized, "run_token_revoked", "run token is revoked")
	}
	if !claims.HasScope(ScopeModel) {
		return nil, newAPIError(http.StatusForbidden, "scope_not_allowed", "run token has no model scope")
	}
	s.mu.RLock()
	paused := s.paused[claims.Team] || s.paused["*"]
	s.mu.RUnlock()
	if paused {
		e := newAPIError(http.StatusServiceUnavailable, "team_paused", "model access for team %s is paused", claims.Team)
		e.RetryAfter = 30
		return nil, e
	}
	return claims, nil
}

// routeFor checks that model is a route the token allows, active, and
// inside the project's model policy.
func (s *Server) routeFor(claims *RunClaims, model string) (*Route, *Provider, *apiError) {
	if model == "" {
		return nil, nil, newAPIError(http.StatusBadRequest, "model_not_allowed", "model is required: name one of the run token's routes")
	}
	if !claims.AllowsRoute(model) {
		return nil, nil, newAPIError(http.StatusBadRequest, "model_not_allowed", "model %q is not one of this run token's routes", model)
	}
	rt := s.reg.Route(model)
	if rt == nil || rt.Status != "active" {
		return nil, nil, newAPIError(http.StatusBadRequest, "model_not_allowed", "route %q is not an active route", model)
	}
	prov := s.reg.Provider(rt.ProviderKey)
	if prov == nil || !prov.enabled() {
		return nil, nil, newAPIError(http.StatusForbidden, "provider_not_allowed", "provider of route %q is disabled", model)
	}
	if s.cfg.Policies != nil {
		pol, ok := s.cfg.Policies[claims.Project]
		if !ok || !pol.allows(prov) {
			return nil, nil, newAPIError(http.StatusForbidden, "provider_not_allowed", "provider %s is outside project %s's model policy", prov.Key, claims.Project)
		}
	}
	return rt, prov, nil
}

// ---------- the model endpoints ----------

// envelope is the part of a request body the gateway reads for policy.
type envelope struct {
	Model               string          `json:"model"`
	Stream              bool            `json:"stream"`
	MaxTokens           *int            `json:"max_tokens"`
	MaxCompletionTokens *int            `json:"max_completion_tokens"`
	MaxOutputTokens     *int            `json:"max_output_tokens"`
	Tools               []toolEnvelope  `json:"tools"`
	MCPServers          json.RawMessage `json:"mcp_servers"`
	Container           json.RawMessage `json:"container"`
	Background          *bool           `json:"background"`
	Store               *bool           `json:"store"`
	StreamOptions       *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
	PreviousResponseID string `json:"previous_response_id"`
}

type toolEnvelope struct {
	Type string `json:"type"`
}

func (e *envelope) maxOut() int {
	for _, p := range []*int{e.MaxTokens, e.MaxCompletionTokens, e.MaxOutputTokens} {
		if p != nil {
			return *p
		}
	}
	return 0
}

// call is the bookkeeping of one model call.
type call struct {
	rec        CallRecord
	claims     *RunClaims
	route      *Route
	tier       Tier
	res        *Reservation
	cs         *callState
	reqBody    []byte
	translated core.ModelRequest
	start      time.Time
}

func (s *Server) serveModel(endpoint string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := &call{start: time.Now()}
		c.rec = CallRecord{ID: randomID(16), RequestID: "gfgw_" + randomID(12), Time: c.start.UTC(), Endpoint: endpoint}
		w.Header().Set("x-goflow-request-id", c.rec.RequestID)
		ctx := r.Context()
		if s.cfg.Tracer != nil {
			ctx = trace.WithRecorder(ctx, s.cfg.Tracer)
		}
		var span *trace.Span
		if trace.Enabled(ctx) {
			ctx, span = trace.Start(ctx, trace.KindHTTP, "modelgw "+r.Method+" "+r.URL.Path, trace.WithAttrs(map[string]any{
				trace.AttrHTTPMethod: r.Method, trace.AttrHTTPRoute: r.URL.Path, "request_id": c.rec.RequestID,
			}))
		}
		err := s.handleModel(ctx, w, r, endpoint, c)
		if err != nil {
			s.writeError(w, endpoint, err, c.rec.RequestID)
			c.rec.HTTPStatus = err.Status
			c.rec.ErrorCode = err.Code
			if c.rec.Status == "" {
				c.rec.Status = statusForCode(err.Code)
			}
		}
		c.rec.LatencyMs = time.Since(c.start).Milliseconds()
		if span != nil {
			span.SetAttrs(map[string]any{trace.AttrHTTPStatus: c.rec.HTTPStatus, "route": c.rec.Route, "status": c.rec.Status,
				trace.AttrTokensIn: c.rec.Usage.PromptTokens(), trace.AttrTokensOut: c.rec.Usage.OutputTokens, "weighted_tokens": c.rec.WeightedTokens})
			if err != nil {
				span.End(errors.New(err.Code))
			} else {
				span.End(nil)
			}
		}
		s.finishRecord(ctx, c)
	}
}

func statusForCode(code string) string {
	switch code {
	case "run_token_missing", "run_token_invalid", "run_token_expired", "run_token_revoked", "personal_access_token_refused",
		"key_header_not_allowed", "scope_not_allowed", "token_concurrency":
		return "token_refused"
	case "budget_exhausted", "budget_unknown":
		return "budget_refused"
	case "queue_timeout":
		return "queue_timeout"
	case "upstream_error", "upstream_unreachable", "upstream_auth_failed", "upstream_rejected", "rate_limited":
		return "upstream_error"
	}
	return "policy_refused"
}

func (s *Server) handleModel(ctx context.Context, w http.ResponseWriter, r *http.Request, endpoint string, c *call) *apiError {
	claims, aerr := s.authenticate(r)
	if aerr != nil {
		return aerr
	}
	c.claims = claims
	c.rec.Team, c.rec.Project, c.rec.Mission, c.rec.Run = claims.Team, claims.Project, claims.Mission, claims.Run
	c.rec.Job, c.rec.Hire, c.rec.Role, c.rec.TokenID = claims.Job, claims.Hire, claims.Role, claims.ID

	body, err := io.ReadAll(io.LimitReader(r.Body, s.cfg.MaxBodyBytes+1))
	if err != nil {
		return newAPIError(http.StatusBadRequest, "invalid_request", "could not read the body")
	}
	if int64(len(body)) > s.cfg.MaxBodyBytes {
		return newAPIError(http.StatusRequestEntityTooLarge, "body_too_large", "request body is over %d bytes", s.cfg.MaxBodyBytes)
	}
	c.reqBody = body
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return newAPIError(http.StatusBadRequest, "invalid_request", "body is not valid JSON")
	}
	rt, prov, aerr := s.routeFor(claims, env.Model)
	if aerr != nil {
		return aerr
	}
	c.route = rt
	c.rec.Route, c.rec.Provider, c.rec.Model, c.rec.Adapter, c.rec.Stream = rt.ID, prov.Key, rt.ModelID, rt.Adapter, env.Stream
	s.mu.RLock()
	_, haveKey := s.keys[prov.Key]
	base := s.bases[rt.ID]
	s.mu.RUnlock()
	if !haveKey {
		return newAPIError(http.StatusServiceUnavailable, "provider_not_configured", "the gateway holds no key for provider %s", prov.Key)
	}

	// Request policy.
	maxOut := env.maxOut()
	if endpoint == endpointResponses && env.MaxOutputTokens == nil && claims.MaxOutputTokens > 0 {
		return notAllowed("output_cap", "max_output_tokens is required")
	}
	if claims.MaxOutputTokens > 0 && maxOut > claims.MaxOutputTokens {
		return notAllowed("output_cap", "the output cap is %d tokens; the request asks for %d", claims.MaxOutputTokens, maxOut)
	}
	if rt.MaxOutputTokens > 0 && maxOut > rt.MaxOutputTokens {
		return notAllowed("output_cap", "route %s allows at most %d output tokens", rt.ID, rt.MaxOutputTokens)
	}
	for _, t := range env.Tools {
		switch endpoint {
		case endpointMessages:
			if t.Type != "" && t.Type != "custom" {
				return notAllowed("server_tool", "server tool %q is not allowed", t.Type)
			}
		default:
			if t.Type != "function" {
				return notAllowed("server_tool", "hosted tool %q is not allowed", t.Type)
			}
		}
	}
	if len(env.MCPServers) > 0 || len(env.Container) > 0 || (env.Background != nil && *env.Background) {
		return notAllowed("remote_connector", "remote connectors, containers and background responses are not allowed")
	}
	if endpoint == endpointResponses {
		if env.Store != nil && *env.Store {
			return notAllowed("storage", "store must be false: nothing is stored at the provider")
		}
		if env.PreviousResponseID != "" {
			return notAllowed("storage", "previous_response_id needs provider-side storage, which is off")
		}
	}

	passthrough := nativeAdapter(endpoint, rt.Adapter)
	cs := &callState{endpoint: endpoint, route: rt, baseURL: base, passthrough: passthrough, header: r.Header.Clone(), w: w,
		respHeaders: map[string]string{}, upReq: limitedBuffer{max: maxCapture}, upResp: limitedBuffer{max: maxCapture}, clientResp: limitedBuffer{max: maxCapture}}
	c.cs = cs
	strips := map[string]bool{}
	for _, st := range rt.Strips {
		strips[st] = true
	}
	if passthrough {
		c.rec.Mode = "passthrough"
		up, err := s.upstreamBody(endpoint, rt, body, env)
		if err != nil {
			return newAPIError(http.StatusBadRequest, "invalid_request", "body could not be prepared: %v", err)
		}
		cs.body = up
		// Best effort, for traces only.
		c.translated, _, _ = toCore(endpoint, body, map[string]bool{"cache_control": true, "top_k": true, "metadata": true, "thinking": true, "betas": true})
	} else {
		c.rec.Mode = "translated"
		req, dropped, err := toCore(endpoint, body, strips)
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return ae
			}
			return newAPIError(http.StatusBadRequest, "invalid_request", "%v", err)
		}
		c.translated, c.rec.Strips = req, dropped
		if rt.Adapter == AdapterAggregator {
			cs.inject = aggregatorFields(rt)
		}
	}

	// Budget: reserve the call's maximum on every budget of the chain.
	inEst := int64(len(body)+2) / 3
	c.tier = rt.Weights.TierFor(inEst)
	c.rec.SizeTier = c.tier.Name
	outCap := int64(maxOut)
	if outCap <= 0 {
		outCap = int64(defaultOutputCap(s.cfg.DefaultMaxOutputTokens, rt.MaxOutputTokens, claims.MaxOutputTokens))
	}
	if !passthrough && c.translated.Options.MaxTokens <= 0 {
		// The output the reservation covers is the output the upstream may
		// produce (pkg/llm clients would otherwise apply their own default).
		c.translated.Options.MaxTokens = int(outCap)
	}
	estimate := c.tier.Estimate(inEst, outCap)
	if s.cfg.Budgets != nil {
		if len(claims.BudgetChain) == 0 {
			return newAPIError(http.StatusForbidden, "budget_unknown", "run token carries no budget chain")
		}
		res, err := s.cfg.Budgets.Reserve(ctx, claims.BudgetChain, estimate)
		if err != nil {
			return budgetError(err, claims, c.rec.RequestID)
		}
		c.res = res
		c.rec.ReservedTokens = estimate
		if res.Remaining != Unlimited {
			cs.respHeaders["x-goflow-budget-remaining"] = strconv.FormatInt(res.Remaining, 10)
		}
	}

	// Concurrency: the run token's cap, then the team's and route's queue.
	release, waited, err := s.limiter.Acquire(ctx, Slot{Team: claims.Team, Route: rt.ID, Token: claims.ID, Priority: claims.Priority})
	c.rec.QueueMs = waited.Milliseconds()
	if err != nil {
		s.releaseBudget(c)
		switch {
		case errors.Is(err, ErrTokenConcurrency):
			e := newAPIError(http.StatusTooManyRequests, "token_concurrency", "at most %d calls may be in flight on one run token", max(1, s.cfg.TokenMaxInFlight))
			e.Type, e.RetryAfter = "rate_limit_error", 2
			return e
		case errors.Is(err, ErrQueueTimeout):
			e := newAPIError(http.StatusTooManyRequests, "queue_timeout", "the call waited too long for a slot")
			e.Type, e.RetryAfter = "rate_limit_error", 20
			return e
		}
		c.rec.Status = "client_closed"
		return newAPIError(499, "client_closed", "the client went away while queued")
	}
	defer release()
	cs.respHeaders["x-goflow-queue-ms"] = strconv.FormatInt(waited.Milliseconds(), 10)
	cs.respHeaders["x-goflow-request-id"] = c.rec.RequestID
	for k, v := range cs.respHeaders {
		w.Header().Set(k, v)
	}

	// Revocation cuts the call: the per-call context is cancelled.
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	untrack := s.track(claims.ID, cancel)
	defer untrack()
	cctx = withCall(cctx, cs)

	rm := s.gw.Model(prov.Key+"/"+rt.ModelID, gateway.RoutingOptions{Only: []string{prov.Key}})
	var aerr2 *apiError
	if env.Stream {
		aerr2 = s.callStream(cctx, w, endpoint, rm, c, env)
	} else {
		aerr2 = s.callOnce(cctx, w, endpoint, rm, c)
	}
	if aerr2 == nil && s.isRevoked(claims.ID) && cctx.Err() != nil {
		c.rec.Status, c.rec.ErrorCode = "revoked", "run_token_revoked"
	}
	s.settle(ctx, c)
	return aerr2
}

// defaultOutputCap is the output reserved (and asked for, on a translated
// call) when a request sets none: the configured default, else 4096, never
// above the route's or the token's cap.
func defaultOutputCap(def, routeCap, tokenCap int) int {
	if def <= 0 {
		def = 4096
	}
	for _, c := range []int{routeCap, tokenCap} {
		if c > 0 && c < def {
			def = c
		}
	}
	return def
}

func toCore(endpoint string, body []byte, strips map[string]bool) (core.ModelRequest, []string, error) {
	switch endpoint {
	case endpointMessages:
		return anthropicToCore(body, strips)
	case endpointResponses:
		return responsesToCore(body, strips)
	}
	return chatToCore(body, strips)
}

// upstreamBody prepares a passthrough body. It is the client's bytes,
// unchanged, unless a rule rewrites a field: the route id to the upstream
// model id (non-Anthropic routes), store:false on Responses, usage on Chat
// streams, and an aggregator route's pinned upstream.
func (s *Server) upstreamBody(endpoint string, rt *Route, body []byte, env envelope) ([]byte, error) {
	rewrite := map[string]any{}
	if rt.ModelID != rt.ID {
		rewrite["model"] = rt.ModelID
	}
	switch endpoint {
	case endpointResponses:
		if env.Store == nil {
			rewrite["store"] = false
		}
	case endpointChat:
		if env.Stream && (env.StreamOptions == nil || !env.StreamOptions.IncludeUsage) {
			rewrite["stream_options"] = map[string]any{"include_usage": true}
		}
		if rt.Adapter == AdapterAggregator {
			for k, v := range aggregatorFields(rt) {
				rewrite[k] = v
			}
		}
	}
	if len(rewrite) == 0 {
		return body, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	for k, v := range rewrite {
		b, _ := json.Marshal(v)
		m[k] = b
	}
	return json.Marshal(m)
}

func aggregatorFields(rt *Route) map[string]any {
	prov := map[string]any{"order": rt.Upstream.ProviderOrder, "allow_fallbacks": false, "require_parameters": true}
	switch rt.Upstream.DataPolicy {
	case "deny", "zero_retention":
		prov["data_collection"] = "deny"
	}
	if rt.Upstream.DataPolicy == "zero_retention" {
		prov["zdr"] = true
	}
	return map[string]any{"provider": prov, "usage": map[string]any{"include": true}}
}

func budgetError(err error, claims *RunClaims, reqID string) *apiError {
	var be *BudgetExhaustedError
	if errors.As(err, &be) {
		e := newAPIError(http.StatusForbidden, "budget_exhausted",
			"The token budget for %s %s is spent (%d of %d weighted tokens). Stop, write the handoff and exit.", be.Scope, be.BudgetID, be.Used, be.Limit)
		e.Extra = map[string]any{"scope": be.Scope, "budget_id": be.BudgetID, "limit_total_tokens": be.Limit, "used_total_tokens": be.Used,
			"reserved_tokens": be.Reserved, "requested_tokens": be.Requested, "run_token": claims.ID}
		return e
	}
	var ue *UnknownBudgetError
	if errors.As(err, &ue) {
		return newAPIError(http.StatusForbidden, "budget_unknown", "budget %s does not exist", ue.BudgetID)
	}
	return newAPIError(http.StatusServiceUnavailable, "budget_unavailable", "the budget ledger is unavailable")
}

func (s *Server) releaseBudget(c *call) {
	if c.res != nil && s.cfg.Budgets != nil {
		_ = s.cfg.Budgets.Release(context.Background(), c.res)
		c.res = nil
	}
}

// settle meters the call and moves its reservation into use.
func (s *Server) settle(ctx context.Context, c *call) {
	cs := c.cs
	cs.mu.Lock()
	u, set := cs.usage, cs.usageSet
	cut := cs.cut
	cs.mu.Unlock()
	if !set {
		u = Usage{}
	}
	// Measured tokens are always charged, whatever happened after them; a
	// call that succeeded without reporting usage is charged its estimate;
	// a call that failed before any usage is not charged.
	succeeded := (c.rec.Status == "" || c.rec.Status == "ok") && c.rec.HTTPStatus > 0 && c.rec.HTTPStatus < 400
	charged := !u.empty() || succeeded
	if cut && u.Source == UsageReported {
		u.Source = UsagePartial
	}
	tier := c.route.Weights.TierFor(u.PromptTokens())
	weighted := tier.Weighted(u)
	if succeeded && u.empty() {
		u.Source = UsageEstimate
		weighted = c.rec.ReservedTokens
	}
	if !charged {
		weighted = 0
	}
	c.rec.Usage, c.rec.SizeTier = u, tier.Name
	c.rec.WeightedTokens = weighted
	if c.res != nil && s.cfg.Budgets != nil {
		if charged {
			_ = s.cfg.Budgets.Settle(context.Background(), c.res, weighted)
		} else {
			_ = s.cfg.Budgets.Release(context.Background(), c.res)
		}
		c.res = nil
	}
}

func (s *Server) callOnce(ctx context.Context, w http.ResponseWriter, endpoint string, rm *gateway.RoutedModel, c *call) *apiError {
	cs := c.cs
	res, err := rm.GenerateWithTools(ctx, c.translated)
	if err != nil {
		return s.upstreamError(endpoint, c, err)
	}
	if cs.passthrough {
		cs.mu.Lock()
		body, status, reqID := cs.respBody, cs.status, cs.upstreamReqID
		cs.mu.Unlock()
		if reqID != "" {
			w.Header().Set("x-upstream-request-id", reqID)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
		_, _ = cs.clientResp.Write(body)
		c.rec.HTTPStatus, c.rec.Status = status, "ok"
		return nil
	}
	cs.mu.Lock()
	u, set := cs.usage, cs.usageSet
	cs.mu.Unlock()
	if !set {
		u = FromCore(res.Usage)
		cs.setUsage(u, res.Model)
	}
	model := c.route.ID
	var out []byte
	switch endpoint {
	case endpointMessages:
		out = coreToAnthropic(res, model, u)
	case endpointResponses:
		out = coreToResponses(res, model, u)
	default:
		out = coreToChat(res, model, u)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
	_, _ = cs.clientResp.Write(out)
	c.rec.HTTPStatus, c.rec.Status = http.StatusOK, "ok"
	return nil
}

func (s *Server) callStream(ctx context.Context, w http.ResponseWriter, endpoint string, rm *gateway.RoutedModel, c *call, env envelope) *apiError {
	cs := c.cs
	events, err := rm.StreamWithTools(ctx, c.translated)
	if err != nil {
		return s.upstreamError(endpoint, c, err)
	}
	if cs.passthrough {
		var streamErr error
		for ev := range events {
			if ev.Err != nil {
				streamErr = ev.Err
			}
		}
		cs.mu.Lock()
		status, errMsg := cs.status, cs.streamErr
		cs.mu.Unlock()
		c.rec.HTTPStatus, c.rec.Status = status, "ok"
		if errMsg != "" {
			c.rec.Status, c.rec.ErrorCode = "upstream_error", "provider_error"
		}
		if streamErr != nil {
			c.rec.Status = "client_closed"
			if ctx.Err() == nil {
				c.rec.Status = "upstream_error"
				c.rec.ErrorCode = "stream_interrupted"
			}
		}
		return nil
	}
	sse := newSSEWriter(w, &cs.clientResp)
	var r streamRenderer
	switch endpoint {
	case endpointMessages:
		r = &anthropicStream{sse: sse, model: c.route.ID}
	case endpointResponses:
		r = &responsesStream{sse: sse, model: c.route.ID}
	default:
		r = &chatStream{sse: sse, model: c.route.ID, includeUsage: env.StreamOptions != nil && env.StreamOptions.IncludeUsage}
	}
	c.rec.HTTPStatus, c.rec.Status = http.StatusOK, "ok"
	for ev := range events {
		switch {
		case ev.Err != nil:
			msg := s.redact.string(ev.Err.Error())
			if ctx.Err() == nil {
				r.fail(msg)
				c.rec.Status, c.rec.ErrorCode = "upstream_error", "stream_interrupted"
			} else {
				c.rec.Status = "client_closed"
			}
		case ev.Response != nil:
			cs.mu.Lock()
			u, set := cs.usage, cs.usageSet
			cs.mu.Unlock()
			if !set {
				u = FromCore(ev.Response.Usage)
				cs.setUsage(u, ev.Response.Model)
			}
			r.finish(ev.Response, u)
		case ev.TextDelta != "":
			r.text(ev.TextDelta)
		}
	}
	return nil
}

var statusInErr = regexp.MustCompile(`(?:error|status) \(?(\d{3})\)?`)

// upstreamError maps a failed upstream call. Upstream client errors pass
// through (passthrough) or are reported as invalid requests (translated);
// a refused gateway key, server errors and connection failures become 502
// without the upstream's text.
func (s *Server) upstreamError(endpoint string, c *call, err error) *apiError {
	cs := c.cs
	cs.mu.Lock()
	status, body, ct, retry := cs.upstreamStatus, cs.upstreamErr, cs.upstreamCT, cs.retryAfter
	cs.mu.Unlock()
	if status == 0 {
		if m := statusInErr.FindStringSubmatch(err.Error()); m != nil {
			status, _ = strconv.Atoi(m[1])
		}
	}
	c.rec.Status = "upstream_error"
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		s.log.Error("modelgw: upstream refused the gateway's key", "provider", c.rec.Provider, "status", status, "request_id", c.rec.RequestID)
		return newAPIError(http.StatusBadGateway, "upstream_auth_failed", "the provider refused the gateway's credentials")
	case status == http.StatusTooManyRequests || status == 529:
		e := newAPIError(status, "rate_limited", "the provider is rate limiting; retry later")
		e.Type = "rate_limit_error"
		if n, err := strconv.Atoi(retry); err == nil {
			e.RetryAfter = n
		} else {
			e.RetryAfter = 20
		}
		if cs.passthrough && len(body) > 0 {
			e.Extra = map[string]any{"passthrough": s.redact.bytes(body), "content_type": ct}
		}
		return e
	case status >= 400 && status < 500:
		if cs.passthrough && len(body) > 0 {
			return &apiError{Status: status, Code: "upstream_rejected", Extra: map[string]any{"passthrough": s.redact.bytes(body), "content_type": ct}}
		}
		e := newAPIError(http.StatusBadRequest, "upstream_rejected", "%s", s.redact.string(trimErr(err.Error())))
		e.Type = "invalid_request_error"
		return e
	case status >= 500:
		return newAPIError(http.StatusBadGateway, "upstream_error", "the provider failed (%d)", status)
	}
	if errors.Is(err, context.Canceled) {
		c.rec.Status = "client_closed"
		return newAPIError(499, "client_closed", "the call was cancelled")
	}
	var ne net.Error
	if errors.As(err, &ne) || strings.Contains(err.Error(), "connection refused") || strings.Contains(err.Error(), "no such host") {
		return newAPIError(http.StatusBadGateway, "upstream_unreachable", "the provider could not be reached")
	}
	return newAPIError(http.StatusBadGateway, "upstream_error", "%s", s.redact.string(trimErr(err.Error())))
}

func trimErr(s string) string {
	s = strings.TrimPrefix(s, "gateway: ")
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// writeError renders an error as problem+json, inside the envelope the
// caller's SDK reads (Anthropic: {"type":"error","error":{...}}; OpenAI:
// {"error":{...}}). A passthrough upstream rejection is returned as the
// upstream sent it.
func (s *Server) writeError(w http.ResponseWriter, endpoint string, e *apiError, reqID string) {
	h := w.Header()
	h.Set("x-goflow-error", e.Code)
	h.Set("x-goflow-request-id", reqID)
	if e.RetryAfter > 0 {
		h.Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	if pt, ok := e.Extra["passthrough"].([]byte); ok {
		ct, _ := e.Extra["content_type"].(string)
		if ct == "" {
			ct = "application/json"
		}
		h.Set("Content-Type", ct)
		w.WriteHeader(e.Status)
		_, _ = w.Write(pt)
		return
	}
	status := e.Status
	if status == 499 {
		return // the client is gone
	}
	typ := e.Type
	if typ == "" {
		typ = e.Code
	}
	msg := s.redact.string(e.Msg)
	gf := map[string]any{"code": e.Code, "request_id": reqID}
	if e.Rule != "" {
		gf["rule"] = e.Rule
	}
	for k, v := range e.Extra {
		gf[k] = v
	}
	body := map[string]any{
		"title":  http.StatusText(status),
		"status": status,
		"code":   e.Code,
		"detail": msg,
		"goflow": gf,
	}
	if endpoint == endpointMessages {
		body["type"] = "error"
		body["error"] = map[string]any{"type": typ, "message": msg}
	} else {
		body["type"] = "https://goflow.dev/problems/" + e.Code
		body["error"] = map[string]any{"type": typ, "code": e.Code, "message": msg, "param": nil}
	}
	h.Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// finishRecord writes the transcript, emits the record and logs one line.
func (s *Server) finishRecord(ctx context.Context, c *call) {
	if c.res != nil {
		s.releaseBudget(c)
	}
	if s.cfg.Transcripts != nil && c.cs != nil {
		cs := c.cs
		t := &Transcript{
			ID: c.rec.ID, RequestID: c.rec.RequestID, Time: c.rec.Time, Endpoint: c.rec.Endpoint, Mode: c.rec.Mode,
			Route: c.rec.Route, Provider: c.rec.Provider, Model: c.rec.Model, Stream: c.rec.Stream,
			Team: c.rec.Team, Project: c.rec.Project, Mission: c.rec.Mission, Run: c.rec.Run, Job: c.rec.Job, Hire: c.rec.Hire,
			TokenID: c.rec.TokenID, Status: c.rec.Status, ErrorCode: c.rec.ErrorCode, HTTPStatus: c.rec.HTTPStatus,
			Request:          captureBody(s.redact.bytes(c.reqBody), false),
			UpstreamRequest:  captureBody(s.redact.bytes(cs.upReq.b), cs.upReq.truncated),
			UpstreamResponse: captureBody(s.redact.bytes(cs.upResp.b), cs.upResp.truncated),
			Response:         captureBody(s.redact.bytes(cs.clientResp.b), cs.clientResp.truncated),
			Usage:            c.rec.Usage, WeightedTokens: c.rec.WeightedTokens,
		}
		if len(cs.upReq.b) == 0 && !cs.passthrough {
			// The pkg/llm client of this adapter does not expose its wire
			// body; keep the provider-neutral request that it was given.
			if b, err := json.Marshal(map[string]any{"goflow_core_request": c.translated}); err == nil {
				t.UpstreamRequest = captureBody(s.redact.bytes(b), false)
			}
		}
		if ref, err := s.cfg.Transcripts.Write(ctx, t); err == nil {
			c.rec.TranscriptRef = ref
		} else {
			s.log.Error("modelgw: transcript not written", "request_id", c.rec.RequestID, "error", s.redact.string(err.Error()))
		}
	}
	if s.cfg.OnCall != nil {
		s.cfg.OnCall(c.rec)
	}
	s.log.Info("modelgw call",
		"request_id", c.rec.RequestID, "endpoint", c.rec.Endpoint, "mode", c.rec.Mode, "route", c.rec.Route,
		"provider", c.rec.Provider, "team", c.rec.Team, "project", c.rec.Project, "run", c.rec.Run,
		"status", c.rec.Status, "http_status", c.rec.HTTPStatus, "error_code", c.rec.ErrorCode, "stream", c.rec.Stream,
		"tokens_in", c.rec.Usage.PromptTokens(), "tokens_out", c.rec.Usage.OutputTokens, "weighted_tokens", c.rec.WeightedTokens,
		"queue_ms", c.rec.QueueMs, "latency_ms", c.rec.LatencyMs)
}

// serveCountTokens answers a prompt-size estimate (request bytes ÷ 3).
func (s *Server) serveCountTokens(w http.ResponseWriter, r *http.Request) {
	reqID := "gfgw_" + randomID(12)
	claims, aerr := s.authenticate(r)
	if aerr != nil {
		s.writeError(w, endpointMessages, aerr, reqID)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, s.cfg.MaxBodyBytes+1))
	if int64(len(body)) > s.cfg.MaxBodyBytes {
		s.writeError(w, endpointMessages, newAPIError(http.StatusRequestEntityTooLarge, "body_too_large", "request body is too large"), reqID)
		return
	}
	var env envelope
	_ = json.Unmarshal(body, &env)
	if _, _, aerr := s.routeFor(claims, env.Model); aerr != nil {
		s.writeError(w, endpointMessages, aerr, reqID)
		return
	}
	w.Header().Set("x-goflow-estimate", "true")
	writeJSON(w, http.StatusOK, map[string]any{"input_tokens": (len(body) + 2) / 3})
}

// serveModels lists the token's routes in a shape both SDKs read.
func (s *Server) serveModels(w http.ResponseWriter, r *http.Request) {
	reqID := "gfgw_" + randomID(12)
	claims, aerr := s.authenticate(r)
	if aerr != nil {
		s.writeError(w, endpointChat, aerr, reqID)
		return
	}
	var data []map[string]any
	for _, id := range claims.Routes {
		rt := s.reg.Route(id)
		if rt == nil || rt.Status != "active" {
			continue
		}
		data = append(data, map[string]any{"id": rt.ID, "object": "model", "type": "model", "display_name": rt.ID,
			"owned_by": rt.ProviderKey, "created": 0, "created_at": "1970-01-01T00:00:00Z",
			"context_window": rt.ContextWindow, "max_output_tokens": rt.MaxOutputTokens})
	}
	out := map[string]any{"object": "list", "data": data, "has_more": false}
	if len(data) > 0 {
		out["first_id"], out["last_id"] = data[0]["id"], data[len(data)-1]["id"]
	}
	writeJSON(w, http.StatusOK, out)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}
