// Package policy decides whether an action may happen: typed permit rules
// with ordered limits, deny by default.
//
// It is the pure rules library the API, the MCP gatekeeper and the gate all
// call instead of re-deriving rules:
//
//   - A Rule permits (or defers to a person) one action kind on targets
//     matched by a selector (exact, or a trailing "*"), for some subjects,
//     up to four ordered limits: Tier, Environment, Secrets and Egress.
//   - RuleSet.Evaluate answers Permit, Defer{Slot} or Deny{Mismatches}.
//     An action kind with no rule is denied, and a denial names every
//     failed limit of every rule that matched.
//   - Compose lays project overlays (.factory/) over the defaults
//     (factory/). An overlay can only tighten: lower a limit, narrow a
//     selector or subjects, move permit to defer or deny, or add a deny
//     rule. Anything looser is refused. The result carries ParentHash,
//     OverlayHash and EffectiveHash; EffectiveHash is the rules_hash to
//     stamp on every decision, receipt and audit event.
//   - MergePermit is the merge decision: Permit, Defer{Slot} or
//     Deny{Mismatches} for one head, table-tested.
//
// Rule files are JSON or YAML. Everything here is pure: Load reads only the
// fs.FS it is given.
package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/nuulab/goflow/pkg/factory/receipt"
)

// Effect is what a matching rule does when the request is within its limits.
type Effect string

const (
	EffectPermit Effect = "permit"
	EffectDefer  Effect = "defer" // a person decides (the rule's Slot)
	EffectDeny   Effect = "deny"  // never, whatever the limits
)

func (e Effect) strictness() int {
	switch e {
	case EffectPermit, "":
		return 0
	case EffectDefer:
		return 1
	default:
		return 2
	}
}

func (e Effect) valid() bool {
	return e == "" || e == EffectPermit || e == EffectDefer || e == EffectDeny
}

// Rule permits one action kind on matching targets, up to Max.
type Rule struct {
	ID string `json:"id"`
	// Action is the action kind, e.g. "mcp.tool_call" or "approval.plan";
	// exact or with a trailing "*".
	Action string `json:"action"`
	// Selector matches Request.Target: exact, a trailing "*", or "*".
	Selector string `json:"selector"`
	// Subjects match any of Request.Subjects (e.g. "role:builder",
	// "hire:h-12"). Empty matches every subject.
	Subjects []string `json:"subjects,omitempty"`
	// Effect defaults to permit.
	Effect Effect `json:"effect,omitempty"`
	// Slot names who decides a deferred request (default "person").
	Slot string `json:"slot,omitempty"`
	// Max are the highest limits the rule admits. A limit left out is the
	// lowest value of its enum.
	Max         Limits `json:"max"`
	Description string `json:"description,omitempty"`
}

// Request is one action someone wants to take.
type Request struct {
	Action   string
	Target   string
	Subjects []string
	// Need is how far the action reaches.
	Need Limits
}

// Outcome is a decision's kind.
type Outcome string

const (
	Permit Outcome = "permit"
	Defer  Outcome = "defer"
	Deny   Outcome = "deny"
)

