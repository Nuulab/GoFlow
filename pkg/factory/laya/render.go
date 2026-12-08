package laya

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Filter drops list items in code before rendering (an input rule's filter).
type Filter func(item string) bool

// filters is the registry of named input filters. RegisterFilter adds one.
var filters = map[string]Filter{
	"non_test_paths": func(p string) bool { return !isTestPath(p) },
	"non_empty":      func(s string) bool { return strings.TrimSpace(s) != "" },
}

// RegisterFilter adds a named input filter for catalogue input rules. Call it
// before loading a catalogue that names the filter.
func RegisterFilter(name string, f Filter) { filters[name] = f }

var testPathRe = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|spec|e2e|testdata|fixtures)(/|$)|(_test\.go|\.test\.[jt]sx?|\.spec\.[jt]sx?|_spec\.rb|test_[^/]*\.py)$`)

func isTestPath(p string) bool { return testPathRe.MatchString(p) }

// InputError reports an input that breaks its rule (for example a value
// outside an enum). Services answer it with HTTP 400.
type InputError struct{ Input, Msg string }

func (e *InputError) Error() string { return fmt.Sprintf("input %q: %s", e.Input, e.Msg) }

// Render builds a group's state text from raw inputs: each input is
// filtered and truncated by its rule, free text is put on one line (line
// breaks become a space, control characters are removed, so a value cannot
// forge another field), and the result is cut to the group's token budget
// (estimated at 4 characters per token). Inputs without a rule are dropped.
func Render(g *Group, inputs map[string]any) (string, map[string]any, error) {
	clean := map[string]any{}
	vars := map[string]string{}
	names := make([]string, 0, len(g.Inputs))
	for n := range g.Inputs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		rule := g.Inputs[name]
		raw, ok := inputs[name]
		if !ok || raw == nil {
			vars[name] = ""
			vars[name+"_joined"] = ""
			continue
		}
		if list, isList := asList(raw); isList {
			var items []string
			for _, it := range list {
				s := oneLine(it)
				if rule.Filter != "" && !filters[rule.Filter](s) {
					continue
				}
				s = truncate(s, rule.MaxChars)
				if len(rule.Enum) > 0 && !contains(rule.Enum, s) {
					return "", nil, &InputError{name, fmt.Sprintf("%q is not one of %v", s, rule.Enum)}
				}
				items = append(items, s)
				if rule.MaxItems > 0 && len(items) >= rule.MaxItems {
					break
				}
			}
			clean[name] = items
			vars[name] = strings.Join(items, "; ")
			vars[name+"_joined"] = vars[name]
			continue
		}
		s := truncate(oneLine(scalar(raw)), rule.MaxChars)
		if len(rule.Enum) > 0 && !contains(rule.Enum, s) {
			return "", nil, &InputError{name, fmt.Sprintf("%q is not one of %v", s, rule.Enum)}
		}
		if rule.Filter != "" && !filters[rule.Filter](s) {
			s = ""
		}
		clean[name] = s
		vars[name] = s
		vars[name+"_joined"] = s
	}
	out := placeholderRe.ReplaceAllStringFunc(g.StateTemplate, func(m string) string {
		return vars[m[1:len(m)-1]]
	})
	if budget := g.StateBudgetTokens * 4; budget > 0 && len(out) > budget {
		out = truncate(out, budget)
	}
	return out, clean, nil
}

var placeholderRe = regexp.MustCompile(`\{[a-z][a-z0-9_]*\}`)

func asList(v any) ([]string, bool) {
	switch t := v.(type) {
	case []string:
		return t, true
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			out = append(out, scalar(e))
		}
		return out, true
	}
	return nil, false
}

func scalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// oneLine removes control characters and folds line breaks and runs of
// whitespace into single spaces.
func oneLine(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == ' ' || r == ' ' {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// truncate cuts s to at most max characters (code points); 0 means no cap.
func truncate(s string, max int) string {
	if max <= 0 {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
