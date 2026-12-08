package gatekeeper

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/audit"
	"github.com/nuulab/goflow/pkg/factory/policy"
	"github.com/nuulab/goflow/pkg/mcp"
	"github.com/nuulab/goflow/pkg/mcp/toolhub"
)

var master = []byte("0123456789abcdef0123456789abcdef-master")

type fixture struct {
	gk     *Gatekeeper
	tokens *Tokens
	sink   *audit.MemorySink
	log    *audit.Log
	now    *fakeClock
	seen   *permitLog
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type permitLog struct {
	mu      sync.Mutex
	permits []Permit
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	clk := &fakeClock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	seen := &permitLog{}
	provider := toolhub.FuncProvider("github",
		toolhub.Func{Name: "search", Description: "Search issues", ReadOnly: true, Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			pm, ok := PermitFromContext(ctx)
			if !ok {
				return nil, errors.New("no permit")
			}
			seen.mu.Lock()
			seen.permits = append(seen.permits, pm)
			seen.mu.Unlock()
			var in struct {
				Q string `json:"q"`
			}
			_ = json.Unmarshal(args, &in)
			return map[string]any{"hits": 2, "q": in.Q}, nil
		}},
		toolhub.Func{Name: "delete_repo", Description: "Delete a repository", Destructive: true, Handler: func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"deleted": true}, nil
		}},
		toolhub.Func{Name: "fail", Description: "Always fails", Handler: func(context.Context, json.RawMessage) (any, error) {
			return nil, errors.New("upstream 502")
		}},
	)
	deploy := toolhub.FuncProvider("deploy", toolhub.Func{Name: "prod", Description: "Deploy to prod", Handler: func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	}})
	rules, err := policy.NewRuleSet(
		policy.Rule{ID: "builder-github", Action: ActionToolCall, Selector: "github.*", Subjects: []string{"role:builder"},
			Max: policy.Limits{Tier: policy.TierT2, Egress: policy.EgressAllowlist}},
		policy.Rule{ID: "no-delete", Action: ActionToolCall, Selector: "github.delete_*", Effect: policy.EffectDeny},
		policy.Rule{ID: "deploy-defers", Action: ActionToolCall, Selector: "deploy.*", Effect: policy.EffectDefer, Slot: "release_manager", Max: policy.Limits{Tier: policy.TierT3, Environment: policy.EnvProd}},
	)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := NewTokens(master, WithTokenClock(clk.Now))
	if err != nil {
		t.Fatal(err)
	}
	sink := audit.NewMemorySink()
	log := audit.New(sink, audit.WithClock(clk.Now))
	gk, err := New(Config{
		Providers: []toolhub.Provider{provider, deploy},
		Rules:     rules,
		Needs: map[string]policy.Limits{
			"github.*":    {Egress: policy.EgressAllowlist},
			"github.fail": {Egress: policy.EgressAllowlist, Tier: policy.TierT1},
			"deploy.prod": {Tier: policy.TierT3, Environment: policy.EnvProd},
		},
		Tokens: tokens, PermitKey: master, Audit: log, Now: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{gk: gk, tokens: tokens, sink: sink, log: log, now: clk, seen: seen}
}

func (f *fixture) token(t *testing.T, c Claims) string {
	t.Helper()
	tok, _, err := f.tokens.Issue(c, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (f *fixture) events(t *testing.T) []audit.Event {
	t.Helper()
	ev, err := f.sink.Events(context.Background(), audit.InstallChain, 1)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestTokens(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	tk, err := NewTokens(master, WithTokenClock(clk.Now))
	if err != nil {
		t.Fatal(err)
	}
	tok, c, err := tk.Issue(Claims{Hire: "h-1", Role: "builder", Project: "p", Tools: []string{"github.*"}}, time.Minute)
	if err != nil || !strings.HasPrefix(tok, TokenPrefix) || c.ID == "" || c.ExpiresAt-c.IssuedAt != 60 {
		t.Fatalf("%q %+v %v", tok, c, err)
	}
	got, err := tk.Verify(tok)
	if err != nil || got.Hire != "h-1" || !slices.Equal(got.Subjects(), []string{"hire:h-1", "role:builder", "project:p"}) {
		t.Fatalf("%+v %v", got, err)
	}
	other, _ := NewTokens([]byte(strings.Repeat("z", 32)))
	tampered := tok[:len(TokenPrefix)+2] + "x" + tok[len(TokenPrefix)+3:]
	for name, bad := range map[string]string{"empty": "", "prefix": strings.TrimPrefix(tok, TokenPrefix), "tampered": tampered, "no mac": strings.Split(tok, ".")[0]} {
		if _, err := tk.Verify(bad); !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := other.Verify(tok); !errors.Is(err, ErrTokenInvalid) {
		t.Error("another key verified the token")
	}
	clk.t = clk.t.Add(time.Minute)
	if _, err := tk.Verify(tok); !errors.Is(err, ErrTokenExpired) {
		t.Errorf("expired: %v", err)
	}
	tok2, c2, _ := tk.Issue(Claims{Hire: "h-2"}, time.Hour)
	tk.Revoke(c2.ID)
	if _, err := tk.Verify(tok2); !errors.Is(err, ErrTokenRevoked) {
		t.Errorf("revoked token: %v", err)
	}
	tok3, _, _ := tk.Issue(Claims{Hire: "h-3"}, time.Hour)
	tk.RevokeHire("h-3")
	if _, err := tk.Verify(tok3); !errors.Is(err, ErrTokenRevoked) {
		t.Errorf("revoked hire: %v", err)
	}
	clk.t = clk.t.Add(time.Second)
	tok4, _, _ := tk.Issue(Claims{Hire: "h-3"}, time.Hour)
	if _, err := tk.Verify(tok4); err != nil {
		t.Errorf("a token minted after the hire's revocation: %v", err)
	}
	if _, _, err := tk.Issue(Claims{}, time.Hour); err == nil {
		t.Error("token without a hire")
	}
	if _, _, err := tk.Issue(Claims{Hire: "x"}, 0); err == nil {
		t.Error("token without a ttl")
	}
	if _, err := NewTokens([]byte("short")); err == nil {
		t.Error("short key")
	}
}

func TestPermits(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	p, err := NewPermits(master, 0, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	pm := p.Mint("run-1", "github.search", "d-1")
	if pm.Expires != clk.t.Add(DefaultPermitTTL).Unix() {
		t.Fatal("ttl")
	}
	cases := []struct {
		name      string
		pm        Permit
		run, tool string
	}{
		{"wrong tool", pm, "run-1", "github.delete"},
		{"wrong run", pm, "run-2", "github.search"},
		{"tampered decision", func() Permit { x := pm; x.Decision = "d-2"; return x }(), "run-1", "github.search"},
		{"tampered tool", func() Permit { x := pm; x.Tool = "github.delete"; return x }(), "run-1", "github.delete"},
		{"bad mac", func() Permit { x := pm; x.MAC = "!!"; return x }(), "run-1", "github.search"},
	}
	for _, c := range cases {
		if err := p.Check(c.pm, c.run, c.tool); !errors.Is(err, ErrPermitInvalid) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if err := p.Check(pm, "run-1", "github.search"); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(pm, "run-1", "github.search"); !errors.Is(err, ErrPermitInvalid) {
		t.Fatal("a permit was used twice")
	}
	late := p.Mint("run-1", "x", "d")
	clk.t = clk.t.Add(DefaultPermitTTL)
	if err := p.Check(late, "run-1", "x"); !errors.Is(err, ErrPermitInvalid) {
		t.Fatal("an expired permit passed")
	}
	other, _ := NewPermits([]byte(strings.Repeat("q", 32)), time.Minute, clk.Now)
	if err := other.Check(other.Mint("r", "t", "d"), "r", "t"); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(other.Mint("r", "t", "d"), "r", "t"); !errors.Is(err, ErrPermitInvalid) {
		t.Fatal("a permit under another key passed")
	}
}

func TestCall(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	builder := f.token(t, Claims{Hire: "h-1", Role: "builder", Project: "", Run: "run-1", Tools: []string{"github.*", "deploy.*"}})
	narrow := f.token(t, Claims{Hire: "h-2", Role: "builder", Run: "run-2", Tools: []string{"github.fail"}})
	critic := f.token(t, Claims{Hire: "h-3", Role: "critic", Run: "run-3", Tools: []string{"*"}})
	cases := []struct {
		name    string
		token   string
		tool    string
		ok      bool
		outcome audit.Outcome
		status  string
		problem string
	}{
		{"permitted", builder, "github.search", true, audit.OutcomeAllowed, StatusOK, ""},
		{"tool error", builder, "github.fail", false, audit.OutcomeAllowed, "tool_error", ""},
		{"deny rule", builder, "github.delete_repo", false, audit.OutcomeRefused, StatusForbidden, "deny"},
		{"defer is a refusal", builder, "deploy.prod", false, audit.OutcomeRefused, StatusForbidden, "defer"},
		{"out of scope", narrow, "github.search", false, audit.OutcomeRefused, StatusForbidden, "out_of_scope"},
		{"policy has no rule for the role", critic, "github.search", false, audit.OutcomeRefused, StatusForbidden, "deny"},
		{"unknown tool in scope", builder, "github.nope", false, audit.OutcomeAllowed, "tool_not_found", ""},
		{"no token", "", "github.search", false, audit.OutcomeRefused, StatusForbidden, "token_invalid"},
		{"garbage token", "gfmcp_x.y", "github.search", false, audit.OutcomeRefused, StatusForbidden, "token_invalid"},
	}
	for i, c := range cases {
		out, err := f.gk.Call(ctx, c.token, c.tool, json.RawMessage(`{"q":"flaky"}`))
		if (err == nil) != c.ok {
			t.Errorf("%s: err %v", c.name, err)
		}
		if !c.ok && c.status == StatusForbidden && !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: not ErrForbidden: %v", c.name, err)
		}
		if c.ok && !strings.Contains(string(out), `"hits":2`) {
			t.Errorf("%s: out %s", c.name, out)
		}
		evs := f.events(t)
		if len(evs) != i+1 {
			t.Fatalf("%s: %d audit events after %d calls", c.name, len(evs), i+1)
		}
		e := evs[i]
		if e.Action != ActionToolCall || e.Outcome != c.outcome || e.Detail["status"] != c.status || e.Detail["tool"] != c.tool {
			t.Errorf("%s: event %+v", c.name, e)
		}
		if c.problem != "" && e.Detail["problem"] != c.problem {
			t.Errorf("%s: problem %v, want %s", c.name, e.Detail["problem"], c.problem)
		}
		if c.token == builder && (e.Actor != "agent:h-1" || e.RulesHash == "") {
			t.Errorf("%s: actor %q rules hash %q", c.name, e.Actor, e.RulesHash)
		}
		if c.ok && (e.Detail["permit_id"] == nil || e.Detail["decision_id"] == nil) {
			t.Errorf("%s: no permit recorded", c.name)
		}
	}
	// The tool saw a permit bound to its run and tool.
	if len(f.seen.permits) != 1 || f.seen.permits[0].Run != "run-1" || f.seen.permits[0].Tool != "github.search" {
		t.Fatalf("permits %+v", f.seen.permits)
	}
	// A permit is spent by its call.
	if err := f.gk.Permits().Check(f.seen.permits[0], "run-1", "github.search"); !errors.Is(err, ErrPermitInvalid) {
		t.Fatal("the call's permit can be reused")
	}
	// Revocation takes effect on the very next call.
	c, _ := f.tokens.Verify(builder)
	f.tokens.Revoke(c.ID)
	if _, err := f.gk.Call(ctx, builder, "github.search", nil); !errors.Is(err, ErrTokenRevoked) && !strings.Contains(err.Error(), "token_revoked") {
		t.Fatalf("revoked: %v", err)
	}
	// The audit chain verifies.
	if err := f.log.Verify(ctx, audit.InstallChain, nil); err != nil {
		t.Fatal(err)
	}
	// Granted lists exactly the callable tools.
	infos, err := f.gk.Granted(ctx, narrow)
	if err != nil || len(infos) != 1 || infos[0].Name != "github.fail" {
		t.Fatalf("%+v %v", infos, err)
	}
	if infos, _ := f.gk.Granted(ctx, critic); len(infos) != 0 {
		t.Fatalf("critic sees %+v", infos)
	}
}

func TestNew(t *testing.T) {
	tk, _ := NewTokens(master)
	log := audit.New(audit.NewMemorySink())
	if _, err := New(Config{Audit: log, PermitKey: master}); err == nil {
		t.Fatal("no tokens")
	}
	if _, err := New(Config{Tokens: tk, PermitKey: master}); err == nil {
		t.Fatal("no audit")
	}
	if _, err := New(Config{Tokens: tk, Audit: log, PermitKey: []byte("short")}); err == nil {
		t.Fatal("short permit key")
	}
	// No rules: nothing is reachable.
	gk, err := New(Config{Tokens: tk, Audit: log, PermitKey: master, Providers: []toolhub.Provider{toolhub.FuncProvider("x", toolhub.Func{Name: "y", Handler: func(context.Context, json.RawMessage) (any, error) { return "ok", nil }})}})
	if err != nil {
		t.Fatal(err)
	}
	tok, _, _ := tk.Issue(Claims{Hire: "h", Tools: []string{"*"}}, time.Hour)
	if _, err := gk.Call(context.Background(), tok, "x.y", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("no rules permitted a call: %v", err)
	}
}

// TestMCPHandler drives the gatekeeper with GoFlow's real MCP client over
// Streamable HTTP.
func TestMCPHandler(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	srv := httptest.NewServer(f.gk.Handler())
	defer srv.Close()

	connect := func(token string) (*mcp.Client, error) {
		return mcp.Connect(ctx, mcp.ServerConfig{Name: "gk", URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer " + token}, Timeout: 10 * time.Second})
	}
	builderTok, builderClaims, _ := f.tokens.Issue(Claims{Hire: "h-1", Role: "builder", Run: "run-1", Tools: []string{"github.*"}}, time.Hour)
	cl, err := connect(builderTok)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	tools, err := cl.ListTools(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools {
		names = append(names, tl.Name)
	}
	if !slices.Equal(names, []string{"github.fail", "github.search"}) {
		t.Fatalf("listed %v", names)
	}
	res, err := cl.CallTool(ctx, "github.search", map[string]any{"q": "login"})
	if err != nil || res.IsError || !strings.Contains(string(res.JSON()), `"q":"login"`) {
		t.Fatalf("%+v %v", res, err)
	}
	// A tool that is not listed is still refused and audited.
	res, err = cl.CallTool(ctx, "github.delete_repo", map[string]any{})
	if err != nil || !res.IsError || !strings.Contains(res.Text, "forbidden") {
		t.Fatalf("delete: %+v %v", res, err)
	}
	res, _ = cl.CallTool(ctx, "github.fail", map[string]any{})
	if !res.IsError || !strings.Contains(res.Text, "upstream 502") {
		t.Fatalf("fail: %+v", res)
	}
	calls := 0
	for _, e := range f.events(t) {
		if e.Action == ActionToolCall {
			calls++
		}
	}
	if calls != 3 {
		t.Fatalf("%d tool-call events for 3 calls", calls)
	}
	// Revoke the hire: the next request is refused at the door.
	f.tokens.RevokeHire(builderClaims.Hire)
	if _, err := cl.CallTool(ctx, "github.search", map[string]any{}); err == nil {
		t.Fatal("a revoked hire's call went through")
	}
	// A bad token never connects, and each refused request is audited.
	before := len(f.events(t))
	if _, err := connect("gfmcp_bad.token"); err == nil {
		t.Fatal("connected with a bad token")
	}
	refused := 0
	for _, e := range f.events(t)[before:] {
		if e.Action == ActionTokenRefused && e.Outcome == audit.OutcomeRefused {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("no refusal event")
	}
	// A plain HTTP request without a token: 401, and exactly one event.
	before = len(f.events(t))
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if after := f.events(t); len(after) != before+1 || after[before].Action != ActionTokenRefused {
		t.Fatalf("%d events for one refused request", len(after)-before)
	}
	if err := f.log.Verify(ctx, audit.InstallChain, nil); err != nil {
		t.Fatal(err)
	}
}
