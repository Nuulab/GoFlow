package recorder

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Evidence layout under the output directory:
//
//	summary.json             the run: steps, criteria, counts, pass/fail
//	screenshots/<id>.png     one captioned screenshot per criterion
//	screenshots/failure-step-<n>.png   the page when a step failed
//	screencast/frame-<n>.jpg the walkthrough as frames
//	screencast/index.json    frame files with timestamps and the step shown
//	console.json             console messages and uncaught exceptions
//	network.har.json         requests and responses, HAR 1.2 shaped
const (
	SummaryFile    = "summary.json"
	ConsoleFile    = "console.json"
	NetworkFile    = "network.har.json"
	ScreencastDir  = "screencast"
	ScreenshotsDir = "screenshots"
	FrameIndexFile = "screencast/index.json"
)

// Step and criterion outcomes.
const (
	StatusPassed  = "passed"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"

	CriterionCaptured = "captured" // screenshot taken after its step passed
	CriterionMissing  = "missing"  // its step failed or never ran
)

// StepResult is one step's outcome.
type StepResult struct {
	Index      int    `json:"index"` // 1-based
	Action     string `json:"action"`
	Describe   string `json:"describe"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"duration_ms"`
	Criterion  string `json:"criterion,omitempty"`
	Screenshot string `json:"screenshot,omitempty"` // failure screenshot
}

// CriterionResult is one acceptance criterion's evidence.
type CriterionResult struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Caption    string `json:"caption"`
	Status     string `json:"status"`
	Screenshot string `json:"screenshot,omitempty"` // relative to the output directory
	Step       int    `json:"step,omitempty"`
	URL        string `json:"url,omitempty"`
}

// ConsoleEntry is one console message or uncaught exception.
type ConsoleEntry struct {
	Time   time.Time `json:"time"`
	Level  string    `json:"level"` // log, info, warning, error, debug, exception
	Text   string    `json:"text"`
	URL    string    `json:"url,omitempty"`
	Line   int64     `json:"line,omitempty"`
	Step   int       `json:"step,omitempty"`
	Source string    `json:"source,omitempty"` // console or exception
}

// Frame is one screencast frame in the index.
type Frame struct {
	File string    `json:"file"`
	Time time.Time `json:"time"`
	Step int       `json:"step"`
}

// Summary is summary.json.
type Summary struct {
	Plan       string            `json:"plan,omitempty"`
	BaseURL    string            `json:"base_url,omitempty"`
	Started    time.Time         `json:"started"`
	Finished   time.Time         `json:"finished"`
	DurationMs int64             `json:"duration_ms"`
	Passed     bool              `json:"passed"`
	Steps      []StepResult      `json:"steps"`
	Criteria   []CriterionResult `json:"criteria"`
	Screencast struct {
		Frames  int    `json:"frames"`
		Dropped int    `json:"dropped,omitempty"`
		Index   string `json:"index"`
	} `json:"screencast"`
	Console struct {
		Total      int    `json:"total"`
		Errors     int    `json:"errors"`
		Exceptions int    `json:"exceptions"`
		File       string `json:"file"`
	} `json:"console"`
	Network struct {
		Requests int    `json:"requests"`
		Failed   int    `json:"failed"`
		Status4x int    `json:"status_4xx"`
		Status5x int    `json:"status_5xx"`
		File     string `json:"file"`
	} `json:"network"`
	Error string `json:"error,omitempty"`
}

// Assembler collects evidence events (from the browser, or from tests) and
// writes the evidence directory. It is safe for concurrent use. Frames and
// screenshots are written to disk as they arrive; logs are written by Finish.
type Assembler struct {
	mu        sync.Mutex
	dir       string
	plan      *Plan
	started   time.Time
	step      int // current 1-based step
	steps     []StepResult
	criteria  map[string]*CriterionResult
	console   []ConsoleEntry
	reqs      map[string]*harEntry
	reqOrder  []string
	frames    []Frame
	dropped   int
	maxFrames int
	maxLogs   int
	now       func() time.Time
}