// Mismatch is one failed condition.
type Mismatch struct {
	// Code is a limit name (tier, environment, secrets, egress) or a
	// condition code (no_rule, denied_by_rule, merge_hold, ...).
	Code   string `json:"code"`
	Rule   string `json:"rule,omitempty"`
	Got    string `json:"got,omitempty"`
	Want   string `json:"want,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Condition codes besides the four limit names.
const (
	CodeNoRule       = "no_rule"
	CodeDeniedByRule = "denied_by_rule"
)

func (m Mismatch) String() string {
	var b strings.Builder
	if m.Rule != "" {
		b.WriteString("rule " + m.Rule + ": ")
	}
	b.WriteString(m.Code)
	if m.Got != "" || m.Want != "" {
		fmt.Fprintf(&b, " %s above max %s", m.Got, m.Want)
	}
	if m.Detail != "" {
		b.WriteString(": " + m.Detail)
	}
	return b.String()
}

// Decision is the answer to a request: Permit, Defer{Slot} or
// Deny{Mismatches}.
type Decision struct {
	Outcome Outcome `json:"outcome"`
	// Slot is who decides a deferred request.
	Slot string `json:"slot,omitempty"`
	// Rule is the rule that permitted or deferred.
	Rule string `json:"rule,omitempty"`
	// Mismatches names every failed condition of a denial (and, for a
	// merge, why it defers).
	Mismatches []Mismatch `json:"mismatches,omitempty"`
	// RulesHash is the effective hash of the rules that decided.
	RulesHash string `json:"rules_hash,omitempty"`
}

// Permitted reports whether the decision is Permit.
func (d Decision) Permitted() bool { return d.Outcome == Permit }

// Codes returns the mismatch codes in order.
func (d Decision) Codes() []string {
	out := make([]string, len(d.Mismatches))
	for i, m := range d.Mismatches {
		out[i] = m.Code
	}
	return out
}

// SelectorMatches reports whether selector matches value: "*" matches
// everything, "p*" every value starting with p, anything else only itself.
func SelectorMatches(selector, value string) bool {
	if p, ok := strings.CutSuffix(selector, "*"); ok {
		return strings.HasPrefix(value, p)
	}
	return selector == value
}

// selectorWithin reports whether every value inner matches is matched by outer.
func selectorWithin(inner, outer string) bool {
	op, owild := strings.CutSuffix(outer, "*")
	ip, iwild := strings.CutSuffix(inner, "*")
	switch {
	case !owild:
		return !iwild && inner == outer
	case !iwild:
		return strings.HasPrefix(inner, op)
	default:
		return strings.HasPrefix(ip, op)
	}
}

func validSelector(s string) bool {
	return s != "" && !strings.Contains(strings.TrimSuffix(s, "*"), "*")
}

func subjectsMatch(rule, req []string) bool {
	if len(rule) == 0 {
		return true
	}
	for _, sel := range rule {
		for _, s := range req {
			if SelectorMatches(sel, s) {
				return true
			}
		}
	}
	return false
}

func (r Rule) validate() error {
	var errs []error
	if r.ID == "" {
		errs = append(errs, errors.New("a rule has no id"))
	}
	if !validSelector(r.Action) {
		errs = append(errs, fmt.Errorf("rule %s: action %q", r.ID, r.Action))
	}
	if !validSelector(r.Selector) {
		errs = append(errs, fmt.Errorf("rule %s: selector %q", r.ID, r.Selector))
	}
	for _, s := range r.Subjects {
		if !validSelector(s) {
			errs = append(errs, fmt.Errorf("rule %s: subject %q", r.ID, s))
		}
	}
	if !r.Effect.valid() {
		errs = append(errs, fmt.Errorf("rule %s: effect %q", r.ID, r.Effect))
	}
	if !r.Max.Tier.Valid() || r.Max.Tier == TierNone {
		errs = append(errs, fmt.Errorf("rule %s: max tier %s", r.ID, r.Max.Tier))
	}
	return errors.Join(errs...)
}

// Matches reports whether the rule applies to req (action, target and
// subject), whatever its limits.
func (r Rule) Matches(req Request) bool {
	return SelectorMatches(r.Action, req.Action) && SelectorMatches(r.Selector, req.Target) && subjectsMatch(r.Subjects, req.Subjects)
}

// Mismatches names every limit of req above the rule's maxima.
func (r Rule) Mismatches(req Request) []Mismatch { return req.Need.exceeds(r.Max, r.ID) }

/* ───────────────────────── rule sets ───────────────────────── */

// RuleSet is an effective set of rules with its hashes.
type RuleSet struct {
	rules []Rule
	// ParentHash is the hash of the defaults the overlays were laid on.
	ParentHash string `json:"parent_hash"`
	// OverlayHash is the hash of the overlays, in order (of [] when none).
	OverlayHash string `json:"overlay_hash"`
	// EffectiveHash is the hash of the effective rules: the rules_hash.
	EffectiveHash string `json:"effective_hash"`
}

// NewRuleSet validates rules and returns them as a set with no overlay.
func NewRuleSet(rules ...Rule) (*RuleSet, error) { return Compose(rules) }

// Rules returns a copy of the effective rules, sorted by id.
func (s *RuleSet) Rules() []Rule {
	if s == nil {
		return nil
	}
	return slices.Clone(s.rules)
}

// Hash returns the effective hash (the rules_hash).
func (s *RuleSet) Hash() string {
	if s == nil {
		return ""
	}
	return s.EffectiveHash
}

// Evaluate decides req. It is deny by default: no matching rule denies
// with no_rule; a matching deny rule denies; otherwise the first permit
// rule (by id) whose limits admit the request permits, else the first such
// defer rule defers, else the denial names every failed limit of every
// matching rule.
func (s *RuleSet) Evaluate(req Request) Decision {
	hash := s.Hash()
	var rules []Rule
	if s != nil {
		rules = s.rules
	}
	var matched []Rule
	for _, r := range rules {
		if r.Matches(req) {
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		return Decision{Outcome: Deny, RulesHash: hash, Mismatches: []Mismatch{{
			Code: CodeNoRule, Detail: fmt.Sprintf("no rule permits %s on %q", req.Action, req.Target),
		}}}
	}
	var denied []Mismatch
	for _, r := range matched {
		if r.Effect == EffectDeny {
			denied = append(denied, Mismatch{Code: CodeDeniedByRule, Rule: r.ID})
		}
	}
	if len(denied) > 0 {
		return Decision{Outcome: Deny, RulesHash: hash, Mismatches: denied}
	}
	var mismatches []Mismatch
	var deferred *Rule
	for i, r := range matched {
		mm := r.Mismatches(req)
		if len(mm) > 0 {
			mismatches = append(mismatches, mm...)
			continue
		}
		if r.Effect != EffectDefer {
			return Decision{Outcome: Permit, Rule: r.ID, RulesHash: hash}
		}
		if deferred == nil {
			deferred = &matched[i]
		}
	}
	if deferred != nil {
		slot := deferred.Slot
		if slot == "" {
			slot = "person"
		}
		return Decision{Outcome: Defer, Slot: slot, Rule: deferred.ID, RulesHash: hash}
	}
	return Decision{Outcome: Deny, RulesHash: hash, Mismatches: mismatches}
}

/* ───────────────────────── overlays ───────────────────────── */

// OverlayRule tightens the default rule with the same ID, or (with effect
// deny) adds a new deny rule. An empty or nil field inherits.
type OverlayRule struct {
	ID       string        `json:"id"`
	Action   string        `json:"action,omitempty"`
	Selector string        `json:"selector,omitempty"`
	Subjects []string      `json:"subjects,omitempty"`
	Effect   Effect        `json:"effect,omitempty"`
	Slot     string        `json:"slot,omitempty"`
	Max      OverlayLimits `json:"max"`
}

// OverlayLimits lower some of a rule's maxima; nil inherits.
type OverlayLimits struct {
	Tier        *Tier        `json:"tier,omitempty"`
	Environment *Environment `json:"environment,omitempty"`
	Secrets     *Secrets     `json:"secrets,omitempty"`
	Egress      *Egress      `json:"egress,omitempty"`
}

// ErrLoosens is wrapped by every refusal of an overlay that would widen
// what the defaults allow.
var ErrLoosens = errors.New("policy: an overlay may only tighten")

// Compose validates the defaults and lays each overlay over them in order.
// Every violation is reported, joined; an overlay that loosens anything is
// refused as a whole (errors.Is(err, ErrLoosens)).
func Compose(defaults []Rule, overlays ...[]OverlayRule) (*RuleSet, error) {
	byID := map[string]Rule{}
	var errs []error
	for _, r := range defaults {
		if err := r.validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		if _, dup := byID[r.ID]; dup {
			errs = append(errs, fmt.Errorf("rule %s is defined twice", r.ID))
			continue
		}
		r.Subjects = slices.Clone(r.Subjects)
		r.Effect = effectName(r.Effect)
		byID[r.ID] = r
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	parent := sortedRules(byID)
	for li, layer := range overlays {
		seen := map[string]bool{}
		for _, o := range layer {
			if seen[o.ID] {
				errs = append(errs, fmt.Errorf("overlay %d: rule %s appears twice", li, o.ID))
				continue
			}
			seen[o.ID] = true
			base, ok := byID[o.ID]
			if !ok {
				r, err := newDenyRule(o)
				if err != nil {
					errs = append(errs, fmt.Errorf("overlay %d: %w", li, err))
					continue
				}
				byID[r.ID] = r
				continue
			}
			r, err := tighten(base, o)
			if err != nil {
				errs = append(errs, fmt.Errorf("overlay %d: %w", li, err))
				continue
			}
			byID[r.ID] = r
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	eff := sortedRules(byID)
	ph, err := hashOf(parent)
	if err != nil {
		return nil, err
	}
	layers := overlays
	if layers == nil {
		layers = [][]OverlayRule{}
	}
	oh, err := hashOf(layers)
	if err != nil {
		return nil, err
	}
	eh, err := hashOf(eff)
	if err != nil {
		return nil, err
	}
	return &RuleSet{rules: eff, ParentHash: ph, OverlayHash: oh, EffectiveHash: eh}, nil
}

func newDenyRule(o OverlayRule) (Rule, error) {
	if o.Effect != EffectDeny {
		return Rule{}, fmt.Errorf("%w: rule %s is not in the defaults; an overlay may add only deny rules", ErrLoosens, o.ID)
	}
	r := Rule{ID: o.ID, Action: o.Action, Selector: o.Selector, Subjects: slices.Clone(o.Subjects), Effect: EffectDeny}
	return r, r.validate()
}

func tighten(base Rule, o OverlayRule) (Rule, error) {
	r := base
	r.Subjects = slices.Clone(base.Subjects)
	var errs []error
	loose := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%w: rule %s: %s", ErrLoosens, base.ID, fmt.Sprintf(format, a...)))
	}
	if o.Action != "" && o.Action != base.Action {
		if validSelector(o.Action) && selectorWithin(o.Action, base.Action) {
			r.Action = o.Action
		} else {
			loose("action %q is not within %q", o.Action, base.Action)
		}
	}
	if o.Selector != "" {
		if validSelector(o.Selector) && selectorWithin(o.Selector, base.Selector) {
			r.Selector = o.Selector
		} else {
			loose("selector %q is not within %q", o.Selector, base.Selector)
		}
	}
	if o.Subjects != nil {
		for _, s := range o.Subjects {
			ok := validSelector(s) && (len(base.Subjects) == 0 || slices.ContainsFunc(base.Subjects, func(b string) bool { return selectorWithin(s, b) }))
			if !ok {
				loose("subject %q is not within %v", s, base.Subjects)
			}
		}
		r.Subjects = slices.Clone(o.Subjects)
	}
	if o.Effect != "" {
		if !o.Effect.valid() || o.Effect.strictness() < base.Effect.strictness() {
			loose("effect %q is looser than %q", o.Effect, effectName(base.Effect))
		} else {
			r.Effect = o.Effect
		}
	}
	if o.Slot != "" {
		r.Slot = o.Slot
	}
	lower := func(name string, got, max fmt.Stringer, over bool) {
		if over {
			loose("max %s %s is above %s", name, got, max)
		}
	}
	if v := o.Max.Tier; v != nil {
		lower(LimitTier, *v, base.Max.Tier, *v > base.Max.Tier || !v.Valid() || *v == TierNone)
		r.Max.Tier = min(*v, base.Max.Tier)
	}
	if v := o.Max.Environment; v != nil {
		lower(LimitEnvironment, *v, base.Max.Environment, *v > base.Max.Environment)
		r.Max.Environment = min(*v, base.Max.Environment)
	}
	if v := o.Max.Secrets; v != nil {
		lower(LimitSecrets, *v, base.Max.Secrets, *v > base.Max.Secrets)
		r.Max.Secrets = min(*v, base.Max.Secrets)
	}
	if v := o.Max.Egress; v != nil {
		lower(LimitEgress, *v, base.Max.Egress, *v > base.Max.Egress)
		r.Max.Egress = min(*v, base.Max.Egress)
	}
	return r, errors.Join(errs...)
}

func effectName(e Effect) Effect {
	if e == "" {
		return EffectPermit
	}
	return e
}

func sortedRules(m map[string]Rule) []Rule {
	out := make([]Rule, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func hashOf(v any) (string, error) {
	canon, err := receipt.CanonicalJSON(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canon)
	return hex.EncodeToString(sum[:]), nil
}
