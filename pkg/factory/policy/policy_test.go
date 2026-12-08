package policy

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func ptr[T any](v T) *T { return &v }

func TestEnums(t *testing.T) {
	for _, s := range []string{"none", "t0", "t1", "t2", "t3"} {
		v, err := ParseTier(s)
		if err != nil || v.String() != s {
			t.Errorf("tier %s: %v %v", s, v, err)
		}
	}
	if !(TierNone < TierT0 && TierT0 < TierT1 && TierT2 < TierT3) {
		t.Fatal("tiers are not ordered")
	}
	if !(EnvNone < EnvLocal && EnvLocal < EnvPreview && EnvPreview < EnvUAT && EnvUAT < EnvProd) {
		t.Fatal("environments are not ordered")
	}
	if !(SecretsNone < SecretsReference && SecretsReference < SecretsRead && SecretsRead < SecretsWrite) {
		t.Fatal("secrets are not ordered")
	}
	if !(EgressNone < EgressInternal && EgressInternal < EgressAllowlist && EgressAllowlist < EgressOpen) {
		t.Fatal("egress is not ordered")
	}
	for _, bad := range []func() error{
		func() error { _, err := ParseTier("t4"); return err },
		func() error { _, err := ParseEnvironment("staging"); return err },
		func() error { _, err := ParseSecrets("all"); return err },
		func() error { _, err := ParseEgress("wide"); return err },
	} {
		if bad() == nil {
			t.Error("an unknown name parsed")
		}
	}
	raw, _ := json.Marshal(Limits{Tier: TierT2, Environment: EnvProd, Secrets: SecretsRead, Egress: EgressOpen})
	if string(raw) != `{"tier":"t2","environment":"prod","secrets":"read","egress":"open"}` {
		t.Fatalf("limits json %s", raw)
	}
	var back Limits
	if err := json.Unmarshal(raw, &back); err != nil || back.Egress != EgressOpen {
		t.Fatal(err)
	}
	if _, err := json.Marshal(Tier(9)); err == nil {
		t.Fatal("invalid tier marshalled")
	}
}

func TestSelectorMatches(t *testing.T) {
	cases := []struct {
		sel, val string
		want     bool
	}{
		{"*", "", true},
		{"*", "anything", true},
		{"github.*", "github.search", true},
		{"github.*", "github.", true},
		{"github.*", "gitlab.search", false},
		{"github.search", "github.search", true},
		{"github.search", "github.search2", false},
		{"github.search", "github.*", false},
		{"", "", true},
		{"", "x", false},
	}
	for _, c := range cases {
		if got := SelectorMatches(c.sel, c.val); got != c.want {
			t.Errorf("SelectorMatches(%q, %q) = %v", c.sel, c.val, got)
		}
	}
	within := []struct {
		inner, outer string
		want         bool
	}{
		{"github.read_*", "github.*", true},
		{"github.read", "github.*", true},
		{"github.*", "github.*", true},
		{"git*", "github.*", false},
		{"*", "github.*", false},
		{"github.read", "github.read", true},
		{"github.*", "github.read", false},
		{"anything", "*", true},
	}
	for _, c := range within {
		if got := selectorWithin(c.inner, c.outer); got != c.want {
			t.Errorf("selectorWithin(%q, %q) = %v", c.inner, c.outer, got)
		}
	}
}

func baseRules() []Rule {
	return []Rule{
		{ID: "builder-github", Action: "mcp.tool_call", Selector: "github.*", Subjects: []string{"role:builder"},
			Max: Limits{Tier: TierT2, Environment: EnvPreview, Secrets: SecretsReference, Egress: EgressAllowlist}},
		{ID: "builder-deploy", Action: "mcp.tool_call", Selector: "deploy.*", Subjects: []string{"role:builder"},
			Effect: EffectDefer, Slot: "release_manager", Max: Limits{Tier: TierT3, Environment: EnvProd, Secrets: SecretsRead, Egress: EgressOpen}},
		{ID: "anyone-read", Action: "mcp.tool_call", Selector: "docs.read", Max: Limits{Tier: TierT3}},
		{ID: "lead-approve", Action: "approval.*", Selector: "plan", Subjects: []string{"role:lead", "hire:h-1"}, Max: Limits{Tier: TierT1}},
	}
}

