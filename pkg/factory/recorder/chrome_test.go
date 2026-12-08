package recorder

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const loginPage = `<!doctype html><html><head><title>App</title></head><body>
<form id="f"><input id="email"><button type="submit" id="go">Sign in</button></form>
<script>
console.log("app loaded");
document.getElementById('f').addEventListener('submit', function (e) {
  e.preventDefault();
  fetch('/api/login', {method: 'POST', headers: {'Authorization': 'Bearer secret-token'}}).then(function (r) { return r.json(); }).then(function (j) {
    document.body.innerHTML = '<h1 id="hello">Welcome, ' + document.getElementById('email').value + '</h1><a id="settings" href="/settings">Settings</a>';
    console.error("deliberate error for the log");
  });
  window.__email = document.getElementById('email').value;
});
</script></body></html>`

// TestChromeRecording drives real Chrome. Run with GOFLOW_TEST_CHROME=1.
func TestChromeRecording(t *testing.T) {
	if os.Getenv("GOFLOW_TEST_CHROME") != "1" {
		t.Skip("set GOFLOW_TEST_CHROME=1 to run the chromedp integration test")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, loginPage)
	})
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "sid=cookie-secret")
		fmt.Fprint(w, `{"ok":true}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	plan, err := ParseScript(fmt.Sprintf(`
base %s
criterion A-001 "Given a user, when they sign in, then the page greets them"
navigate /
fill #email ada
click #go
assert_text #hello "Welcome, ada" @A-001
wait 300ms
screenshot A-002 "Settings link is visible"
`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if keep := os.Getenv("GOFLOW_TEST_EVIDENCE_DIR"); keep != "" {
		dir = keep // keep the evidence for inspection
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := Run(ctx, plan, Options{OutDir: dir, NoSandbox: os.Getenv("CI") != "", Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Passed {
		t.Fatalf("run failed: %+v", s.Steps)
	}
	for _, c := range s.Criteria {
		if c.Status != CriterionCaptured {
			t.Fatalf("criterion %+v", c)
		}
		info, err := os.Stat(filepath.Join(dir, c.Screenshot))
		if err != nil || info.Size() < 1000 {
			t.Fatalf("screenshot %s: %v", c.Screenshot, err)
		}
	}
	if s.Network.Requests < 2 || s.Console.Total < 2 || s.Console.Errors < 1 {
		t.Fatalf("logs: network %+v console %+v", s.Network, s.Console)
	}
	if s.Screencast.Frames == 0 {
		t.Fatal("no screencast frames")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, NetworkFile))
	for _, secret := range []string{"secret-token", "cookie-secret"} {
		if contains(raw, secret) {
			t.Fatalf("%s leaked into the HAR", secret)
		}
	}

	// A failing assertion stops the run with a failure screenshot.
	bad, _ := ParseScript(fmt.Sprintf("base %s\nnavigate /\nassert_text title-does-not-exist nope @X\nnavigate /again", srv.URL))
	s, err = Run(ctx, bad, Options{OutDir: t.TempDir(), StepTimeout: time.Second, NoScreencast: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Passed || s.Steps[1].Status != StatusFailed || s.Steps[1].Screenshot == "" || s.Steps[2].Status != StatusSkipped || s.Criteria[0].Status != CriterionMissing {
		t.Fatalf("failing run: %+v", s)
	}
}

func contains(b []byte, s string) bool { return strings.Contains(string(b), s) }
