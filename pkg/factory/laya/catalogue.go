package laya

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Question types (laya-question.schema.json).
const (
	TypeNoul   = "noul"   // P(true) with two labels
	TypeChoice = "choice" // one label of 2..19 options
	TypeScore  = "score"  // an ordinal level; the weakest type, served as a choice
)

// Routing outcomes of one answer.
const (
	RoutedAct      = "act"
	RoutedFallback = "fallback"
	RoutedHuman    = "human"
)

// Area is one catalogue file, factory/laya/questions/<area>.yaml.
type Area struct {
	Area      string               `json:"area" yaml:"area"`
	Version   int                  `json:"version" yaml:"version"`
	Owner     string               `json:"owner" yaml:"owner"`
	Groups    map[string]*Group    `json:"groups" yaml:"groups"`
	Questions map[string]*Question `json:"questions" yaml:"questions"`
}

// Group is a batch group: questions asked together about one rendered state.
type Group struct {
	StateTemplate     string               `json:"state_template" yaml:"state_template"`
	StateBudgetTokens int                  `json:"state_budget_tokens" yaml:"state_budget_tokens"`
	Inputs            map[string]InputRule `json:"inputs" yaml:"inputs"`
	Questions         []string             `json:"questions" yaml:"questions"`
}

// InputRule filters and truncates one input in code before rendering.
type InputRule struct {
	MaxChars int      `json:"max_chars,omitempty" yaml:"max_chars,omitempty"`
	MaxItems int      `json:"max_items,omitempty" yaml:"max_items,omitempty"`
	Filter   string   `json:"filter,omitempty" yaml:"filter,omitempty"`
	Enum     []string `json:"enum,omitempty" yaml:"enum,omitempty"`
}

// Labels are a noul question's words for true and false.
type Labels struct {
	True  string `json:"true" yaml:"true"`
	False string `json:"false" yaml:"false"`
}

// Fallback is the safe answer used when a question does not act.
type Fallback struct {
	Effective string `json:"effective" yaml:"effective"`
	RoutedTo  string `json:"routed_to" yaml:"routed_to"` // fallback or human
	Note      string `json:"note" yaml:"note"`
}

// Question is one catalogue question.
type Question struct {
	Key          string             `json:"-" yaml:"-"`
	Type         string             `json:"type" yaml:"type"`
	Instructions string             `json:"instructions" yaml:"instructions"`
	Labels       *Labels            `json:"labels,omitempty" yaml:"labels,omitempty"`
	Criteria     map[string]string  `json:"criteria,omitempty" yaml:"criteria,omitempty"`
	Threshold    *float64           `json:"threshold,omitempty" yaml:"threshold,omitempty"`
	Thresholds   map[string]float64 `json:"thresholds,omitempty" yaml:"thresholds,omitempty"`
	Fallback     Fallback           `json:"fallback" yaml:"fallback"`
	LabelledSet  string             `json:"labelled_set" yaml:"labelled_set"`
	MinLabelled  int                `json:"min_labelled" yaml:"min_labelled"`
	Acceptance   map[string]any     `json:"acceptance" yaml:"acceptance"`
	UsedBy       string             `json:"used_by" yaml:"used_by"`
	Enabled      bool               `json:"enabled" yaml:"enabled"`
}

