package modelgw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Adapters: the wire protocol the gateway speaks upstream for a route.
const (
	AdapterAnthropic       = "anthropic"        // Anthropic Messages; /v1/messages passes through byte for byte
	AdapterOpenAIResponses = "openai_responses" // OpenAI Responses; /v1/responses passes through
	AdapterOpenAIChat      = "openai_chat"      // OpenAI Chat Completions; /v1/chat/completions passes through
	AdapterAggregator      = "aggregator"       // Chat Completions with one pinned upstream (OpenRouter style)
	AdapterGemini          = "gemini"           // Google Gemini, translated through pkg/llm/gemini
)

// Registry is the model registry: providers and the routes that reach their
// models. A role's settings name a route, never a model; the run token
// carries the routes its job may use.
//
// The file format is YAML or JSON. Two shapes are accepted: the main one
// (providers: [...], routes: [...]) and a per-provider file
// (provider: {...}, models: [...], routes: [...]), whose models fill each route's context window and output limit.
type Registry struct {
	SchemaVersion string     `json:"schema_version,omitempty" yaml:"schema_version,omitempty"`
	Providers     []Provider `json:"providers" yaml:"providers"`
	Routes        []Route    `json:"routes" yaml:"routes"`

	routes    map[string]*Route
	providers map[string]*Provider
}

