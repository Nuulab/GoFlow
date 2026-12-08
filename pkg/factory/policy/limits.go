package policy

import (
	"fmt"
	"strings"
)

// The four limits are ordered enums: a larger value reaches further. A
// rule's maximum admits every value at or below it. The zero value of each
// is the most restrictive, so a limit a rule leaves out admits only the
// least.

// Tier is a risk tier, t0 (least risk) to t3 (most).
type Tier int8

const (
	TierT0 Tier = iota
	TierT1
	TierT2
	TierT3
	// TierNone is below t0: as a maximum it admits no tier at all (an
	// auto-merge limit of "none").
	TierNone Tier = -1
)

var tierNames = map[Tier]string{TierNone: "none", TierT0: "t0", TierT1: "t1", TierT2: "t2", TierT3: "t3"}

// Environment is the most sensitive environment an action touches.
type Environment int8

const (
	EnvNone    Environment = iota // touches no deployed environment
	EnvLocal                      // a sandbox or a local stack
	EnvPreview                    // a preview stack
	EnvUAT                        // user acceptance
	EnvProd                       // production
)

var envNames = map[Environment]string{EnvNone: "none", EnvLocal: "local", EnvPreview: "preview", EnvUAT: "uat", EnvProd: "prod"}

// Secrets is how far an action reaches into secrets.
type Secrets int8

const (
	SecretsNone      Secrets = iota // no secret at all
	SecretsReference                // names secret references, never values
	SecretsRead                     // reads secret values
	SecretsWrite                    // creates, rotates or deletes secrets
)

var secretsNames = map[Secrets]string{SecretsNone: "none", SecretsReference: "reference", SecretsRead: "read", SecretsWrite: "write"}

// Egress is how far an action reaches onto the network.
type Egress int8

const (
	EgressNone      Egress = iota // no network
	EgressInternal                // the factory's own services only
	EgressAllowlist               // listed hosts
	EgressOpen                    // anywhere
)

var egressNames = map[Egress]string{EgressNone: "none", EgressInternal: "internal", EgressAllowlist: "allowlist", EgressOpen: "open"}

func (t Tier) String() string        { return nameOf(tierNames, t) }
func (e Environment) String() string { return nameOf(envNames, e) }
func (s Secrets) String() string     { return nameOf(secretsNames, s) }
func (e Egress) String() string      { return nameOf(egressNames, e) }

// Valid reports whether t is one of the named tiers.
func (t Tier) Valid() bool { _, ok := tierNames[t]; return ok }

// ParseTier parses "t0".."t3" or "none".
func ParseTier(s string) (Tier, error) { return parseName(tierNames, "tier", s) }

// ParseEnvironment parses "none", "local", "preview", "uat" or "prod".
func ParseEnvironment(s string) (Environment, error) { return parseName(envNames, "environment", s) }

// ParseSecrets parses "none", "reference", "read" or "write".
func ParseSecrets(s string) (Secrets, error) { return parseName(secretsNames, "secrets", s) }

// ParseEgress parses "none", "internal", "allowlist" or "open".
func ParseEgress(s string) (Egress, error) { return parseName(egressNames, "egress", s) }

func (t Tier) MarshalText() ([]byte, error)        { return marshalName(tierNames, t) }
func (e Environment) MarshalText() ([]byte, error) { return marshalName(envNames, e) }
func (s Secrets) MarshalText() ([]byte, error)     { return marshalName(secretsNames, s) }
func (e Egress) MarshalText() ([]byte, error)      { return marshalName(egressNames, e) }

func (t *Tier) UnmarshalText(b []byte) (err error) { *t, err = ParseTier(string(b)); return }
func (e *Environment) UnmarshalText(b []byte) (err error) {
	*e, err = ParseEnvironment(string(b))
	return
}
func (s *Secrets) UnmarshalText(b []byte) (err error) { *s, err = ParseSecrets(string(b)); return }
func (e *Egress) UnmarshalText(b []byte) (err error)  { *e, err = ParseEgress(string(b)); return }

func nameOf[T ~int8](names map[T]string, v T) string {
	if n, ok := names[v]; ok {
		return n
	}
	return fmt.Sprintf("invalid(%d)", int8(v))
}

func marshalName[T ~int8](names map[T]string, v T) ([]byte, error) {
	n, ok := names[v]
	if !ok {
		return nil, fmt.Errorf("policy: invalid value %d", int8(v))
	}
	return []byte(n), nil
}

func parseName[T ~int8](names map[T]string, what, s string) (T, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	for v, n := range names {
		if n == s {
			return v, nil
		}
	}
	var zero T
	return zero, fmt.Errorf("policy: unknown %s %q", what, s)
}

// Limits are the four ordered limits of a request or a rule's maxima.
type Limits struct {
	Tier        Tier        `json:"tier"`
	Environment Environment `json:"environment"`
	Secrets     Secrets     `json:"secrets"`
	Egress      Egress      `json:"egress"`
}

// Within reports whether every limit of l is at or below max.
func (l Limits) Within(max Limits) bool { return len(l.exceeds(max, "")) == 0 }

// exceeds names every limit of l above max.
func (l Limits) exceeds(max Limits, rule string) []Mismatch {
	var out []Mismatch
	add := func(limit string, got, want fmt.Stringer, over bool) {
		if over {
			out = append(out, Mismatch{Code: limit, Rule: rule, Got: got.String(), Want: want.String()})
		}
	}
	add(LimitTier, l.Tier, max.Tier, l.Tier > max.Tier)
	add(LimitEnvironment, l.Environment, max.Environment, l.Environment > max.Environment)
	add(LimitSecrets, l.Secrets, max.Secrets, l.Secrets > max.Secrets)
	add(LimitEgress, l.Egress, max.Egress, l.Egress > max.Egress)
	return out
}

// min returns the tighter of a and b in every limit.
func (l Limits) min(o Limits) Limits {
	return Limits{Tier: min(l.Tier, o.Tier), Environment: min(l.Environment, o.Environment), Secrets: min(l.Secrets, o.Secrets), Egress: min(l.Egress, o.Egress)}
}

// The limit names used in Mismatch.Code.
const (
	LimitTier        = "tier"
	LimitEnvironment = "environment"
	LimitSecrets     = "secrets"
	LimitEgress      = "egress"
)
