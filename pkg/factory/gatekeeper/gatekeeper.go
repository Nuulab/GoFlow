// Package gatekeeper is the one MCP server agents are given: every tool
// they can reach goes through it, and nothing is reachable by default.
//
// It is built on GoFlow's pkg/mcp and pkg/mcp/toolhub:
//
//   - It wraps any toolhub.API (a *toolhub.Hub of providers, a remote
//     toolhub.Client) or a list of toolhub.Providers.
//   - Each hire gets a token (Tokens: HMAC-SHA256 signed, scoped to tool
//     selectors, with a TTL, revocable per token or per hire). Every call
//     re-verifies it, so a revoked or expired token fails on the next call.
//   - A call must be inside the token's scope and permitted by the policy
//     rules (pkg/factory/policy, action "mcp.tool_call", subjects hire:,
//     role:, team:, project:). Deny by default; a defer is a refusal.
//   - After the grant check it mints a per-call Permit (HMAC-SHA256 under a
//     key derived with PermitLabel, bound to the run, the tool and the
//     decision id, 60 seconds, single use), and the tool runs only with a
//     matching permit.
//   - Every call writes exactly one audit event (pkg/factory/audit,
//     action "mcp.tool_call", status ok, a problem code, or forbidden),
//     after the call, so refusals are recorded too.
//   - Handler serves Streamable HTTP. Each request is authenticated, and a
//     hire's tools/list shows only the tools it may call.
package gatekeeper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nuulab/goflow/pkg/factory/audit"
	"github.com/nuulab/goflow/pkg/factory/policy"
	"github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/mcp/toolhub"
)

// ActionToolCall is the policy action kind of a tool call, and the audit
// action of its event.
const ActionToolCall = "mcp.tool_call"

// ActionTokenRefused is the audit action of an HTTP request refused for its
// token before any tool was named.
const ActionTokenRefused = "mcp.token_refused"

// ErrForbidden is wrapped by every refusal of the grant check.
var ErrForbidden = errors.New("forbidden")

// Status values recorded in an event's detail.status.
const (
	StatusOK        = "ok"
	StatusForbidden = "forbidden"
)

// Config configures a Gatekeeper.
type Config struct {
	// Name and Version identify the MCP server (default
	// "goflow-gatekeeper", "1").
	Name, Version string
	// Instructions are sent to clients on initialize.
	Instructions string
	// Tools is the wrapped tool surface. When nil, Providers are put in a
	// new toolhub.Hub.
	Tools     toolhub.API
	Providers []toolhub.Provider
	// Rules are the grants. Nil denies everything.
	Rules *policy.RuleSet
	// Needs says how far calls of matching tools reach, by tool selector
	// (the most specific selector wins). A tool with no entry needs the
	// lowest of every limit.
	Needs map[string]policy.Limits
	// Tokens verifies hire tokens (required).
	Tokens *Tokens
	// PermitKey is the master key of per-call permits, at least 32 bytes
	// (required; keep it in a SecretStore).
	PermitKey []byte
	// PermitTTL defaults to DefaultPermitTTL.
	PermitTTL time.Duration
	// Audit receives one event per call (required).
	Audit *audit.Log
	// Now defaults to time.Now.
	Now func() time.Time
}

// Gatekeeper checks, permits, runs and audits tool calls.
type Gatekeeper struct {
	cfg     Config
	api     toolhub.API
	permits *Permits
}