// Provider is a model provider and the key the gateway holds for it.
type Provider struct {
	Key     string `json:"key" yaml:"key"`
	Name    string `json:"name,omitempty" yaml:"name,omitempty"`
	WireAPI string `json:"wire_api,omitempty" yaml:"wire_api,omitempty"`
	// BaseURL is the API root as the provider's SDK takes it:
	// https://api.anthropic.com (no /v1) for Anthropic, and
	// https://api.openai.com/v1 for OpenAI-shaped APIs.
	BaseURL string `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	// KeyRef names the API key for the SecretFunc: env://NAME, a bare
	// environment variable name, or any reference your SecretFunc resolves.
	// Default: <KEY>_API_KEY (ANTHROPIC_API_KEY, OPENAI_API_KEY, ...).
	KeyRef     string `json:"key_ref,omitempty" yaml:"key_ref,omitempty"`
	DataRegion string `json:"data_region,omitempty" yaml:"data_region,omitempty"`
	// CostPer1K is passed to pkg/gateway for its cost estimates (USD per 1K tokens).
	CostPer1K float64 `json:"cost_per_1k,omitempty" yaml:"cost_per_1k,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty" yaml:"enabled,omitempty"`
}

// Route is one model_route row: one model, one provider, one adapter, one
// upstream, its weights and its limits.
type Route struct {
	ID          string   `json:"id" yaml:"id"`
	ModelID     string   `json:"model_id" yaml:"model_id"`
	ProviderKey string   `json:"provider_key" yaml:"provider_key"`
	Adapter     string   `json:"adapter" yaml:"adapter"`
	Upstream    Upstream `json:"upstream,omitempty" yaml:"upstream,omitempty"`
	Weights     *Weights `json:"weights,omitempty" yaml:"weights,omitempty"`
	// ConfiguredLimits bound the route where the provider sends no
	// rate-limit headers; MaxConcurrent is enforced by the gateway's queue.
	ConfiguredLimits struct {
		RPM           int `json:"rpm,omitempty" yaml:"rpm,omitempty"`
		TPM           int `json:"tpm,omitempty" yaml:"tpm,omitempty"`
		MaxConcurrent int `json:"max_concurrent,omitempty" yaml:"max_concurrent,omitempty"`
	} `json:"configured_limits,omitempty" yaml:"configured_limits,omitempty"`
	ContextWindow   int `json:"context_window,omitempty" yaml:"context_window,omitempty"`
	MaxOutputTokens int `json:"max_output_tokens,omitempty" yaml:"max_output_tokens,omitempty"`
	// Strips lists what a translated route may silently drop (recorded on
	// each call): betas, cache_control, top_k, thinking, metadata.
	Strips []string `json:"strips,omitempty" yaml:"strips,omitempty"`
	// CachingKind is informational (explicit, automatic, none).
	CachingKind string `json:"caching_kind,omitempty" yaml:"caching_kind,omitempty"`
	// UsageDialect selects the Chat usage normalisation: openai (default),
	// reasoning_separate or deepseek.
	UsageDialect string `json:"usage_dialect,omitempty" yaml:"usage_dialect,omitempty"`
	Status       string `json:"status,omitempty" yaml:"status,omitempty"` // active (default) or disabled
}

// Upstream is where a route's calls go.
type Upstream struct {
	// BaseURLRef is an https base URL (http only for loopback) or a
	// secret:// reference resolved by the SecretFunc. Empty: the provider's.
	BaseURLRef string `json:"base_url_ref,omitempty" yaml:"base_url_ref,omitempty"`
	// ProviderOrder pins an aggregator route to one upstream provider; it
	// is sent with allow_fallbacks false and require_parameters true.
	ProviderOrder []string `json:"provider_order,omitempty" yaml:"provider_order,omitempty"`
	// DataPolicy (deny or zero_retention) for aggregator routes.
	DataPolicy string `json:"data_policy,omitempty" yaml:"data_policy,omitempty"`
}

// Weights hold, per size tier, one weight per token class relative to the
// default route's uncached input token (1.0). Budgets move by
// Σ(class tokens × weight).
type Weights struct {
	Tiers []Tier `json:"tiers" yaml:"tiers"`
}

// Tier is a weight set that applies to a whole request once its prompt is
// at most MaxInputTokens (nil: the last tier, no upper bound).
type Tier struct {
	Name           string  `json:"name" yaml:"name"`
	MaxInputTokens *int64  `json:"max_input_tokens" yaml:"max_input_tokens"`
	UncachedInput  float64 `json:"uncached_input" yaml:"uncached_input"`
	CacheWrite5m   float64 `json:"cache_write_5m" yaml:"cache_write_5m"`
	CacheWrite1h   float64 `json:"cache_write_1h" yaml:"cache_write_1h"`
	CacheRead      float64 `json:"cache_read" yaml:"cache_read"`
	Output         float64 `json:"output" yaml:"output"`
}

// UnitTier weighs every token class 1.0; routes without weights use it.
var UnitTier = Tier{Name: "unit", UncachedInput: 1, CacheWrite5m: 1, CacheWrite1h: 1, CacheRead: 1, Output: 1}

// TierFor picks the tier for a request whose prompt is promptTokens.
func (w *Weights) TierFor(promptTokens int64) Tier {
	if w == nil || len(w.Tiers) == 0 {
		return UnitTier
	}
	for _, t := range w.Tiers {
		if t.MaxInputTokens == nil || promptTokens <= *t.MaxInputTokens {
			return t
		}
	}
	return w.Tiers[len(w.Tiers)-1]
}

// Weighted is Σ(class tokens × weight), rounded up.
func (t Tier) Weighted(u Usage) int64 {
	v := float64(u.InputTokens)*t.UncachedInput + float64(u.CacheWrite5m)*t.CacheWrite5m +
		float64(u.CacheWrite1h)*t.CacheWrite1h + float64(u.CacheRead)*t.CacheRead + float64(u.OutputTokens)*t.Output
	return int64(math.Ceil(v - 1e-9))
}

// Estimate is the reservation for a call: the input estimate at the tier's
// highest input-class weight plus the output cap at the output weight.
func (t Tier) Estimate(inputTokens, maxOutput int64) int64 {
	in := math.Max(math.Max(t.UncachedInput, t.CacheWrite5m), math.Max(t.CacheWrite1h, t.CacheRead))
	return int64(math.Ceil(float64(inputTokens)*in + float64(maxOutput)*t.Output))
}

// registryFile is the union of both accepted shapes.
type registryFile struct {
	SchemaVersion string     `json:"schema_version" yaml:"schema_version"`
	Provider      *Provider  `json:"provider" yaml:"provider"`
	Providers     []Provider `json:"providers" yaml:"providers"`
	Models        []struct {
		ID              string `json:"id" yaml:"id"`
		ContextWindow   int    `json:"context_window" yaml:"context_window"`
		MaxOutputTokens int    `json:"max_output_tokens" yaml:"max_output_tokens"`
	} `json:"models" yaml:"models"`
	Routes []Route `json:"routes" yaml:"routes"`
}

// ParseRegistry parses one registry file (YAML or JSON).
func ParseRegistry(data []byte) (*Registry, error) {
	var f registryFile
	trim := bytes.TrimSpace(data)
	if len(trim) > 0 && trim[0] == '{' {
		if err := json.Unmarshal(trim, &f); err != nil {
			return nil, err
		}
	} else if err := yaml.Unmarshal(trim, &f); err != nil {
		return nil, err
	}
	r := &Registry{SchemaVersion: f.SchemaVersion, Providers: f.Providers, Routes: f.Routes}
	if f.Provider != nil {
		r.Providers = append(r.Providers, *f.Provider)
	}
	for i := range r.Routes {
		rt := &r.Routes[i]
		for _, m := range f.Models {
			if m.ID == rt.ModelID {
				if rt.ContextWindow == 0 {
					rt.ContextWindow = m.ContextWindow
				}
				if rt.MaxOutputTokens == 0 {
					rt.MaxOutputTokens = m.MaxOutputTokens
				}
			}
		}
	}
	return r, nil
}

// LoadRegistry reads and merges registry files (a directory loads every
// *.yaml, *.yml and *.json in it) and validates the result.
func LoadRegistry(paths ...string) (*Registry, error) {
	merged := &Registry{}
	var files []string
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			files = append(files, p)
			continue
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && (ext == ".yaml" || ext == ".yml" || ext == ".json") {
				files = append(files, filepath.Join(p, e.Name()))
			}
		}
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		r, err := ParseRegistry(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		merged.Providers = append(merged.Providers, r.Providers...)
		merged.Routes = append(merged.Routes, r.Routes...)
	}
	if err := merged.Validate(); err != nil {
		return nil, err
	}
	return merged, nil
}

// Validate checks the registry and indexes it. It is called by LoadRegistry
// and by New.
func (r *Registry) Validate() error {
	r.providers = map[string]*Provider{}
	r.routes = map[string]*Route{}
	for i := range r.Providers {
		p := &r.Providers[i]
		p.Key = strings.ToLower(strings.TrimSpace(p.Key))
		if p.Key == "" {
			return fmt.Errorf("registry: provider %d has no key", i)
		}
		if _, dup := r.providers[p.Key]; dup {
			return fmt.Errorf("registry: provider %q is defined twice", p.Key)
		}
		if p.BaseURL != "" {
			if err := checkBaseURL(p.BaseURL); err != nil {
				return fmt.Errorf("registry: provider %q: %w", p.Key, err)
			}
		}
		r.providers[p.Key] = p
	}
	for i := range r.Routes {
		rt := &r.Routes[i]
		if rt.ID == "" || rt.ModelID == "" {
			return fmt.Errorf("registry: route %d needs id and model_id", i)
		}
		if _, dup := r.routes[rt.ID]; dup {
			return fmt.Errorf("registry: route %q is defined twice", rt.ID)
		}
		rt.ProviderKey = strings.ToLower(rt.ProviderKey)
		if r.providers[rt.ProviderKey] == nil {
			return fmt.Errorf("registry: route %q names unknown provider %q", rt.ID, rt.ProviderKey)
		}
		switch rt.Adapter {
		case AdapterAnthropic, AdapterOpenAIResponses, AdapterOpenAIChat, AdapterAggregator, AdapterGemini:
		default:
			return fmt.Errorf("registry: route %q: unknown adapter %q", rt.ID, rt.Adapter)
		}
		if rt.Adapter == AdapterAggregator {
			if len(rt.Upstream.ProviderOrder) != 1 {
				return fmt.Errorf("registry: aggregator route %q must pin exactly one upstream provider (upstream.provider_order)", rt.ID)
			}
			if isAliasModel(rt.ModelID) {
				return fmt.Errorf("registry: aggregator route %q: model id %q is an alias, not an exact snapshot (rule alias_model)", rt.ID, rt.ModelID)
			}
		}
		if rt.Status == "" {
			rt.Status = "active"
		}
		if rt.Status != "active" && rt.Status != "disabled" {
			return fmt.Errorf("registry: route %q: status must be active or disabled", rt.ID)
		}
		if ref := rt.Upstream.BaseURLRef; ref != "" && !strings.HasPrefix(ref, "secret://") {
			if err := checkBaseURL(ref); err != nil {
				return fmt.Errorf("registry: route %q: %w", rt.ID, err)
			}
		}
		if rt.Weights != nil {
			if len(rt.Weights.Tiers) == 0 {
				return fmt.Errorf("registry: route %q: weights need at least one tier", rt.ID)
			}
			var prev int64 = -1
			for j, t := range rt.Weights.Tiers {
				for _, w := range []float64{t.UncachedInput, t.CacheWrite5m, t.CacheWrite1h, t.CacheRead, t.Output} {
					if !(w > 0) {
						return fmt.Errorf("registry: route %q tier %q: every weight must be > 0", rt.ID, t.Name)
					}
				}
				last := j == len(rt.Weights.Tiers)-1
				if t.MaxInputTokens == nil && !last {
					return fmt.Errorf("registry: route %q: only the last tier may have no max_input_tokens", rt.ID)
				}
				if t.MaxInputTokens != nil {
					if *t.MaxInputTokens <= prev {
						return fmt.Errorf("registry: route %q: tiers must grow by max_input_tokens", rt.ID)
					}
					prev = *t.MaxInputTokens
				}
			}
		}
		r.routes[rt.ID] = rt
	}
	return nil
}

// isAliasModel reports a moving model alias rather than an exact snapshot.
func isAliasModel(id string) bool {
	base := strings.ToLower(id[strings.LastIndex(id, "/")+1:])
	switch base {
	case "opus", "sonnet", "haiku", "latest", "default":
		return true
	}
	return strings.HasSuffix(base, "-latest") || strings.HasSuffix(base, ":latest")
}

func checkBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid base URL %q", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		h := u.Hostname()
		if h == "localhost" || h == "127.0.0.1" || h == "::1" {
			return nil
		}
	}
	return fmt.Errorf("base URL %q must be https (http only for loopback)", raw)
}

// Route returns a route by id.
func (r *Registry) Route(id string) *Route { return r.routes[id] }

// Provider returns a provider by key.
func (r *Registry) Provider(key string) *Provider { return r.providers[strings.ToLower(key)] }

func (p *Provider) enabled() bool { return p.Enabled == nil || *p.Enabled }

func (p *Provider) keyRef() string {
	if p.KeyRef != "" {
		return p.KeyRef
	}
	return "env://" + strings.ToUpper(p.Key) + "_API_KEY"
}

// defaultBaseURL is the API root per adapter when neither route nor provider sets one.
func defaultBaseURL(adapter string) string {
	switch adapter {
	case AdapterAnthropic:
		return "https://api.anthropic.com"
	case AdapterGemini:
		return "https://generativelanguage.googleapis.com/v1beta"
	}
	return "https://api.openai.com/v1"
}
