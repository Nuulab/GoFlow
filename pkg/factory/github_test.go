package factory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeGitHub is a minimal GitHub REST API for the calls the factory makes.
type fakeGitHub struct {
	mu       sync.Mutex
	token    string
	pulls    map[int]map[string]any
	statuses []map[string]any
	comments []string
	merges   []map[string]any
	headSHA  func() string // the branch head as GitHub would see it
}

func newFakeGitHub(token string) (*fakeGitHub, *httptest.Server) {
	fg := &fakeGitHub{token: token, pulls: map[int]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(fg.serve))
	return fg, srv
}

func (fg *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	fg.mu.Lock()
	defer fg.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+fg.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/pulls"):
		head := r.URL.Query().Get("head")
		out := []map[string]any{}
		for _, pr := range fg.pulls {
			if "acme:"+pr["head_ref"].(string) == head && pr["state"] == "open" {
				out = append(out, pr)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/pulls"):
		n := len(fg.pulls) + 1
		pr := map[string]any{"number": n, "html_url": "https://github.com/acme/app/pull/" + itoa(n), "state": "open",
			"head_ref": body["head"], "base": body["base"], "title": body["title"]}
		fg.pulls[n] = pr
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(pr)
	case r.Method == http.MethodPatch && strings.Contains(p, "/pulls/"):
		_ = json.NewEncoder(w).Encode(map[string]any{})
	case r.Method == http.MethodPost && strings.Contains(p, "/statuses/"):
		body["sha"] = p[strings.LastIndex(p, "/")+1:]
		fg.statuses = append(fg.statuses, body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	case r.Method == http.MethodPost && strings.Contains(p, "/issues/"):
		fg.comments = append(fg.comments, body["body"].(string))
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	case r.Method == http.MethodPut && strings.HasSuffix(p, "/merge"):
		if fg.headSHA != nil && body["sha"] != fg.headSHA() {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"message":"Head branch was modified. Review and try the merge again."}`)
			return
		}
		fg.merges = append(fg.merges, body)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": "feedface00000000000000000000000000000000", "merged": true, "message": "Pull Request successfully merged"})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestGitHubClient(t *testing.T) {
	fg, srv := newFakeGitHub("tok")
	defer srv.Close()
	c := &GitHubClient{BaseURL: srv.URL, Token: func(context.Context) (string, error) { return "tok", nil }}
	ctx := context.Background()
	pr, err := c.EnsurePullRequest(ctx, "acme", "app", "factory/GF-1-1", "main", "GF-1: x", "body")
	if err != nil || pr.Number != 1 {
		t.Fatalf("%v %+v", err, pr)
	}
	again, err := c.EnsurePullRequest(ctx, "acme", "app", "factory/GF-1-1", "main", "GF-1: x", "body 2")
	if err != nil || again.Number != 1 || len(fg.pulls) != 1 {
		t.Fatalf("update opened a second PR: %v %+v", err, again)
	}
	if err := c.SetStatus(ctx, "acme", "app", "abc123", "success", strings.Repeat("d", 200), ""); err != nil {
		t.Fatal(err)
	}
	if fg.statuses[0]["context"] != QAGateContext || len(fg.statuses[0]["description"].(string)) > 140 {
		t.Fatalf("%+v", fg.statuses[0])
	}
	fg.headSHA = func() string { return "abc123" }
	if _, err := c.Merge(ctx, "acme", "app", 1, "stale00", "t", "m"); err == nil {
		t.Fatal("merged a head other than the receipt's")
	}
	sha, err := c.Merge(ctx, "acme", "app", 1, "abc123", "t", "m")
	if err != nil || sha == "" || fg.merges[0]["merge_method"] != "merge" {
		t.Fatalf("%v %s %+v", err, sha, fg.merges)
	}
	bad := &GitHubClient{BaseURL: srv.URL, Token: func(context.Context) (string, error) { return "wrong", nil }}
	if err := bad.SetStatus(ctx, "acme", "app", "x", "success", "", ""); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("bad token: %v", err)
	}
}

// TestE2EGitHubMode runs a mission against "GitHub": a local bare repository
// stands in for github.com (clone and push) and a fake REST API takes the
// pull request, the qa-gate statuses, the receipt comment and the merge.
func TestE2EGitHubMode(t *testing.T) {
	src := newTestRepo(t)
	remotes := t.TempDir()
	bare := filepath.Join(remotes, "acme", "app.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", src, bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	fg, srv := newFakeGitHub("ghs_test")
	defer srv.Close()
	fg.headSHA = func() string {
		out, _ := git(context.Background(), bare, "rev-parse", "refs/heads/factory/APP-1-1")
		return out
	}
	f := newTestFactory(t, func(c *Config) {
		c.GitHubToken = "ghs_test"
		c.GitHubAPIURL = srv.URL
		c.GitHubGitURL = "file://" + remotes
	})
	ctx := context.Background()
	p, err := f.CreateProject(ctx, ProjectInput{Key: "APP", Repo: Repo{Provider: ProviderGitHub, Owner: "acme", Name: "app"},
		Settings: &ProjectSettings{Checks: passingChecks, Simulated: true}})
	if err != nil {
		t.Fatal(err)
	}
	wo := newWorkOrder(t, f, p.ID, TierT2)
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("%s (%s)%s", m.Status, m.BlockedReason, stageSummary(m))
	}
	if m.PR == nil || m.PR.Number != 1 || m.MergeSHA == "" {
		t.Fatalf("pr %+v merge %s", m.PR, m.MergeSHA)
	}
	// The branch was pushed at the receipt's head.
	if got := fg.headSHA(); got != m.HeadSHA {
		t.Fatalf("pushed head %s, mission head %s", got, m.HeadSHA)
	}
	fg.mu.Lock()
	defer fg.mu.Unlock()
	if len(fg.merges) != 1 || fg.merges[0]["sha"] != m.HeadSHA {
		t.Fatalf("merge calls %+v", fg.merges)
	}
	var states []string
	for _, s := range fg.statuses {
		if s["sha"] == m.HeadSHA {
			states = append(states, s["state"].(string))
		}
	}
	if len(states) < 2 || states[len(states)-1] != "success" {
		t.Fatalf("qa-gate statuses on the head: %v", states)
	}
	if len(fg.comments) != 1 || !strings.Contains(fg.comments[0], "QA receipt") || !strings.Contains(fg.comments[0], m.ReceiptID) {
		t.Fatalf("comments %v", fg.comments)
	}
	if _, err := os.Stat(m.Workspace); err == nil {
		t.Errorf("workspace not cleaned up")
	}
}