func TestEvaluate(t *testing.T) {
	rs, err := NewRuleSet(baseRules()...)
	if err != nil {
		t.Fatal(err)
	}
	builder := []string{"hire:h-9", "role:builder"}
	cases := []struct {
		name  string
		req   Request
		out   Outcome
		slot  string
		rule  string
		codes []string
	}{
		{"within every limit", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Tier: TierT1, Environment: EnvLocal, Egress: EgressAllowlist}}, Permit, "", "builder-github", nil},
		{"at every max", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Tier: TierT2, Environment: EnvPreview, Secrets: SecretsReference, Egress: EgressAllowlist}}, Permit, "", "builder-github", nil},
		{"zero need", Request{Action: "mcp.tool_call", Target: "github.x", Subjects: builder}, Permit, "", "builder-github", nil},
		{"tier over", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Tier: TierT3}}, Deny, "", "", []string{LimitTier}},
		{"every limit over", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Tier: TierT3, Environment: EnvProd, Secrets: SecretsWrite, Egress: EgressOpen}}, Deny, "", "", []string{LimitTier, LimitEnvironment, LimitSecrets, LimitEgress}},
		{"environment over", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Environment: EnvUAT}}, Deny, "", "", []string{LimitEnvironment}},
		{"secrets over", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Secrets: SecretsRead}}, Deny, "", "", []string{LimitSecrets}},
		{"egress over", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Egress: EgressOpen}}, Deny, "", "", []string{LimitEgress}},
		{"wrong subject", Request{Action: "mcp.tool_call", Target: "github.search", Subjects: []string{"role:critic"}}, Deny, "", "", []string{CodeNoRule}},
		{"no subject", Request{Action: "mcp.tool_call", Target: "github.search"}, Deny, "", "", []string{CodeNoRule}},
		{"unknown action kind", Request{Action: "secrets.read", Target: "github.search", Subjects: builder}, Deny, "", "", []string{CodeNoRule}},
		{"unknown target", Request{Action: "mcp.tool_call", Target: "slack.post", Subjects: builder}, Deny, "", "", []string{CodeNoRule}},
		{"defer rule", Request{Action: "mcp.tool_call", Target: "deploy.prod", Subjects: builder, Need: Limits{Tier: TierT3, Environment: EnvProd}}, Defer, "release_manager", "builder-deploy", nil},
		{"defer rule over its limits", Request{Action: "mcp.tool_call", Target: "deploy.prod", Subjects: builder, Need: Limits{Secrets: SecretsWrite}}, Deny, "", "", []string{LimitSecrets}},
		{"subjectless rule", Request{Action: "mcp.tool_call", Target: "docs.read", Subjects: []string{"role:anyone"}, Need: Limits{Tier: TierT3}}, Permit, "", "anyone-read", nil},
		{"wildcard action", Request{Action: "approval.plan", Target: "plan", Subjects: []string{"hire:h-1"}}, Permit, "", "lead-approve", nil},
		{"wildcard action over", Request{Action: "approval.plan", Target: "plan", Subjects: []string{"role:lead"}, Need: Limits{Tier: TierT2}}, Deny, "", "", []string{LimitTier}},
	}
	for _, c := range cases {
		d := rs.Evaluate(c.req)
		if d.Outcome != c.out || d.Slot != c.slot || d.Rule != c.rule || !slices.Equal(d.Codes(), c.codes) {
			t.Errorf("%s: got %+v, want %s slot=%q rule=%q codes=%v", c.name, d, c.out, c.slot, c.rule, c.codes)
		}
		if d.RulesHash != rs.EffectiveHash {
			t.Errorf("%s: rules hash %q", c.name, d.RulesHash)
		}
	}
	// A denial names the rule and both values.
	d := rs.Evaluate(Request{Action: "mcp.tool_call", Target: "github.search", Subjects: builder, Need: Limits{Tier: TierT3}})
	if s := d.Mismatches[0].String(); s != "rule builder-github: tier t3 above max t2" {
		t.Errorf("mismatch text %q", s)
	}
	// Nil and empty sets deny everything.
	var none *RuleSet
	if d := none.Evaluate(Request{Action: "x"}); d.Outcome != Deny {
		t.Error("nil rule set permitted")
	}
	empty, _ := NewRuleSet()
	if d := empty.Evaluate(Request{Action: "x", Target: "y"}); d.Outcome != Deny || d.Codes()[0] != CodeNoRule {
		t.Error("empty rule set permitted")
	}
}