// Options returns a question's answers in a stable order: the true and
// false labels of a noul question, or the sorted criteria keys.
func (q *Question) Options() []string {
	if q.Type == TypeNoul {
		if q.Labels == nil {
			return nil
		}
		return []string{q.Labels.True, q.Labels.False}
	}
	keys := make([]string, 0, len(q.Criteria))
	for k := range q.Criteria {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ThresholdFor returns the act threshold of one answer.
func (q *Question) ThresholdFor(answer string) float64 {
	if t, ok := q.Thresholds[answer]; ok {
		return t
	}
	if q.Threshold != nil {
		return *q.Threshold
	}
	return 1.01 // never acts
}

// Stakes is the stakes registry. It lives in code, not in the catalogue,
// because a stakes field in the YAML could be edited by the same change it
// guards. Extend it in Go when you add questions.
type Stakes struct {
	// AdvisoryAnswers lists, per question, the only answers allowed a
	// threshold under 0.9 ("*" for every answer).
	AdvisoryAnswers map[string][]string
	// SafeFallbacks fixes a question's fallback effective answer.
	SafeFallbacks map[string]string
	// MinLabelledFloor is the minimum min_labelled per question;
	// DefaultMinLabelled applies to questions not listed.
	MinLabelledFloor   map[string]int
	DefaultMinLabelled int
}

// DefaultStakes returns the registry for the five starter questions.
func DefaultStakes() Stakes {
	return Stakes{
		AdvisoryAnswers: map[string][]string{
			"changes_screen":        {"yes"},
			"checkpoint_difficulty": {"*"},
			"file_relevant":         {"*"},
		},
		SafeFallbacks: map[string]string{
			"command_risky":         "risky",
			"finding_severity":      "blocking",
			"changes_screen":        "yes",
			"checkpoint_difficulty": "unknown",
			"file_relevant":         "no_list",
		},
		MinLabelledFloor: map[string]int{
			"command_risky":         400,
			"finding_severity":      300,
			"changes_screen":        200,
			"checkpoint_difficulty": 150,
			"file_relevant":         500,
		},
		DefaultMinLabelled: 300,
	}
}

func (s Stakes) advisory(question, answer string) bool {
	for _, a := range s.AdvisoryAnswers[question] {
		if a == "*" || a == answer {
			return true
		}
	}
	return false
}

// Catalogue is the loaded, validated question catalogue.
type Catalogue struct {
	Areas map[string]*Area
	hash  string
}

//go:embed starter/*.yaml
var starterFS embed.FS

// Starter returns the five starter questions (every one enabled:
// false, so each answers its safe fallback until it is switched on).
func Starter() *Catalogue {
	sub, _ := fs.Sub(starterFS, "starter")
	c, err := LoadFS(sub, DefaultStakes())
	if err != nil {
		panic("laya: starter catalogue: " + err.Error())
	}
	return c
}

// LoadDir loads every *.yaml, *.yml and *.json area file in dir (or in
// dir/questions when that exists).
func LoadDir(dir string, stakes Stakes) (*Catalogue, error) {
	if st, err := os.Stat(path.Join(dir, "questions")); err == nil && st.IsDir() {
		dir = path.Join(dir, "questions")
	}
	return LoadFS(os.DirFS(dir), stakes)
}

// LoadFS loads area files from the root of fsys.
func LoadFS(fsys fs.FS, stakes Stakes) (*Catalogue, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var areas []*Area
	h := sha256.New()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(path.Ext(name))
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			continue
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		a, err := ParseArea(data, ext == ".json")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		h.Write([]byte(name))
		h.Write(data)
		areas = append(areas, a)
	}
	c, err := NewCatalogue(stakes, areas...)
	if err != nil {
		return nil, err
	}
	c.hash = hex.EncodeToString(h.Sum(nil))[:12]
	return c, nil
}

// ParseArea decodes one area file (YAML, or JSON when isJSON).
func ParseArea(data []byte, isJSON bool) (*Area, error) {
	var a Area
	if isJSON {
		if err := json.Unmarshal(data, &a); err != nil {
			return nil, err
		}
	} else if err := yaml.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// NewCatalogue validates areas against the schema rules and the stakes
// registry and returns the catalogue.
func NewCatalogue(stakes Stakes, areas ...*Area) (*Catalogue, error) {
	c := &Catalogue{Areas: map[string]*Area{}}
	seen := map[string]*Question{}
	h := sha256.New()
	for _, a := range areas {
		if err := validateArea(a, stakes); err != nil {
			return nil, fmt.Errorf("area %q: %w", a.Area, err)
		}
		if _, dup := c.Areas[a.Area]; dup {
			return nil, fmt.Errorf("area %q is defined twice", a.Area)
		}
		c.Areas[a.Area] = a
		for key, q := range a.Questions {
			if prev, ok := seen[key]; ok && !sameQuestion(prev, q) {
				return nil, fmt.Errorf("question %q is defined differently in two areas (only used_by may differ)", key)
			}
			seen[key] = q
		}
		raw, _ := json.Marshal(a)
		h.Write(raw)
	}
	c.hash = hex.EncodeToString(h.Sum(nil))[:12]
	return c, nil
}

func sameQuestion(a, b *Question) bool {
	ca, cb := *a, *b
	ca.UsedBy, cb.UsedBy = "", ""
	ja, _ := json.Marshal(ca)
	jb, _ := json.Marshal(cb)
	return string(ja) == string(jb)
}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func validateArea(a *Area, stakes Stakes) error {
	if !keyPattern.MatchString(a.Area) {
		return fmt.Errorf("area name must match %s", keyPattern)
	}
	if a.Version < 1 {
		return fmt.Errorf("version must be at least 1")
	}
	if len(a.Groups) == 0 || len(a.Questions) == 0 {
		return fmt.Errorf("an area needs at least one group and one question")
	}
	for key, q := range a.Questions {
		if !keyPattern.MatchString(key) {
			return fmt.Errorf("question key %q must match %s", key, keyPattern)
		}
		q.Key = key
		if err := validateQuestion(q, stakes); err != nil {
			return fmt.Errorf("question %q: %w", key, err)
		}
	}
	for name, g := range a.Groups {
		if !keyPattern.MatchString(name) {
			return fmt.Errorf("group name %q must match %s", name, keyPattern)
		}
		if strings.TrimSpace(g.StateTemplate) == "" {
			return fmt.Errorf("group %q: state_template is required", name)
		}
		if g.StateBudgetTokens < 16 || g.StateBudgetTokens > 8192 {
			return fmt.Errorf("group %q: state_budget_tokens must be 16..8192", name)
		}
		if len(g.Questions) == 0 {
			return fmt.Errorf("group %q: no questions", name)
		}
		for _, qk := range g.Questions {
			if a.Questions[qk] == nil {
				return fmt.Errorf("group %q names unknown question %q", name, qk)
			}
		}
		for in, rule := range g.Inputs {
			if rule.Filter != "" && filters[rule.Filter] == nil {
				return fmt.Errorf("group %q input %q: unknown filter %q", name, in, rule.Filter)
			}
			if len(rule.Enum) == 1 {
				return fmt.Errorf("group %q input %q: enum needs at least 2 values", name, in)
			}
		}
	}
	return nil
}

func validateQuestion(q *Question, stakes Stakes) error {
	if strings.TrimSpace(q.Instructions) == "" {
		return fmt.Errorf("instructions are required")
	}
	switch q.Type {
	case TypeNoul:
		if q.Labels == nil || q.Labels.True == "" || q.Labels.False == "" || q.Labels.True == q.Labels.False {
			return fmt.Errorf("a noul question needs two distinct labels")
		}
		if q.Threshold == nil && len(q.Thresholds) == 0 {
			return fmt.Errorf("a noul question needs threshold or thresholds")
		}
		for label := range q.Thresholds {
			if label != q.Labels.True && label != q.Labels.False {
				return fmt.Errorf("thresholds name %q, which is not a label", label)
			}
		}
	case TypeChoice, TypeScore:
		if len(q.Criteria) < 2 || len(q.Criteria) > 19 {
			return fmt.Errorf("a %s question needs 2 to 19 criteria", q.Type)
		}
		if q.Threshold == nil {
			return fmt.Errorf("a %s question needs a threshold", q.Type)
		}
		if len(q.Thresholds) > 0 {
			return fmt.Errorf("per-label thresholds are for noul questions only")
		}
	default:
		return fmt.Errorf("unknown type %q", q.Type)
	}
	check := func(answer string, t float64) error {
		if t < 0.5 || t > 1 {
			return fmt.Errorf("threshold %.2f for %q is outside 0.5..1", t, answer)
		}
		if t < 0.9 && !stakes.advisory(q.Key, answer) {
			return fmt.Errorf("answer %q acts on a threshold of %.2f, but only advisory answers in the stakes registry may go under 0.9", answer, t)
		}
		return nil
	}
	for _, opt := range q.Options() {
		if err := check(opt, q.ThresholdFor(opt)); err != nil {
			return err
		}
	}
	if q.Fallback.Effective == "" {
		return fmt.Errorf("fallback.effective is required")
	}
	if q.Fallback.RoutedTo != RoutedFallback && q.Fallback.RoutedTo != RoutedHuman {
		return fmt.Errorf("fallback.routed_to must be fallback or human")
	}
	if want, ok := stakes.SafeFallbacks[q.Key]; ok && q.Fallback.Effective != want {
		return fmt.Errorf("fallback.effective must be %q (the stakes registry's safe fallback)", want)
	}
	floor := stakes.DefaultMinLabelled
	if f, ok := stakes.MinLabelledFloor[q.Key]; ok {
		floor = f
	}
	if q.MinLabelled < floor {
		return fmt.Errorf("min_labelled %d is under the floor %d", q.MinLabelled, floor)
	}
	return nil
}

// Hash is a short content hash of the loaded catalogue.
func (c *Catalogue) Hash() string { return c.hash }

// Version is the catalogue's question_set_version: every area at its
// version, plus the content hash.
func (c *Catalogue) Version() string {
	names := make([]string, 0, len(c.Areas))
	for n := range c.Areas {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = fmt.Sprintf("%s@%d", n, c.Areas[n].Version)
	}
	return strings.Join(parts, ",") + " (" + c.hash + ")"
}

// AreaVersion is one area's question_set_version.
func (c *Catalogue) AreaVersion(area string) string {
	a := c.Areas[area]
	if a == nil {
		return ""
	}
	return fmt.Sprintf("%s@%d (%s)", a.Area, a.Version, c.hash)
}

// Lookup returns an area and one of its groups.
func (c *Catalogue) Lookup(area, group string) (*Area, *Group, error) {
	a := c.Areas[area]
	if a == nil {
		return nil, nil, fmt.Errorf("unknown area %q", area)
	}
	g := a.Groups[group]
	if g == nil {
		return nil, nil, fmt.Errorf("area %q has no group %q", area, group)
	}
	return a, g, nil
}
