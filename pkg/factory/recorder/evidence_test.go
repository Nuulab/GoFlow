package recorder

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestAssemblerEvidence(t *testing.T) {
	dir := t.TempDir()
	plan, err := ParseScript("base http://app\ncriterion A-001 dashboard greets\ncriterion A-002 settings\nnavigate /\nassert_text h1 Hi @A-001\nclick #settings @A-002\nnavigate /never")
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewAssembler(dir, plan, 2)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	a.SetStep(1)
	a.RequestStarted("r1", "GET", "http://app/", "Document", map[string]string{"Cookie": "sid=secret", "Accept": "text/html"}, t0)
	a.ResponseReceived("r1", 200, "OK", "h2", "text/html", "127.0.0.1", map[string]string{"Set-Cookie": "sid=secret2"}, t0.Add(20*time.Millisecond))
	a.RequestFinished("r1", 1234, t0.Add(30*time.Millisecond))
	a.RequestStarted("r2", "GET", "http://app/api", "XHR", map[string]string{"Authorization": "Bearer tok"}, t0)
	a.ResponseReceived("r2", 500, "Internal", "http/1.1", "application/json", "", nil, t0.Add(5*time.Millisecond))
	a.RequestStarted("r3", "GET", "http://blocked/x", "Script", nil, t0)
	a.RequestFailed("r3", "net::ERR_BLOCKED_BY_CLIENT", false, t0.Add(time.Millisecond))
	a.Console(ConsoleEntry{Level: "error", Text: "boom"})
	a.Console(ConsoleEntry{Level: "exception", Text: "TypeError: x"})
	a.Frame([]byte{0xFF, 0xD8, 1}, t0)
	a.StepDone(StepResult{Index: 1, Action: "navigate", Status: StatusPassed})
	a.SetStep(2)
	a.Frame([]byte{0xFF, 0xD8, 2}, t0)
	a.Frame([]byte{0xFF, 0xD8, 3}, t0) // over the cap of 2
	if err := a.CriterionShot("A-001", "", []byte("\x89PNG"), 2, "http://app/"); err != nil {
		t.Fatal(err)
	}
	a.StepDone(StepResult{Index: 2, Action: "assert_text", Status: StatusPassed, Criterion: "A-001"})
	a.SetStep(3)
	shot := a.FailureShot(3, []byte("\x89PNG"))
	a.StepDone(StepResult{Index: 3, Action: "click", Status: StatusFailed, Error: "timed out", Screenshot: shot, Criterion: "A-002"})

	s, err := a.Finish(nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Passed {
		t.Fatal("a failed step must fail the run")
	}
	if len(s.Steps) != 4 || s.Steps[3].Status != StatusSkipped || s.Steps[3].Describe != "navigate /never" {
		t.Fatalf("steps %+v", s.Steps)
	}
	if len(s.Criteria) != 2 || s.Criteria[0].Status != CriterionCaptured || s.Criteria[0].Caption != "A-001: dashboard greets" ||
		s.Criteria[0].Screenshot != "screenshots/A-001.png" || s.Criteria[1].Status != CriterionMissing {
		t.Fatalf("criteria %+v", s.Criteria)
	}
	if s.Screencast.Frames != 2 || s.Screencast.Dropped != 1 || s.Console.Errors != 1 || s.Console.Exceptions != 1 {
		t.Fatalf("counts %+v %+v", s.Screencast, s.Console)
	}
	if s.Network.Requests != 3 || s.Network.Failed != 1 || s.Network.Status5x != 1 {
		t.Fatalf("network %+v", s.Network)
	}
	for _, f := range []string{SummaryFile, ConsoleFile, NetworkFile, FrameIndexFile, "screenshots/A-001.png", "screenshots/failure-step-3.png", "screencast/frame-000002.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	var har struct {
		Log struct {
			Version string `json:"version"`
			Entries []struct {
				Request struct {
					URL     string      `json:"url"`
					Headers []harHeader `json:"headers"`
				} `json:"request"`
				Response struct {
					Status  int         `json:"status"`
					Headers []harHeader `json:"headers"`
				} `json:"response"`
				Time    float64 `json:"time"`
				Failure string  `json:"_failure"`
				Step    int     `json:"_step"`
			} `json:"entries"`
		} `json:"log"`
	}
	readJSON(t, filepath.Join(dir, NetworkFile), &har)
	if har.Log.Version != "1.2" || len(har.Log.Entries) != 3 || har.Log.Entries[0].Time != 30 || har.Log.Entries[2].Failure == "" || har.Log.Entries[0].Step != 1 {
		t.Fatalf("har %+v", har.Log)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, NetworkFile))
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "Bearer tok") {
		t.Fatalf("credentials in HAR: %s", raw)
	}
	var idx struct {
		Frames []Frame `json:"frames"`
	}
	readJSON(t, filepath.Join(dir, FrameIndexFile), &idx)
	if len(idx.Frames) != 2 || idx.Frames[1].Step != 2 || idx.Frames[1].File != "screencast/frame-000002.jpg" {
		t.Fatalf("frames %+v", idx.Frames)
	}
}

func TestAssemblerAllPassAndRunError(t *testing.T) {
	plan, _ := ParseScript("navigate http://x @C1")
	a, _ := NewAssembler(t.TempDir(), plan, 0)
	a.CriterionShot("C1", "home", []byte("png"), 1, "http://x")
	a.StepDone(StepResult{Index: 1, Action: "navigate", Status: StatusPassed, Criterion: "C1"})
	s, err := a.Finish(nil)
	if err != nil || !s.Passed || s.Criteria[0].Caption != "C1: home" {
		t.Fatalf("pass: %v %+v", err, s)
	}
	b, _ := NewAssembler(t.TempDir(), plan, 0)
	s, _ = b.Finish(errors.New("no browser"))
	if s.Passed || s.Error != "no browser" || s.Steps[0].Status != StatusSkipped {
		t.Fatalf("run error: %+v", s)
	}
}
