package recorder

import (
	"strings"
	"testing"
	"time"
)

func TestParseScript(t *testing.T) {
	p, err := ParseScript(`
# sign-in walkthrough
name Sign in
base http://localhost:3000/
criterion A-001 "Given a user, when they sign in, then the dashboard greets them"
navigate /login
fill "#email" "ada@example.com"
type #password 's3cret word'
click "button[type=submit]"
wait #dashboard
wait 250ms
assert_text h1 "Welcome, \"Ada\"" @A-001
screenshot A-002 "Settings link visible"
`)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Sign in" || p.BaseURL != "http://localhost:3000/" || len(p.Steps) != 8 {
		t.Fatalf("plan %+v", p)
	}
	if s := p.Steps[2]; s.Action != ActionFill || s.Selector != "#password" || s.Value != "s3cret word" {
		t.Fatalf("fill %+v", s)
	}
	if s := p.Steps[5]; s.Action != ActionWait || time.Duration(s.Duration) != 250*time.Millisecond || s.Selector != "" {
		t.Fatalf("wait duration %+v", s)
	}
	if s := p.Steps[6]; s.Action != ActionAssertText || s.Text != `Welcome, "Ada"` || s.Criterion != "A-001" {
		t.Fatalf("assert %+v", s)
	}
	// A-002 is declared by its screenshot step.
	if len(p.Criteria) != 2 || p.Criteria[1].ID != "A-002" || p.Criteria[1].Text != "Settings link visible" {
		t.Fatalf("criteria %+v", p.Criteria)
	}
	if got := p.ResolveURL("/login"); got != "http://localhost:3000/login" {
		t.Fatalf("resolve %s", got)
	}
	if got := p.ResolveURL("https://other/x"); got != "https://other/x" {
		t.Fatalf("absolute %s", got)
	}
}

func TestParseScriptErrors(t *testing.T) {
	for _, src := range []string{
		"",
		"navigate",
		"fill #a",
		"click a b",
		"jump /x",
		`fill "#a "unterminated`,
		"assert_text h1",
		"wait",
		"screenshot",
		"navigate /x @bad id!",
		"criterion A-1 one\ncriterion A-1 two\nnavigate /",
	} {
		if _, err := ParseScript(src); err == nil {
			t.Errorf("%q: accepted", src)
		}
	}
}

func TestParsePlanJSONAndYAML(t *testing.T) {
	j := `{"name":"x","base_url":"http://h","criteria":[{"id":"A-1","text":"shows"}],
	  "steps":[{"action":"navigate","url":"/"},{"action":"wait","duration":"1.5s"},
	  {"action":"wait","duration":200},{"action":"assert_text","selector":"h1","text":"Hi","criterion":"A-1","timeout":"3s"}]}`
	p, err := ParsePlan([]byte(j))
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(p.Steps[1].Duration) != 1500*time.Millisecond || time.Duration(p.Steps[2].Duration) != 200*time.Millisecond || time.Duration(p.Steps[3].Timeout) != 3*time.Second {
		t.Fatalf("durations %+v", p.Steps)
	}
	y := `
base_url: http://h
steps:
  - action: navigate
    url: /a
  - action: fill
    selector: "#q"
    value: ""
  - action: screenshot
    criterion: A-9
    caption: Results
    timeout: 2s
`
	p, err = ParsePlan([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 3 || p.Criteria[0].ID != "A-9" || time.Duration(p.Steps[2].Timeout) != 2*time.Second {
		t.Fatalf("yaml %+v", p)
	}
	if _, err := ParsePlan([]byte(`[{"action":"click","selector":"a"}]`)); err != nil {
		t.Fatalf("bare list: %v", err)
	}
	for _, bad := range []string{`{"steps":[{"action":"click"}]}`, `{"steps":[{"action":"navigate","url":"/","bogus":1}]}`, "steps:\n  - action: teleport\n", `{"steps":[]}`, `{"steps":[{"action":"wait","duration":"forever"}]}`} {
		if _, err := ParsePlan([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", strings.TrimSpace(bad))
		}
	}
}