// NewAssembler creates the output directory and an assembler for the plan.
func NewAssembler(dir string, plan *Plan, maxFrames int) (*Assembler, error) {
	for _, d := range []string{dir, filepath.Join(dir, ScreenshotsDir), filepath.Join(dir, ScreencastDir)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if maxFrames <= 0 {
		maxFrames = 3000
	}
	a := &Assembler{dir: dir, plan: plan, started: time.Now(), criteria: map[string]*CriterionResult{},
		reqs: map[string]*harEntry{}, maxFrames: maxFrames, maxLogs: 10000, now: time.Now}
	for _, c := range plan.Criteria {
		a.criteria[c.ID] = &CriterionResult{ID: c.ID, Text: c.Text, Caption: captionFor(c.ID, c.Text, ""), Status: CriterionMissing}
	}
	return a, nil
}

func captionFor(id, text, caption string) string {
	if caption != "" {
		return id + ": " + caption
	}
	if text != "" {
		return id + ": " + text
	}
	return id
}

// SetStep marks the step now running (1-based); frames and logs carry it.
func (a *Assembler) SetStep(n int) {
	a.mu.Lock()
	a.step = n
	a.mu.Unlock()
}

// StepDone records a step's result.
func (a *Assembler) StepDone(r StepResult) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.steps = append(a.steps, r)
}

// Console records a console message.
func (a *Assembler) Console(e ConsoleEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.console) >= a.maxLogs {
		return
	}
	if e.Time.IsZero() {
		e.Time = a.now()
	}
	if e.Step == 0 {
		e.Step = a.step
	}
	if len(e.Text) > 4000 {
		e.Text = e.Text[:4000] + "…"
	}
	a.console = append(a.console, e)
}

// Frame writes one screencast frame (JPEG bytes) and indexes it. It returns
// false once MaxFrames is reached (later frames are counted as dropped).
func (a *Assembler) Frame(jpeg []byte, at time.Time) bool {
	a.mu.Lock()
	if len(a.frames) >= a.maxFrames {
		a.dropped++
		a.mu.Unlock()
		return false
	}
	n := len(a.frames) + 1
	name := fmt.Sprintf("%s/frame-%06d.jpg", ScreencastDir, n)
	if at.IsZero() {
		at = a.now()
	}
	a.frames = append(a.frames, Frame{File: name, Time: at, Step: a.step})
	a.mu.Unlock()
	return os.WriteFile(filepath.Join(a.dir, name), jpeg, 0o644) == nil
}

// CriterionShot writes a criterion's captioned screenshot (PNG bytes).
func (a *Assembler) CriterionShot(id, caption string, png []byte, step int, url string) error {
	name := filepath.ToSlash(filepath.Join(ScreenshotsDir, safeName(id)+".png"))
	if err := os.WriteFile(filepath.Join(a.dir, name), png, 0o644); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.criteria[id]
	if c == nil {
		c = &CriterionResult{ID: id}
		a.criteria[id] = c
	}
	c.Caption = captionFor(id, c.Text, caption)
	c.Status = CriterionCaptured
	c.Screenshot = name
	c.Step = step
	c.URL = url
	return nil
}