func TestEvaluatePrecedence(t *testing.T) {
	rs, err := NewRuleSet(
		Rule{ID: "a-defer", Action: "x", Selector: "*", Effect: EffectDefer, Max: Limits{Tier: TierT3}},
		Rule{ID: "b-permit", Action: "x", Selector: "t*", Max: Limits{Tier: TierT1}},
		Rule{ID: "c-permit-narrow", Action: "x", Selector: "tool", Max: Limits{Tier: TierT0}},
	)
	if err != nil {
		t.Fatal(err)
	}
	// A permit wins over a defer that also admits it.
	if d := rs.Evaluate(Request{Action: "x", Target: "tool", Need: Limits{Tier: TierT1}}); d.Outcome != Permit || d.Rule != "b-permit" {
		t.Errorf("%+v", d)
	}
	// Above every permit: the defer rule still admits it.
	if d := rs.Evaluate(Request{Action: "x", Target: "tool", Need: Limits{Tier: TierT3}}); d.Outcome != Defer || d.Slot != "person" {
		t.Errorf("%+v", d)
	}
	// A deny rule beats everything.
	withDeny, _ := Compose([]Rule{{ID: "p", Action: "x", Selector: "*", Max: Limits{Tier: TierT3}}},
		[]OverlayRule{{ID: "no-tool", Action: "x", Selector: "tool", Effect: EffectDeny}})
	if d := withDeny.Evaluate(Request{Action: "x", Target: "tool"}); d.Outcome != Deny || d.Mismatches[0].Code != CodeDeniedByRule || d.Mismatches[0].Rule != "no-tool" {
		t.Errorf("%+v", d)
	}
	if d := withDeny.Evaluate(Request{Action: "x", Target: "other"}); d.Outcome != Permit {
		t.Errorf("%+v", d)
	}
}

func TestRuleValidation(t *testing.T) {
	bad := []Rule{
		{Action: "x", Selector: "*"},
		{ID: "a", Selector: "*"},
		{ID: "a", Action: "x"},
		{ID: "a", Action: "x", Selector: "a*b"},
		{ID: "a", Action: "x", Selector: "*", Subjects: []string{""}},
		{ID: "a", Action: "x", Selector: "*", Effect: "maybe"},
		{ID: "a", Action: "x", Selector: "*", Max: Limits{Tier: TierNone}},
	}
	for i, r := range bad {
		if _, err := NewRuleSet(r); err == nil {
			t.Errorf("%d: %+v accepted", i, r)
		}
	}
	if _, err := NewRuleSet(Rule{ID: "a", Action: "x", Selector: "*"}, Rule{ID: "a", Action: "y", Selector: "*"}); err == nil {
		t.Error("duplicate id accepted")
	}
}