// New validates cfg and returns a gatekeeper.
func New(cfg Config) (*Gatekeeper, error) {
	if cfg.Tokens == nil {
		return nil, errors.New("gatekeeper: Tokens is required")
	}
	if cfg.Audit == nil {
		return nil, errors.New("gatekeeper: Audit is required")
	}
	if cfg.Name == "" {
		cfg.Name = "goflow-gatekeeper"
	}
	if cfg.Version == "" {
		cfg.Version = "1"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	api := cfg.Tools
	if api == nil {
		hub := toolhub.New()
		for _, p := range cfg.Providers {
			if err := hub.Add(p); err != nil {
				return nil, err
			}
		}
		api = hub
	}
	permits, err := NewPermits(cfg.PermitKey, cfg.PermitTTL, cfg.Now)
	if err != nil {
		return nil, err
	}
	return &Gatekeeper{cfg: cfg, api: api, permits: permits}, nil
}

// Permits returns the permit authority (to check permits in your own tools).
func (g *Gatekeeper) Permits() *Permits { return g.permits }

// need returns the limits of the most specific Needs selector matching tool.
func (g *Gatekeeper) need(tool string) policy.Limits {
	best, bestLen := policy.Limits{}, -1
	for sel, l := range g.cfg.Needs {
		if !policy.SelectorMatches(sel, tool) {
			continue
		}
		n := len(sel)
		if !strings.HasSuffix(sel, "*") {
			n += 1 << 20 // an exact name beats any prefix
		}
		if n > bestLen {
			best, bestLen = l, n
		}
	}
	return best
}

func inScope(c Claims, tool string) bool {
	for _, sel := range c.Tools {
		if policy.SelectorMatches(sel, tool) {
			return true
		}
	}
	return false
}

// grant runs the grant check for an already verified token.
func (g *Gatekeeper) grant(c Claims, tool string) (policy.Decision, error) {
	if !inScope(c, tool) {
		return policy.Decision{Outcome: policy.Deny, RulesHash: g.cfg.Rules.Hash()}, fmt.Errorf("%w: %s is outside the token's scope", ErrForbidden, tool)
	}
	d := g.cfg.Rules.Evaluate(policy.Request{Action: ActionToolCall, Target: tool, Subjects: c.Subjects(), Need: g.need(tool)})
	switch d.Outcome {
	case policy.Permit:
		return d, nil
	case policy.Defer:
		return d, fmt.Errorf("%w: %s needs a person's decision (%s)", ErrForbidden, tool, d.Slot)
	default:
		parts := make([]string, len(d.Mismatches))
		for i, m := range d.Mismatches {
			parts[i] = m.String()
		}
		return d, fmt.Errorf("%w: %s: %s", ErrForbidden, tool, strings.Join(parts, "; "))
	}
}

// Call is the whole path of one tool call: verify the token, check the
// grant, mint a permit, run the tool with it, and write one audit event.
func (g *Gatekeeper) Call(ctx context.Context, token, tool string, args json.RawMessage) (json.RawMessage, error) {
	start := g.cfg.Now()
	ev := audit.Event{Action: ActionToolCall, Actor: "system:mcp-gatekeeper", ActorKind: "system", Target: "tool:" + tool}
	detail := map[string]any{"tool": tool}
	finish := func(out json.RawMessage, callErr error) (json.RawMessage, error) {
		detail["duration_ms"] = g.cfg.Now().Sub(start).Milliseconds()
		ev.Detail = detail
		if _, err := g.cfg.Audit.Append(ctx, ev); err != nil {
			return nil, fmt.Errorf("gatekeeper: the audit write failed, the result is withheld: %w", err)
		}
		return out, callErr
	}

	c, err := g.cfg.Tokens.Verify(token)
	if err != nil {
		ev.Outcome = audit.OutcomeRefused
		detail["status"], detail["problem"] = StatusForbidden, problemOf(err)
		return finish(nil, fmt.Errorf("%w: %v", ErrForbidden, err))
	}
	ev.Actor, ev.ActorKind = "agent:"+c.Hire, "agent"
	ev.EntityType, ev.EntityID, ev.ProjectID = "hire", c.Hire, c.Project
	detail["hire"], detail["token_id"] = c.Hire, c.ID
	if c.Run != "" {
		detail["run"] = c.Run
	}
	if c.Role != "" {
		detail["role"] = c.Role
	}

	d, err := g.grant(c, tool)
	ev.RulesHash = d.RulesHash
	if err != nil {
		ev.Outcome = audit.OutcomeRefused
		detail["status"], detail["problem"] = StatusForbidden, string(d.Outcome)
		if !inScope(c, tool) {
			detail["problem"] = "out_of_scope"
		}
		if len(d.Mismatches) > 0 {
			mm := make([]any, len(d.Mismatches))
			for i, m := range d.Mismatches {
				mm[i] = m.String()
			}
			detail["mismatches"] = mm
		}
		return finish(nil, err)
	}
	decision := randomID()
	pm := g.permits.Mint(c.Run, tool, decision)
	detail["decision_id"], detail["permit_id"], detail["rule"] = decision, pm.ID, d.Rule

	out, err := g.invoke(ctx, pm, c.Run, tool, args)
	ev.Outcome = audit.OutcomeAllowed
	if err != nil {
		detail["status"] = problemOf(err)
		detail["error"] = truncate(err.Error(), 300)
		if errors.Is(err, ErrPermitInvalid) {
			ev.Outcome = audit.OutcomeRefused
		}
		return finish(nil, err)
	}
	detail["status"] = StatusOK
	return finish(out, nil)
}

// invoke runs the tool only with a matching permit.
func (g *Gatekeeper) invoke(ctx context.Context, pm Permit, run, tool string, args json.RawMessage) (json.RawMessage, error) {
	if err := g.permits.Check(pm, run, tool); err != nil {
		return nil, err
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	return g.api.Call(withPermit(ctx, pm), tool, args)
}

func problemOf(err error) string {
	for _, e := range []error{ErrTokenExpired, ErrTokenRevoked, ErrTokenInvalid, ErrPermitInvalid} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if errors.Is(err, toolhub.ErrToolNotFound) {
		return "tool_not_found"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "tool_error"
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// Granted lists the tools a token may call now: in its scope and permitted
// by the rules.
func (g *Gatekeeper) Granted(ctx context.Context, token string) ([]toolhub.ToolInfo, error) {
	c, err := g.cfg.Tokens.Verify(token)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrForbidden, err)
	}
	return g.granted(ctx, c)
}

func (g *Gatekeeper) granted(ctx context.Context, c Claims) ([]toolhub.ToolInfo, error) {
	sums, err := g.api.Search(ctx, "", 10000)
	if err != nil && len(sums) == 0 {
		return nil, err
	}
	var names []string
	for _, s := range sums {
		if _, err := g.grant(c, s.Name); err == nil {
			names = append(names, s.Name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	infos, err := g.api.Describe(ctx, names...)
	if err != nil && len(infos) == 0 {
		return nil, err
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, nil
}

/* ───────────────────────── MCP over Streamable HTTP ───────────────────────── */

// Handler serves the gatekeeper as an MCP server over Streamable HTTP
// (stateless, so every request is authenticated on its own). A request
// without a valid "Authorization: Bearer <token>" is answered 401 and
// audited once as mcp.token_refused. tools/list shows only the hire's
// granted tools, and each tools/call goes through Call.
func (g *Gatekeeper) Handler() http.Handler {
	h := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		c, _ := r.Context().Value(claimsKey{}).(Claims)
		return g.serverFor(r.Context(), c)
	}, &sdk.StreamableHTTPOptions{Stateless: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearer(r)
		c, err := g.cfg.Tokens.Verify(token)
		if err != nil {
			_, aerr := g.cfg.Audit.Append(r.Context(), audit.Event{
				Action: ActionTokenRefused, Actor: "system:mcp-gatekeeper", ActorKind: "system", Outcome: audit.OutcomeRefused,
				Detail: map[string]any{"problem": problemOf(err), "remote": r.RemoteAddr},
			})
			if aerr != nil {
				http.Error(w, `{"error":"audit_unavailable"}`, http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="goflow-gatekeeper"`)
			http.Error(w, `{"error":"`+problemOf(err)+`"}`, http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), claimsKey{}, c)))
	})
}

type claimsKey struct{}

func bearer(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("Authorization"))
	if t, ok := strings.CutPrefix(v, "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

// serverFor builds the MCP server one hire sees: only its granted tools
// are listed. Every tools/call, for a listed tool or not, goes through
// Call with the request's own token, so a refusal is audited too.
func (g *Gatekeeper) serverFor(ctx context.Context, c Claims) *sdk.Server {
	srv := mcp.NewServer(g.cfg.Name, g.cfg.Version, &mcp.ServerOptions{Instructions: g.cfg.Instructions})
	infos, _ := g.granted(ctx, c)
	for _, info := range infos {
		t := &mcp.Tool{Name: info.Name, Description: info.Description, InputSchema: schemaOrEmpty(info.InputSchema)}
		if info.ReadOnly || info.Destructive {
			t.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: info.ReadOnly}
			if info.Destructive {
				yes := true
				t.Annotations.DestructiveHint = &yes
			}
		}
		srv.AddTool(t, g.callResult)
	}
	srv.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if r, ok := req.(*sdk.CallToolRequest); ok && method == "tools/call" {
				return g.callResult(ctx, r)
			}
			return next(ctx, method, req)
		}
	})
	return srv.Server
}

func (g *Gatekeeper) callResult(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	token := ""
	if req.Extra != nil && req.Extra.Header != nil {
		token = bearer(&http.Request{Header: req.Extra.Header})
	}
	out, err := g.Call(ctx, token, req.Params.Name, req.Params.Arguments)
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
	}
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}
	var structured any
	if json.Unmarshal(out, &structured) == nil {
		if _, ok := structured.(map[string]any); ok {
			res.StructuredContent = structured
		}
	}
	return res, nil
}

func schemaOrEmpty(s json.RawMessage) json.RawMessage {
	if len(s) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return s
}