// FailureShot writes the page at a failed step and returns its path.
func (a *Assembler) FailureShot(step int, png []byte) string {
	name := filepath.ToSlash(filepath.Join(ScreenshotsDir, fmt.Sprintf("failure-step-%d.png", step)))
	if os.WriteFile(filepath.Join(a.dir, name), png, 0o644) != nil {
		return ""
	}
	return name
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func safeName(s string) string { return unsafeChars.ReplaceAllString(s, "_") }

// ---------- network (HAR) ----------

type harHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harEntry struct {
	StartedDateTime time.Time `json:"startedDateTime"`
	Time            float64   `json:"time"`
	Request         struct {
		Method      string      `json:"method"`
		URL         string      `json:"url"`
		HTTPVersion string      `json:"httpVersion"`
		Headers     []harHeader `json:"headers"`
		QueryString []harHeader `json:"queryString"`
		Cookies     []any       `json:"cookies"`
		HeadersSize int         `json:"headersSize"`
		BodySize    int         `json:"bodySize"`
	} `json:"request"`
	Response struct {
		Status      int64       `json:"status"`
		StatusText  string      `json:"statusText"`
		HTTPVersion string      `json:"httpVersion"`
		Headers     []harHeader `json:"headers"`
		Cookies     []any       `json:"cookies"`
		Content     struct {
			Size     int64  `json:"size"`
			MimeType string `json:"mimeType"`
		} `json:"content"`
		RedirectURL string `json:"redirectURL"`
		HeadersSize int    `json:"headersSize"`
		BodySize    int64  `json:"bodySize"`
	} `json:"response"`
	Cache   struct{} `json:"cache"`
	Timings struct {
		Send    float64 `json:"send"`
		Wait    float64 `json:"wait"`
		Receive float64 `json:"receive"`
	} `json:"timings"`
	ServerIP     string `json:"serverIPAddress,omitempty"`
	ResourceType string `json:"_resourceType,omitempty"`
	Failure      string `json:"_failure,omitempty"`
	Step         int    `json:"_step,omitempty"`

	start, responded time.Time
}

// redactedHeaders never reach the evidence: it is shown to people.
var redactedHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true, "set-cookie": true,
	"x-api-key": true, "x-auth-token": true, "x-csrf-token": true,
}