func TestOverlayTightens(t *testing.T) {
	base := baseRules()
	cases := []struct {
		name    string
		overlay []OverlayRule
		loosens bool
		check   func(t *testing.T, rs *RuleSet)
	}{
		{"lower tier", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT1)}}}, false, func(t *testing.T, rs *RuleSet) {
			d := rs.Evaluate(Request{Action: "mcp.tool_call", Target: "github.x", Subjects: []string{"role:builder"}, Need: Limits{Tier: TierT2}})
			if d.Outcome != Deny {
				t.Errorf("%+v", d)
			}
			if got := rule(rs, "builder-github").Max; got.Environment != EnvPreview || got.Egress != EgressAllowlist {
				t.Errorf("an unset overlay limit changed the rule: %+v", got)
			}
		}},
		{"lower every limit", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT0), Environment: ptr(EnvNone), Secrets: ptr(SecretsNone), Egress: ptr(EgressNone)}}}, false, func(t *testing.T, rs *RuleSet) {
			if got := rule(rs, "builder-github").Max; got != (Limits{}) {
				t.Errorf("%+v", got)
			}
		}},
		{"equal limit is fine", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT2)}}}, false, nil},
		{"narrow selector", []OverlayRule{{ID: "builder-github", Selector: "github.read_*"}}, false, func(t *testing.T, rs *RuleSet) {
			if d := rs.Evaluate(Request{Action: "mcp.tool_call", Target: "github.write", Subjects: []string{"role:builder"}}); d.Outcome != Deny {
				t.Errorf("%+v", d)
			}
		}},
		{"narrow subjects", []OverlayRule{{ID: "lead-approve", Subjects: []string{"hire:h-1"}}}, false, func(t *testing.T, rs *RuleSet) {
			if d := rs.Evaluate(Request{Action: "approval.plan", Target: "plan", Subjects: []string{"role:lead"}}); d.Outcome != Deny {
				t.Errorf("%+v", d)
			}
		}},
		{"permit to defer", []OverlayRule{{ID: "builder-github", Effect: EffectDefer, Slot: "tl"}}, false, func(t *testing.T, rs *RuleSet) {
			if d := rs.Evaluate(Request{Action: "mcp.tool_call", Target: "github.x", Subjects: []string{"role:builder"}}); d.Outcome != Defer || d.Slot != "tl" {
				t.Errorf("%+v", d)
			}
		}},
		{"defer to deny", []OverlayRule{{ID: "builder-deploy", Effect: EffectDeny}}, false, nil},
		{"new deny rule", []OverlayRule{{ID: "no-delete", Action: "mcp.tool_call", Selector: "github.delete_*", Effect: EffectDeny}}, false, nil},
		{"raise tier", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT3)}}}, true, nil},
		{"raise environment", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Environment: ptr(EnvProd)}}}, true, nil},
		{"raise secrets", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Secrets: ptr(SecretsWrite)}}}, true, nil},
		{"raise egress", []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Egress: ptr(EgressOpen)}}}, true, nil},
		{"widen selector", []OverlayRule{{ID: "builder-github", Selector: "*"}}, true, nil},
		{"change selector", []OverlayRule{{ID: "builder-github", Selector: "gitlab.*"}}, true, nil},
		{"widen subjects", []OverlayRule{{ID: "builder-github", Subjects: []string{"role:*"}}}, true, nil},
		{"change action", []OverlayRule{{ID: "builder-github", Action: "secrets.read"}}, true, nil},
		{"defer to permit", []OverlayRule{{ID: "builder-deploy", Effect: EffectPermit}}, true, nil},
		{"new permit rule", []OverlayRule{{ID: "extra", Action: "mcp.tool_call", Selector: "*"}}, true, nil},
		{"new defer rule", []OverlayRule{{ID: "extra", Action: "mcp.tool_call", Selector: "*", Effect: EffectDefer}}, true, nil},
	}
	parent, _ := NewRuleSet(base...)
	for _, c := range cases {
		rs, err := Compose(base, c.overlay)
		if c.loosens {
			if !errors.Is(err, ErrLoosens) {
				t.Errorf("%s: got %v, want ErrLoosens", c.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if rs.ParentHash != parent.EffectiveHash {
			t.Errorf("%s: parent hash %s is not the defaults' hash", c.name, rs.ParentHash)
		}
		if rs.OverlayHash == parent.OverlayHash {
			t.Errorf("%s: overlay hash did not change", c.name)
		}
		if c.check != nil {
			c.check(t, rs)
		}
	}
	// Every violation of a bad overlay is reported.
	_, err := Compose(base, []OverlayRule{
		{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT3)}},
		{ID: "extra", Action: "x", Selector: "*"},
	})
	if err == nil || !strings.Contains(err.Error(), "builder-github") || !strings.Contains(err.Error(), "extra") {
		t.Errorf("joined errors: %v", err)
	}
	// Layers stack: a second layer tightens the first.
	rs, err := Compose(base,
		[]OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT1)}}},
		[]OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT0)}}})
	if err != nil || rule(rs, "builder-github").Max.Tier != TierT0 {
		t.Errorf("stacked: %v", err)
	}
	// ...and may not loosen what the first tightened.
	if _, err := Compose(base,
		[]OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT0)}}},
		[]OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT1)}}}); !errors.Is(err, ErrLoosens) {
		t.Errorf("second layer loosened: %v", err)
	}
}

