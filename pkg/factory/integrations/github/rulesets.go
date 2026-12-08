package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strconv"
)

// Ruleset is a repository ruleset.
type Ruleset struct {
	ID           int64          `json:"id,omitempty"`
	Name         string         `json:"name"`
	Target       string         `json:"target"`      // branch, tag, push
	Enforcement  string         `json:"enforcement"` // active, evaluate, disabled
	Conditions   *RefConditions `json:"conditions,omitempty"`
	Rules        []Rule         `json:"rules"`
	BypassActors []BypassActor  `json:"bypass_actors"`
}

// RefConditions select the refs a ruleset applies to.
type RefConditions struct {
	RefName struct {
		Include []string `json:"include"`
		Exclude []string `json:"exclude"`
	} `json:"ref_name"`
}

// Rule is one ruleset rule; Parameters are the rule's own JSON.
type Rule struct {
	Type       string         `json:"type"`
	Parameters map[string]any `json:"parameters,omitempty"`
}

// BypassActor may bypass a ruleset.
type BypassActor struct {
	ActorID    int64  `json:"actor_id"`
	ActorType  string `json:"actor_type"`  // Integration, OrganizationAdmin, RepositoryRole, Team
	BypassMode string `json:"bypass_mode"` // always, pull_request
}

// Refs returns conditions including refs (and excluding none).
func Refs(include ...string) *RefConditions {
	c := &RefConditions{}
	c.RefName.Include = include
	c.RefName.Exclude = []string{}
	return c
}

// RequiredCheck is one required status check pinned to its source app.
type RequiredCheck struct {
	Context       string `json:"context"`
	IntegrationID int64  `json:"integration_id,omitempty"`
}

// MainRuleset is the default branch's ruleset the factory relies on: a pull
// request with squash only, every thread resolved, stale approvals
// dismissed, the required checks pinned to their apps (so nobody else can
// satisfy them by posting the same name), no force push and no deletion.
// Without a merge queue the checks are evaluated on the pull request head.
func MainRuleset(checks []RequiredCheck) Ruleset {
	return Ruleset{
		Name:        "goflow-main",
		Target:      "branch",
		Enforcement: "active",
		Conditions:  Refs("~DEFAULT_BRANCH"),
		Rules: []Rule{
			{Type: "deletion"},
			{Type: "non_fast_forward"},
			{Type: "pull_request", Parameters: map[string]any{
				"required_approving_review_count":   0,
				"dismiss_stale_reviews_on_push":     true,
				"require_code_owner_review":         false,
				"require_last_push_approval":        true,
				"required_review_thread_resolution": true,
				"allowed_merge_methods":             []string{"squash"},
			}},
			{Type: "required_status_checks", Parameters: map[string]any{
				"strict_required_status_checks_policy": false,
				"required_status_checks":               checks,
			}},
		},
		BypassActors: []BypassActor{},
	}
}

// FactoryBranchesRuleset restricts creating, updating and deleting the
// factory's branches (for example "refs/heads/factory/**") to the App alone.
func FactoryBranchesRuleset(appID int64, include ...string) Ruleset {
	return Ruleset{
		Name:        "goflow-factory-branches",
		Target:      "branch",
		Enforcement: "active",
		Conditions:  Refs(include...),
		Rules:       []Rule{{Type: "creation"}, {Type: "update"}, {Type: "deletion"}},
		BypassActors: []BypassActor{
			{ActorID: appID, ActorType: "Integration", BypassMode: "always"},
		},
	}
}

// ListRulesets lists the repository's own rulesets.
func (c *Client) ListRulesets(ctx context.Context, owner, repo string) ([]Ruleset, error) {
	var out []Ruleset
	err := c.do(ctx, http.MethodGet, repoPath(owner, repo)+"/rulesets?per_page=100", nil, &out)
	return out, err
}

// GetRuleset reads one ruleset with its rules.
func (c *Client) GetRuleset(ctx context.Context, owner, repo string, id int64) (*Ruleset, error) {
	var out Ruleset
	err := c.do(ctx, http.MethodGet, repoPath(owner, repo)+"/rulesets/"+strconv.FormatInt(id, 10), nil, &out)
	return &out, err
}

// ApplyRuleset creates want, or replaces the ruleset with the same name, so
// applying twice changes nothing. It returns the stored ruleset and whether
// a write was made.
func (c *Client) ApplyRuleset(ctx context.Context, owner, repo string, want Ruleset) (*Ruleset, bool, error) {
	list, err := c.ListRulesets(ctx, owner, repo)
	if err != nil {
		return nil, false, err
	}
	want.ID = 0
	for _, rs := range list {
		if rs.Name != want.Name {
			continue
		}
		have, err := c.GetRuleset(ctx, owner, repo, rs.ID)
		if err != nil {
			return nil, false, err
		}
		if len(RulesetDrift(want, *have)) == 0 {
			return have, false, nil
		}
		var out Ruleset
		err = c.do(ctx, http.MethodPut, repoPath(owner, repo)+"/rulesets/"+strconv.FormatInt(rs.ID, 10), want, &out)
		return &out, err == nil, err
	}
	var out Ruleset
	err = c.do(ctx, http.MethodPost, repoPath(owner, repo)+"/rulesets", want, &out)
	return &out, err == nil, err
}

// RulesetDrift compares a wanted ruleset with the one GitHub has and names
// every difference (the daily drift check). Empty means equal.
func RulesetDrift(want, have Ruleset) []string {
	var d []string
	if want.Target != have.Target {
		d = append(d, fmt.Sprintf("target %q, want %q", have.Target, want.Target))
	}
	if want.Enforcement != have.Enforcement {
		d = append(d, fmt.Sprintf("enforcement %q, want %q", have.Enforcement, want.Enforcement))
	}
	if !jsonEqual(want.Conditions, have.Conditions) {
		d = append(d, "conditions differ")
	}
	wr, hr := ruleMap(want.Rules), ruleMap(have.Rules)
	for _, t := range sortedKeys(wr) {
		h, ok := hr[t]
		switch {
		case !ok:
			d = append(d, "missing rule "+t)
		case !jsonEqual(wr[t], h):
			d = append(d, "rule "+t+" parameters differ")
		}
	}
	for _, t := range sortedKeys(hr) {
		if _, ok := wr[t]; !ok {
			d = append(d, "extra rule "+t)
		}
	}
	if !jsonEqual(normActors(want.BypassActors), normActors(have.BypassActors)) {
		d = append(d, "bypass actors differ")
	}
	return d
}

func ruleMap(rs []Rule) map[string]map[string]any {
	m := map[string]map[string]any{}
	for _, r := range rs {
		m[r.Type] = r.Parameters
	}
	return m
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func normActors(a []BypassActor) []BypassActor {
	out := append([]BypassActor{}, a...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].ActorType != out[j].ActorType {
			return out[i].ActorType < out[j].ActorType
		}
		return out[i].ActorID < out[j].ActorID
	})
	return out
}

// jsonEqual compares through JSON so typed and decoded values match (an
// empty map and a missing one compare equal).
func jsonEqual(a, b any) bool {
	norm := func(v any) any {
		data, _ := json.Marshal(v)
		var out any
		_ = json.Unmarshal(data, &out)
		if m, ok := out.(map[string]any); ok && len(m) == 0 {
			return nil
		}
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}
