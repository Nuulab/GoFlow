package recorder

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Step actions.
const (
	ActionNavigate   = "navigate"    // url (absolute, or relative to the plan's base_url)
	ActionClick      = "click"       // selector
	ActionFill       = "fill"        // selector, value
	ActionWait       = "wait"        // selector (until visible) or duration
	ActionAssertText = "assert_text" // selector, text (the element's text contains it)
	ActionScreenshot = "screenshot"  // criterion: one captioned screenshot of the page now
)

// Plan is a scripted walkthrough of an app with its acceptance criteria.
type Plan struct {
	Name     string      `json:"name,omitempty" yaml:"name,omitempty"`
	BaseURL  string      `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	Criteria []Criterion `json:"criteria,omitempty" yaml:"criteria,omitempty"`
	Steps    []Step      `json:"steps" yaml:"steps"`
}

// Criterion is one acceptance criterion; each gets one captioned screenshot.
type Criterion struct {
	ID   string `json:"id" yaml:"id"`
	Text string `json:"text" yaml:"text"`
}

// Step is one action. Criterion on any step captures that criterion's
// screenshot after the step passes; a screenshot step does only that.
type Step struct {
	Action    string   `json:"action" yaml:"action"`
	URL       string   `json:"url,omitempty" yaml:"url,omitempty"`
	Selector  string   `json:"selector,omitempty" yaml:"selector,omitempty"`
	Value     string   `json:"value,omitempty" yaml:"value,omitempty"`
	Text      string   `json:"text,omitempty" yaml:"text,omitempty"`
	Duration  Duration `json:"duration,omitempty" yaml:"duration,omitempty"`
	Timeout   Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Criterion string   `json:"criterion,omitempty" yaml:"criterion,omitempty"`
	Caption   string   `json:"caption,omitempty" yaml:"caption,omitempty"`
}

// Describe is a one-line description of the step for logs and summaries.
func (s Step) Describe() string {
	switch s.Action {
	case ActionNavigate:
		return "navigate " + s.URL
	case ActionClick:
		return "click " + s.Selector
	case ActionFill:
		return "fill " + s.Selector
	case ActionWait:
		if s.Selector != "" {
			return "wait for " + s.Selector
		}
		return "wait " + time.Duration(s.Duration).String()
	case ActionAssertText:
		return fmt.Sprintf("assert %s contains %q", s.Selector, s.Text)
	case ActionScreenshot:
		return "screenshot " + s.Criterion
	}
	return s.Action
}

// Duration is a time.Duration that reads "1.5s" or a number of milliseconds.
type Duration time.Duration

func (d *Duration) parse(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		*d = 0
		return nil
	}
	if ms, err := strconv.ParseFloat(s, 64); err == nil {
		*d = Duration(ms * float64(time.Millisecond))
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q", s)
	}
	*d = Duration(v)
	return nil
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		return d.parse(s)
	}
	return d.parse(string(b))
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

func (d *Duration) UnmarshalYAML(n *yaml.Node) error { return d.parse(n.Value) }

// ParsePlan reads a plan from JSON or YAML. A bare list of steps is accepted
// as a plan with no criteria.
func ParsePlan(data []byte) (*Plan, error) {
	trim := bytes.TrimSpace(data)
	var p Plan
	switch {
	case len(trim) > 0 && trim[0] == '[':
		if err := strictJSON(trim, &p.Steps); err != nil {
			return nil, err
		}
	case len(trim) > 0 && trim[0] == '{':
		if err := strictJSON(trim, &p); err != nil {
			return nil, err
		}
	default:
		var node yaml.Node
		if err := yaml.Unmarshal(trim, &node); err != nil {
			return nil, err
		}
		if len(node.Content) > 0 && node.Content[0].Kind == yaml.SequenceNode {
			if err := node.Content[0].Decode(&p.Steps); err != nil {
				return nil, err
			}
		} else {
			dec := yaml.NewDecoder(bytes.NewReader(trim))
			dec.KnownFields(true)
			if err := dec.Decode(&p); err != nil {
				return nil, err
			}
		}
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

func strictJSON(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// ParseScript reads the line format, one step per line:
//
//	# comments and blank lines are ignored
//	name Sign-in walkthrough
//	base http://localhost:3000
//	criterion A-001 "Given a user, when they sign in, then the dashboard greets them"
//	navigate /login
//	fill "#email" "ada@example.com"
//	click "button[type=submit]"
//	wait "#dashboard"
//	wait 500ms
//	assert_text h1 "Welcome, Ada"
//	screenshot A-001 "Dashboard greets the user"
//
// A trailing "@A-001" on any step attaches the criterion's screenshot to it.
func ParseScript(src string) (*Plan, error) {
	p := &Plan{}
	sc := bufio.NewScanner(strings.NewReader(src))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		args, err := splitArgs(text)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		crit := ""
		if n := len(args); n > 1 && strings.HasPrefix(args[n-1], "@") && len(args[n-1]) > 1 {
			crit = args[n-1][1:]
			args = args[:n-1]
		}
		verb, rest := strings.ToLower(args[0]), args[1:]
		need := func(n int) error {
			if len(rest) != n {
				return fmt.Errorf("line %d: %s takes %d argument(s), got %d", line, verb, n, len(rest))
			}
			return nil
		}
		var st Step
		switch verb {
		case "name":
			p.Name = strings.Join(rest, " ")
			continue
		case "base":
			if err := need(1); err != nil {
				return nil, err
			}
			p.BaseURL = rest[0]
			continue
		case "criterion":
			if len(rest) < 2 {
				return nil, fmt.Errorf("line %d: criterion takes an id and a text", line)
			}
			p.Criteria = append(p.Criteria, Criterion{ID: rest[0], Text: strings.Join(rest[1:], " ")})
			continue
		case ActionNavigate, "goto", "open":
			if err := need(1); err != nil {
				return nil, err
			}
			st = Step{Action: ActionNavigate, URL: rest[0]}
		case ActionClick:
			if err := need(1); err != nil {
				return nil, err
			}
			st = Step{Action: ActionClick, Selector: rest[0]}
		case ActionFill, "type":
			if err := need(2); err != nil {
				return nil, err
			}
			st = Step{Action: ActionFill, Selector: rest[0], Value: rest[1]}
		case ActionWait:
			if err := need(1); err != nil {
				return nil, err
			}
			if durationRe.MatchString(rest[0]) {
				var d Duration
				if err := d.parse(rest[0]); err != nil {
					return nil, fmt.Errorf("line %d: %w", line, err)
				}
				st = Step{Action: ActionWait, Duration: d}
			} else {
				st = Step{Action: ActionWait, Selector: rest[0]}
			}
		case ActionAssertText, "assert", "expect":
			if err := need(2); err != nil {
				return nil, err
			}
			st = Step{Action: ActionAssertText, Selector: rest[0], Text: rest[1]}
		case ActionScreenshot:
			if len(rest) < 1 || len(rest) > 2 {
				return nil, fmt.Errorf("line %d: screenshot takes a criterion id and an optional caption", line)
			}
			st = Step{Action: ActionScreenshot, Criterion: rest[0]}
			if len(rest) == 2 {
				st.Caption = rest[1]
			}
		default:
			return nil, fmt.Errorf("line %d: unknown action %q", line, verb)
		}
		if crit != "" {
			st.Criterion = crit
		}
		p.Steps = append(p.Steps, st)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}

var durationRe = regexp.MustCompile(`^\d+(\.\d+)?(ms|s|m)?$`)

// splitArgs splits a line on spaces, honouring double and single quotes and
// backslash escapes inside double quotes.
func splitArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inWord := false
	var quote rune
	esc := false
	for _, r := range s {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case quote != 0:
			if r == '\\' && quote == '"' {
				esc = true
			} else if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inWord = true
		case r == ' ' || r == '\t':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	if inWord {
		out = append(out, cur.String())
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty line")
	}
	return out, nil
}

var criterionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Validate checks every step and criterion. A step naming a criterion that
// is not declared adds it, with the step's caption as its text.
func (p *Plan) Validate() error {
	if len(p.Steps) == 0 {
		return fmt.Errorf("plan has no steps")
	}
	known := map[string]bool{}
	for i, c := range p.Criteria {
		if !criterionIDRe.MatchString(c.ID) {
			return fmt.Errorf("criterion %d: id %q must match %s", i, c.ID, criterionIDRe)
		}
		if known[c.ID] {
			return fmt.Errorf("criterion %q is declared twice", c.ID)
		}
		known[c.ID] = true
	}
	for i, s := range p.Steps {
		at := fmt.Sprintf("step %d (%s)", i+1, s.Action)
		switch s.Action {
		case ActionNavigate:
			if s.URL == "" {
				return fmt.Errorf("%s: url is required", at)
			}
		case ActionClick:
			if s.Selector == "" {
				return fmt.Errorf("%s: selector is required", at)
			}
		case ActionFill:
			if s.Selector == "" {
				return fmt.Errorf("%s: selector is required", at)
			}
		case ActionWait:
			if s.Selector == "" && s.Duration <= 0 {
				return fmt.Errorf("%s: a selector or a duration is required", at)
			}
			if s.Duration > Duration(5*time.Minute) {
				return fmt.Errorf("%s: duration over 5m", at)
			}
		case ActionAssertText:
			if s.Selector == "" || s.Text == "" {
				return fmt.Errorf("%s: selector and text are required", at)
			}
		case ActionScreenshot:
			if s.Criterion == "" {
				return fmt.Errorf("%s: criterion is required", at)
			}
		default:
			return fmt.Errorf("step %d: unknown action %q", i+1, s.Action)
		}
		if s.Timeout < 0 {
			return fmt.Errorf("%s: negative timeout", at)
		}
		if s.Criterion != "" {
			if !criterionIDRe.MatchString(s.Criterion) {
				return fmt.Errorf("%s: criterion id %q must match %s", at, s.Criterion, criterionIDRe)
			}
			if !known[s.Criterion] {
				known[s.Criterion] = true
				p.Criteria = append(p.Criteria, Criterion{ID: s.Criterion, Text: s.Caption})
			}
		}
	}
	return nil
}

// ResolveURL joins a step URL with the plan's base URL.
func (p *Plan) ResolveURL(u string) string {
	if p.BaseURL == "" || strings.Contains(u, "://") || strings.HasPrefix(u, "about:") || strings.HasPrefix(u, "data:") {
		return u
	}
	return strings.TrimRight(p.BaseURL, "/") + "/" + strings.TrimLeft(u, "/")
}

// criterionText returns a criterion's text.
func (p *Plan) criterionText(id string) string {
	for _, c := range p.Criteria {
		if c.ID == id {
			return c.Text
		}
	}
	return ""
}