func harHeaders(h map[string]string) []harHeader {
	out := make([]harHeader, 0, len(h))
	for k, v := range h {
		if redactedHeaders[strings.ToLower(k)] {
			v = "[redacted]"
		}
		out = append(out, harHeader{Name: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RequestStarted records a request.
func (a *Assembler) RequestStarted(id, method, url, resourceType string, headers map[string]string, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if at.IsZero() {
		at = a.now()
	}
	e, ok := a.reqs[id]
	if ok && e.Response.Status != 0 {
		// A redirect reuses the request id: keep the hop under a new key.
		hop := fmt.Sprintf("%s#%d", id, len(a.reqOrder))
		a.reqs[hop] = e
		for i, k := range a.reqOrder {
			if k == id {
				a.reqOrder[i] = hop
			}
		}
		ok = false
	}
	if !ok {
		if len(a.reqOrder) >= a.maxLogs {
			return
		}
		e = &harEntry{}
		a.reqs[id] = e
		a.reqOrder = append(a.reqOrder, id)
	}
	e.start = at
	e.StartedDateTime = at
	e.Request.Method = method
	e.Request.URL = url
	e.Request.HTTPVersion = "HTTP/1.1"
	e.Request.Headers = harHeaders(headers)
	e.Request.QueryString = []harHeader{}
	e.Request.Cookies = []any{}
	e.Request.HeadersSize = -1
	e.Request.BodySize = -1
	e.Response.Cookies = []any{}
	e.Response.Headers = []harHeader{}
	e.Response.HeadersSize = -1
	e.ResourceType = resourceType
	e.Step = a.step
}

// ResponseReceived records a response's head.
func (a *Assembler) ResponseReceived(id string, status int64, statusText, protocol, mimeType, remoteIP string, headers map[string]string, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.reqs[id]
	if e == nil {
		return
	}
	if at.IsZero() {
		at = a.now()
	}
	e.responded = at
	e.Response.Status = status
	e.Response.StatusText = statusText
	if protocol != "" {
		e.Response.HTTPVersion = strings.ToUpper(protocol)
	}
	e.Response.Headers = harHeaders(headers)
	e.Response.Content.MimeType = mimeType
	e.ServerIP = remoteIP
	e.Timings.Wait = ms(at.Sub(e.start))
}

// RequestFinished records the end of a response body.
func (a *Assembler) RequestFinished(id string, bodyBytes int64, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.reqs[id]
	if e == nil {
		return
	}
	if at.IsZero() {
		at = a.now()
	}
	e.Response.BodySize = bodyBytes
	e.Response.Content.Size = bodyBytes
	if !e.responded.IsZero() {
		e.Timings.Receive = ms(at.Sub(e.responded))
	}
	e.Time = ms(at.Sub(e.start))
}

// RequestFailed records a request that failed or was blocked.
func (a *Assembler) RequestFailed(id, errorText string, canceled bool, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.reqs[id]
	if e == nil {
		return
	}
	if at.IsZero() {
		at = a.now()
	}
	e.Failure = errorText
	if canceled && errorText == "" {
		e.Failure = "canceled"
	}
	e.Time = ms(at.Sub(e.start))
}

func ms(d time.Duration) float64 {
	if d < 0 {
		return 0
	}
	return float64(d.Microseconds()) / 1000
}

// Finish writes console.json, network.har.json, screencast/index.json and
// summary.json, and returns the summary. runErr is a run-level error
// (browser start failure, ...).
func (a *Assembler) Finish(runErr error) (*Summary, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := &Summary{Started: a.started, Finished: a.now()}
	if a.plan != nil {
		s.Plan, s.BaseURL = a.plan.Name, a.plan.BaseURL
	}
	s.DurationMs = s.Finished.Sub(s.Started).Milliseconds()
	s.Steps = append([]StepResult{}, a.steps...)
	// Steps that never ran are skipped.
	if a.plan != nil {
		for i := len(s.Steps); i < len(a.plan.Steps); i++ {
			st := a.plan.Steps[i]
			s.Steps = append(s.Steps, StepResult{Index: i + 1, Action: st.Action, Describe: st.Describe(), Status: StatusSkipped, Criterion: st.Criterion})
		}
	}
	s.Passed = runErr == nil && len(s.Steps) > 0
	for _, st := range s.Steps {
		if st.Status != StatusPassed {
			s.Passed = false
		}
	}
	ids := make([]string, 0, len(a.criteria))
	for id := range a.criteria {
		ids = append(ids, id)
	}
	order := map[string]int{}
	if a.plan != nil {
		for i, c := range a.plan.Criteria {
			order[c.ID] = i + 1
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		oi, oj := order[ids[i]], order[ids[j]]
		if oi != oj {
			return oi != 0 && (oj == 0 || oi < oj)
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		c := *a.criteria[id]
		s.Criteria = append(s.Criteria, c)
		if c.Status != CriterionCaptured {
			s.Passed = false
		}
	}
	if runErr != nil {
		s.Error = runErr.Error()
	}

	s.Screencast.Frames, s.Screencast.Dropped, s.Screencast.Index = len(a.frames), a.dropped, FrameIndexFile
	s.Console.File, s.Console.Total = ConsoleFile, len(a.console)
	for _, c := range a.console {
		switch c.Level {
		case "error", "assert":
			s.Console.Errors++
		case "exception":
			s.Console.Exceptions++
		}
	}
	entries := make([]*harEntry, 0, len(a.reqOrder))
	for _, id := range a.reqOrder {
		e := a.reqs[id]
		entries = append(entries, e)
		switch {
		case e.Failure != "":
			s.Network.Failed++
		case e.Response.Status >= 500:
			s.Network.Status5x++
		case e.Response.Status >= 400:
			s.Network.Status4x++
		}
	}
	s.Network.Requests, s.Network.File = len(entries), NetworkFile

	har := map[string]any{"log": map[string]any{
		"version": "1.2",
		"creator": map[string]string{"name": "goflow-recorder", "version": "1"},
		"pages":   []any{},
		"entries": entries,
	}}
	frames := a.frames
	if frames == nil {
		frames = []Frame{}
	}
	console := a.console
	if console == nil {
		console = []ConsoleEntry{}
	}
	for name, v := range map[string]any{
		ConsoleFile:    console,
		NetworkFile:    har,
		FrameIndexFile: map[string]any{"format": "jpeg", "frames": frames, "dropped": a.dropped},
		SummaryFile:    s,
	} {
		if err := writeJSONFile(filepath.Join(a.dir, name), v); err != nil {
			return s, err
		}
	}
	return s, nil
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