func TestHashes(t *testing.T) {
	a, _ := NewRuleSet(baseRules()...)
	rev := baseRules()
	slices.Reverse(rev)
	b, _ := NewRuleSet(rev...)
	if a.EffectiveHash != b.EffectiveHash || len(a.EffectiveHash) != 64 {
		t.Fatalf("order changed the hash: %s %s", a.EffectiveHash, b.EffectiveHash)
	}
	if a.ParentHash != a.EffectiveHash {
		t.Fatal("with no overlay the effective rules are the parent")
	}
	// Effect "" and "permit" are the same rule.
	r := baseRules()
	r[0].Effect = EffectPermit
	c, _ := NewRuleSet(r...)
	if c.EffectiveHash != a.EffectiveHash {
		t.Fatal("explicit permit hashed differently")
	}
	r[0].Max.Tier = TierT1
	d, _ := NewRuleSet(r...)
	if d.EffectiveHash == a.EffectiveHash {
		t.Fatal("a limit change kept the hash")
	}
	// An overlay that changes nothing still changes the overlay hash, not the effective one.
	e, _ := Compose(baseRules(), []OverlayRule{{ID: "builder-github", Max: OverlayLimits{Tier: ptr(TierT2)}}})
	if e.EffectiveHash != a.EffectiveHash || e.OverlayHash == a.OverlayHash {
		t.Fatal("no-op overlay hashes")
	}
	if a.Hash() != a.EffectiveHash || (*RuleSet)(nil).Hash() != "" {
		t.Fatal("Hash")
	}
}

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{
		"factory/policy/10-tools.yaml": {Data: []byte(`
rules:
  - id: builder-github
    action: mcp.tool_call
    selector: github.*
    subjects: [role:builder]
    max: {tier: t2, environment: preview, secrets: reference, egress: allowlist}
`)},
		"factory/policy/20-approvals.json": {Data: []byte(`[{"id":"lead-approve","action":"approval.*","selector":"plan","max":{"tier":"t1"}}]`)},
		"factory/policy/README.md":         {Data: []byte("not a rule file")},
		"factory/policy/._10-tools.yaml":   {Data: []byte{0, 5, 22}},
		".factory/policy/project.yml": {Data: []byte(`
- id: builder-github
  max: {tier: t1}
- id: no-delete
  action: mcp.tool_call
  selector: github.delete_*
  effect: deny
`)},
	}
	rs, err := Load(fsys, DefaultsDir, OverlayDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs.Rules()) != 3 || rule(rs, "builder-github").Max.Tier != TierT1 || rule(rs, "builder-github").Max.Egress != EgressAllowlist {
		t.Fatalf("%+v", rs.Rules())
	}
	if d := rs.Evaluate(Request{Action: "mcp.tool_call", Target: "github.delete_repo", Subjects: []string{"role:builder"}}); d.Outcome != Deny {
		t.Fatalf("%+v", d)
	}
	// No overlay directory: defaults only.
	plain, err := Load(fsys, DefaultsDir, "missing")
	if err != nil || plain.ParentHash != plain.EffectiveHash {
		t.Fatal(err)
	}
	if rs.ParentHash != plain.EffectiveHash {
		t.Fatal("parent hash is not the defaults' hash")
	}
	// Parse errors.
	for name, data := range map[string]string{
		"a.json": `[{"id":"x","action":"a","selector":"*","max":{"tier":"t9"}}]`,
		"b.json": `[{"id":"x","action":"a","selector":"*","surprise":1}]`,
		"c.yaml": "rules: [ {id: x, action: a, selector: '*', max: {egress: everywhere}} ]",
		"d.json": `{"rules":[],"extra":1}`,
		"e.yaml": ":\n- [",
	} {
		if _, err := ParseRules(name, []byte(data)); err == nil {
			t.Errorf("%s parsed", name)
		}
	}
	if r, err := ParseRules("empty.yaml", nil); err != nil || r != nil {
		t.Error("empty file")
	}
	bad := fstest.MapFS{".factory/policy/x.json": {Data: []byte(`[{"id":"new","action":"a","selector":"*"}]`)}}
	if _, err := Load(bad, DefaultsDir, OverlayDir); !errors.Is(err, ErrLoosens) {
		t.Errorf("a loosening overlay file loaded: %v", err)
	}
}

func rule(rs *RuleSet, id string) Rule {
	for _, r := range rs.Rules() {
		if r.ID == id {
			return r
		}
	}
	return Rule{}
}
