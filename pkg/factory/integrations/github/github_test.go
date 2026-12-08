package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
)

func rsaKey(t *testing.T) *rsa.PrivateKey {
	testKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		testKey = k
	})
	return testKey
}

const sha1 = "1111111111111111111111111111111111111111"
const sha2 = "2222222222222222222222222222222222222222"

// fakeGitHub records requests and answers from handlers keyed "METHOD path".
type fakeGitHub struct {
	t        *testing.T
	mu       sync.Mutex
	calls    []string
	bodies   map[string][]json.RawMessage
	handlers map[string]http.HandlerFunc
}

func newFake(t *testing.T) (*fakeGitHub, *httptest.Server) {
	f := &fakeGitHub{t: t, bodies: map[string][]json.RawMessage{}, handlers: map[string]http.HandlerFunc{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeGitHub) on(route string, h http.HandlerFunc) { f.handlers[route] = h }

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route := r.Method + " " + r.URL.Path
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	f.mu.Lock()
	f.calls = append(f.calls, route)
	f.bodies[route] = append(f.bodies[route], body)
	h := f.handlers[route]
	f.mu.Unlock()
	if r.Header.Get("X-GitHub-Api-Version") != APIVersion || r.Header.Get("Accept") != "application/vnd.github+json" {
		f.t.Errorf("%s: missing GitHub headers", route)
	}
	if h == nil {
		w.WriteHeader(404)
		w.Write([]byte(`{"message":"Not Found"}`))
		return
	}
	h(w, r)
}

func (f *fakeGitHub) count(route string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == route {
			n++
		}
	}
	return n
}

func (f *fakeGitHub) lastBody(route string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	bs := f.bodies[route]
	if len(bs) == 0 {
		return nil
	}
	var m map[string]any
	_ = json.Unmarshal(bs[len(bs)-1], &m)
	return m
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func requireToken(t *testing.T, r *http.Request, want string) {
	if got := r.Header.Get("Authorization"); got != "Bearer "+want {
		t.Errorf("%s %s: Authorization %q, want token %q", r.Method, r.URL.Path, got, want)
	}
}

/* ───────────────────────── App auth ───────────────────────── */

func TestAppJWT(t *testing.T) {
	key := rsaKey(t)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := NewAppAuth("Iv1.abc", pemKey)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	app.Now = func() time.Time { return now }
	jwt, err := app.JWT()
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatal(jwt)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, h[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	var hdr, claims map[string]any
	b, _ := base64.RawURLEncoding.DecodeString(parts[0])
	json.Unmarshal(b, &hdr)
	b, _ = base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(b, &claims)
	if hdr["alg"] != "RS256" || claims["iss"] != "Iv1.abc" ||
		int64(claims["iat"].(float64)) != now.Unix()-60 || int64(claims["exp"].(float64)) != now.Unix()+540 {
		t.Fatalf("%v %v", hdr, claims)
	}

	// PKCS#8 works too; garbage does not.
	p8, _ := x509.MarshalPKCS8PrivateKey(key)
	if _, err := ParsePrivateKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p8})); err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePrivateKey([]byte("nope")); err == nil {
		t.Fatal("garbage key parsed")
	}
}

func TestInstallationTokenCaching(t *testing.T) {
	f, srv := newFake(t)
	key := rsaKey(t)
	now := time.Unix(1_800_000_000, 0)
	minted := 0
	f.on("POST /app/installations/42/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		// The App JWT authenticates the mint.
		jwt := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if strings.Count(jwt, ".") != 2 {
			t.Errorf("mint without JWT: %q", r.Header.Get("Authorization"))
		}
		minted++
		writeJSON(w, 201, map[string]any{"token": "ghs_" + strconv.Itoa(minted), "expires_at": now.Add(time.Hour)})
	})
	f.on("GET /repos/o/r/installation", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"id": 42})
	})
	app := &AppAuth{AppID: "123", Key: key, BaseURL: srv.URL, Now: func() time.Time { return now }}
	ctx := context.Background()

	id, err := app.RepoInstallation(ctx, "o", "r")
	if err != nil || id != 42 {
		t.Fatalf("installation %d %v", id, err)
	}
	opts := &TokenOptions{RepositoryIDs: []int64{7}, Permissions: map[string]string{"checks": "write", "pull_requests": "write"}}
	ts := app.TokenSource(42, opts)
	for i := 0; i < 3; i++ {
		tok, err := ts(ctx)
		if err != nil || tok != "ghs_1" {
			t.Fatalf("%q %v", tok, err)
		}
	}
	body := f.lastBody("POST /app/installations/42/access_tokens")
	if ids := body["repository_ids"].([]any); len(ids) != 1 || ids[0].(float64) != 7 {
		t.Fatalf("mint body %v", body)
	}
	// A different permission set is a different token.
	if tok, _ := app.TokenSource(42, &TokenOptions{RepositoryIDs: []int64{7}})(ctx); tok != "ghs_2" {
		t.Fatalf("read token %q", tok)
	}
	// 56 minutes later the first token is within the 5-minute margin: re-minted.
	now = now.Add(56 * time.Minute)
	if tok, _ := ts(ctx); tok != "ghs_3" {
		t.Fatalf("refresh %q", tok)
	}
	if minted != 3 {
		t.Fatalf("minted %d", minted)
	}
}

/* ───────────────────────── pull requests, merges, statuses ───────────────────────── */

func TestPullRequestsAndMerge(t *testing.T) {
	f, srv := newFake(t)
	c := &Client{BaseURL: srv.URL, Token: StaticToken("ghp_test")}
	ctx := context.Background()
	open := []map[string]any{}
	f.on("GET /repos/o/r/pulls", func(w http.ResponseWriter, r *http.Request) {
		requireToken(t, r, "ghp_test")
		if r.URL.Query().Get("head") != "o:factory/GF-1-1" || r.URL.Query().Get("state") != "open" {
			t.Errorf("find query %s", r.URL.RawQuery)
		}
		writeJSON(w, 200, open)
	})
	f.on("POST /repos/o/r/pulls", func(w http.ResponseWriter, r *http.Request) {
		pr := map[string]any{"number": 7, "node_id": "PR_7", "html_url": "https://gh/o/r/pull/7", "state": "open",
			"head": map[string]any{"ref": "factory/GF-1-1", "sha": sha1}}
		open = append(open, pr)
		writeJSON(w, 201, pr)
	})
	long := strings.Repeat("é", 250)
	pr, created, err := c.EnsurePullRequest(ctx, "o", "r", NewPullRequest{Title: long, Head: "factory/GF-1-1", Base: "main", Draft: true})
	if err != nil || !created || pr.Number != 7 {
		t.Fatalf("%v %v %+v", err, created, pr)
	}
	body := f.lastBody("POST /repos/o/r/pulls")
	if n := len([]rune(body["title"].(string))); n != MaxTitle || body["maintainer_can_modify"] != false || body["draft"] != true {
		t.Fatalf("create body: title %d runes, %v", n, body)
	}
	pr2, created, _ := c.EnsurePullRequest(ctx, "o", "r", NewPullRequest{Title: "x", Head: "factory/GF-1-1", Base: "main"})
	if created || pr2.Number != 7 || f.count("POST /repos/o/r/pulls") != 1 {
		t.Fatal("a second pull request was opened")
	}

	// Merges name the head SHA; a moved head is refused, never forced.
	if _, err := c.MergePullRequest(ctx, "o", "r", 7, MergeOptions{}); !errors.Is(err, ErrHeadSHARequired) {
		t.Fatalf("merge without sha: %v", err)
	}
	f.on("PUT /repos/o/r/pulls/7/merge", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		if b["sha"] != sha1 {
			writeJSON(w, 409, map[string]any{"message": "Head branch was modified. Review and try the merge again."})
			return
		}
		writeJSON(w, 200, map[string]any{"sha": sha2, "merged": true, "message": "Pull Request successfully merged"})
	})
	res, err := c.MergePullRequest(ctx, "o", "r", 7, MergeOptions{SHA: sha1, CommitTitle: "GF-1: x (#7)"})
	if err != nil || !res.Merged || res.SHA != sha2 {
		t.Fatalf("%v %+v", err, res)
	}
	if b := f.lastBody("PUT /repos/o/r/pulls/7/merge"); b["merge_method"] != "squash" {
		t.Fatalf("merge body %v", b)
	}
	if _, err := c.MergePullRequest(ctx, "o", "r", 7, MergeOptions{SHA: sha2}); !errors.Is(err, ErrHeadMoved) {
		t.Fatalf("moved head: %v", err)
	}

	// Commit statuses.
	f.on("POST /repos/o/r/statuses/"+sha1, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 201, map[string]any{}) })
	if err := c.CreateStatus(ctx, "o", "r", sha1, Status{State: "success", Context: "goflow/qa-gate", Description: strings.Repeat("d", 200)}); err != nil {
		t.Fatal(err)
	}
	if d := f.lastBody("POST /repos/o/r/statuses/" + sha1)["description"].(string); len([]rune(d)) != 140 {
		t.Fatalf("description %d runes", len([]rune(d)))
	}
	if err := c.CreateStatus(ctx, "o", "r", sha1, Status{State: "neutral", Context: "x"}); err == nil {
		t.Fatal("bad state accepted")
	}
	if err := c.CreateStatus(ctx, "o", "r", "main", Status{State: "success", Context: "x"}); err == nil {
		t.Fatal("non-SHA accepted")
	}

	// Labels are set to value.
	f.on("PUT /repos/o/r/issues/7/labels", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, []any{}) })
	if err := c.SetLabels(ctx, "o", "r", 7, nil); err != nil {
		t.Fatal(err)
	}
	if b := f.lastBody("PUT /repos/o/r/issues/7/labels"); b["labels"] == nil {
		t.Fatalf("labels body %v", b)
	}
}

func TestReviewSummaryOnePerRound(t *testing.T) {
	f, srv := newFake(t)
	c := &Client{BaseURL: srv.URL, Token: StaticToken("t")}
	var comments []map[string]any
	nextID := 100
	f.on("GET /repos/o/r/issues/7/comments", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, comments) })
	f.on("POST /repos/o/r/issues/7/comments", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		nextID++
		cm := map[string]any{"id": nextID, "body": b["body"]}
		comments = append(comments, cm)
		writeJSON(w, 201, cm)
	})
	f.on("PATCH /repos/o/r/issues/comments/101", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		comments[0]["body"] = b["body"]
		writeJSON(w, 200, comments[0])
	})
	ctx := context.Background()
	round := ReviewRound{Round: 1, Reviewer: "Ada", Outcome: "changes requested", Threads: 2, Summary: "Rename it.\n<script>", URL: "https://mc/r/1"}
	if _, err := c.PostReviewSummary(ctx, "o", "r", 7, round); err != nil {
		t.Fatal(err)
	}
	// The same round again: unchanged, nothing written.
	if _, err := c.PostReviewSummary(ctx, "o", "r", 7, round); err != nil {
		t.Fatal(err)
	}
	// An edited summary of the same round updates the one comment.
	round.Summary = "Rename it, please."
	if _, err := c.PostReviewSummary(ctx, "o", "r", 7, round); err != nil {
		t.Fatal(err)
	}
	if f.count("POST /repos/o/r/issues/7/comments") != 1 || f.count("PATCH /repos/o/r/issues/comments/101") != 1 {
		t.Fatalf("calls %v", f.calls)
	}
	if !strings.Contains(comments[0]["body"].(string), "> Rename it, please.") ||
		!strings.Contains(comments[0]["body"].(string), Marker("review-round-1")) {
		t.Fatalf("body %q", comments[0]["body"])
	}
	// A new round is a new comment.
	if _, err := c.PostReviewSummary(ctx, "o", "r", 7, ReviewRound{Round: 2, Outcome: "approved"}); err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("%d comments", len(comments))
	}
}

/* ───────────────────────── check runs ───────────────────────── */

func TestReceiptCheckRun(t *testing.T) {
	base := ReceiptCheck{ReceiptID: "rc-1", HeadSHA: sha1, Verdict: "pass", KeyID: "k1", Signature: "c2ln",
		StatementSHA256: "abc", Checks: []ReceiptCheckLine{{Name: "go test | race", Status: "pass", DurationMs: 1500}}}
	cr := ReceiptCheckRun(base)
	if cr.Conclusion != "success" || cr.ExternalID != "rc-1" || cr.Name != QAGateCheck ||
		!strings.Contains(cr.Output.Summary, `go test \| race`) || !strings.Contains(cr.Output.Summary, "key `k1`") {
		t.Fatalf("%+v %s", cr, cr.Output.Summary)
	}
	fail := base
	fail.Verdict = "fail"
	if c := ReceiptCheckRun(fail); c.Conclusion != "failure" {
		t.Fatal(c.Conclusion)
	}
	deferred := base
	deferred.Decision, deferred.Reason = "defer", "t3 paths"
	if c := ReceiptCheckRun(deferred); c.Conclusion != "" || c.Status != "in_progress" || !strings.HasPrefix(c.Output.Title, "Waiting for review") {
		t.Fatalf("%+v", c)
	}
	deny := base
	deny.Decision, deny.Reason = "deny", "merge_hold"
	if c := ReceiptCheckRun(deny); c.Conclusion != "failure" {
		t.Fatal(c.Conclusion)
	}
	// The gate is never neutral.
	bad := CheckRun{Name: QAGateCheck, HeadSHA: sha1, Conclusion: "neutral"}
	if err := bad.validate(); err == nil {
		t.Fatal("neutral qa-gate accepted")
	}
	// A huge summary is cut under GitHub's limit.
	big := CheckRun{Name: "x", HeadSHA: sha1, Output: &CheckRunOutput{Title: "t", Summary: strings.Repeat("é", 40000)}}
	big.validate()
	if len(big.Output.Summary) > MaxSummary {
		t.Fatalf("summary %d bytes", len(big.Output.Summary))
	}
}

func TestPublishReceiptIdempotent(t *testing.T) {
	f, srv := newFake(t)
	c := &Client{BaseURL: srv.URL, Token: StaticToken("ghs_x")}
	var runs []map[string]any
	f.on("GET /repos/o/r/commits/"+sha1+"/check-runs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("check_name") != QAGateCheck || r.URL.Query().Get("app_id") != "99" {
			t.Errorf("list query %s", r.URL.RawQuery)
		}
		writeJSON(w, 200, map[string]any{"total_count": len(runs), "check_runs": runs})
	})
	f.on("POST /repos/o/r/check-runs", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		b["id"] = len(runs) + 1
		runs = append([]map[string]any{b}, runs...) // newest first
		writeJSON(w, 201, b)
	})
	f.on("PATCH /repos/o/r/check-runs/1", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		if _, ok := b["head_sha"]; ok {
			t.Error("update sent head_sha")
		}
		writeJSON(w, 200, map[string]any{"id": 1, "status": b["status"], "conclusion": b["conclusion"]})
	})
	ctx := context.Background()
	rc := ReceiptCheck{ReceiptID: "rc-1", HeadSHA: sha1, Verdict: "pass"}
	if _, err := c.PublishReceipt(ctx, "o", "r", 99, rc); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PublishReceipt(ctx, "o", "r", 99, rc); err != nil {
		t.Fatal(err)
	}
	if f.count("POST /repos/o/r/check-runs") != 1 {
		t.Fatal("a retried publish created a second run")
	}
	if b := f.lastBody("POST /repos/o/r/check-runs"); b["status"] != "completed" || b["conclusion"] != "success" || b["external_id"] != "rc-1" {
		t.Fatalf("create body %v", b)
	}
	// A changed decision is a new run (never an edit to pass).
	rc.Decision, rc.Reason = "deny", "merge_hold"
	if _, err := c.PublishReceipt(ctx, "o", "r", 99, rc); err != nil {
		t.Fatal(err)
	}
	if f.count("POST /repos/o/r/check-runs") != 2 {
		t.Fatal("decision change did not create a new run")
	}
	// UpdateCheckRun is available for in-progress runs.
	if _, err := c.UpdateCheckRun(ctx, "o", "r", 1, CheckRun{HeadSHA: sha1, Conclusion: "failure",
		Output: &CheckRunOutput{Title: "t", Summary: "s"}}); err != nil {
		t.Fatal(err)
	}
}

/* ───────────────────────── rulesets ───────────────────────── */

func TestApplyRuleset(t *testing.T) {
	f, srv := newFake(t)
	c := &Client{BaseURL: srv.URL, Token: StaticToken("t")}
	var stored *Ruleset
	f.on("GET /repos/o/r/rulesets", func(w http.ResponseWriter, r *http.Request) {
		if stored == nil {
			writeJSON(w, 200, []any{})
			return
		}
		writeJSON(w, 200, []map[string]any{{"id": stored.ID, "name": stored.Name}})
	})
	f.on("POST /repos/o/r/rulesets", func(w http.ResponseWriter, r *http.Request) {
		var rs Ruleset
		json.NewDecoder(r.Body).Decode(&rs)
		rs.ID = 5
		stored = &rs
		writeJSON(w, 201, rs)
	})
	f.on("GET /repos/o/r/rulesets/5", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, stored) })
	f.on("PUT /repos/o/r/rulesets/5", func(w http.ResponseWriter, r *http.Request) {
		var rs Ruleset
		json.NewDecoder(r.Body).Decode(&rs)
		rs.ID = 5
		stored = &rs
		writeJSON(w, 200, rs)
	})
	ctx := context.Background()
	want := MainRuleset([]RequiredCheck{{Context: QAGateCheck, IntegrationID: 99}, {Context: "ci", IntegrationID: 15368}})
	if _, wrote, err := c.ApplyRuleset(ctx, "o", "r", want); err != nil || !wrote {
		t.Fatalf("create %v %v", wrote, err)
	}
	if _, wrote, err := c.ApplyRuleset(ctx, "o", "r", want); err != nil || wrote {
		t.Fatalf("re-apply wrote %v %v", wrote, err)
	}
	// Someone loosens it on GitHub: drift is named and the apply repairs it.
	stored.Rules = stored.Rules[:2]
	if d := RulesetDrift(want, *stored); len(d) != 2 || !strings.Contains(strings.Join(d, ","), "missing rule pull_request") {
		t.Fatalf("drift %v", d)
	}
	if _, wrote, err := c.ApplyRuleset(ctx, "o", "r", want); err != nil || !wrote || f.count("PUT /repos/o/r/rulesets/5") != 1 {
		t.Fatalf("repair %v %v", wrote, err)
	}
	fb := FactoryBranchesRuleset(99, "refs/heads/factory/**")
	if fb.BypassActors[0].ActorType != "Integration" || fb.BypassActors[0].ActorID != 99 {
		t.Fatalf("%+v", fb)
	}
}

/* ───────────────────────── webhooks ───────────────────────── */

func TestWebhookVerification(t *testing.T) {
	secret := []byte("hook-secret")
	var got *Delivery
	h := WebhookHandler(secret, func(_ *http.Request, d *Delivery) error { got = d; return nil })
	body := []byte(`{"action":"opened","installation":{"id":42},"repository":{"full_name":"o/r"}}`)
	send := func(sig, delivery string, b []byte) int {
		req := httptest.NewRequest("POST", "/webhooks/github", bytes.NewReader(b))
		if sig != "" {
			req.Header.Set("X-Hub-Signature-256", sig)
		}
		if delivery != "" {
			req.Header.Set("X-GitHub-Delivery", delivery)
		}
		req.Header.Set("X-GitHub-Event", "pull_request")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send(Sign(secret, body), "d-1", body); code != 202 || got == nil || got.InstallationID != 42 ||
		got.Repository != "o/r" || got.Action != "opened" || got.Event != "pull_request" || got.ID != "d-1" {
		t.Fatalf("%d %+v", code, got)
	}
	if code := send("", "d-2", body); code != 401 {
		t.Fatalf("unsigned %d", code)
	}
	if code := send(Sign([]byte("wrong"), body), "d-3", body); code != 401 {
		t.Fatalf("wrong secret %d", code)
	}
	tampered := bytes.Replace(body, []byte("42"), []byte("43"), 1)
	if code := send(Sign(secret, body), "d-4", tampered); code != 401 {
		t.Fatalf("tampered %d", code)
	}
	if code := send("sha1=abc", "d-5", body); code != 401 {
		t.Fatalf("sha1 %d", code)
	}
	if code := send(Sign(secret, body), "", body); code != 422 {
		t.Fatalf("no delivery id %d", code)
	}
	big := httptest.NewRequest("POST", "/", strings.NewReader("x"))
	big.ContentLength = MaxWebhookBytes + 1
	if _, err := ReadWebhook(big, secret); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("too large: %v", err)
	}
}

/* ───────────────────────── errors ───────────────────────── */

func TestAPIErrors(t *testing.T) {
	f, srv := newFake(t)
	c := &Client{BaseURL: srv.URL, Token: StaticToken("t")}
	f.on("GET /repos/o/r/pulls/1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		writeJSON(w, 429, map[string]any{"message": "slow down"})
	})
	f.on("GET /repos/o/r/pulls/2", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(30*time.Second).Unix(), 10))
		writeJSON(w, 403, map[string]any{"message": "API rate limit exceeded"})
	})
	f.on("GET /repos/o/r/pulls/3", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 422, map[string]any{"message": "Validation Failed"})
	})
	ctx := context.Background()
	_, err := c.GetPullRequest(ctx, "o", "r", 1)
	var ae *APIError
	if !errors.As(err, &ae) || !ae.Retryable() || ae.RetryAfter != 7*time.Second || ae.Path != "/repos/o/r/pulls/1" {
		t.Fatalf("429: %v", err)
	}
	if _, err := c.GetPullRequest(ctx, "o", "r", 2); !IsRetryable(err) {
		t.Fatalf("rate-limited 403 not retryable: %v", err)
	}
	if _, err := c.GetPullRequest(ctx, "o", "r", 3); IsRetryable(err) {
		t.Fatal("422 retryable")
	}
	if _, err := c.GetPullRequest(ctx, "o", "r", 4); !IsNotFound(err) {
		t.Fatalf("404: %v", err)
	}
	if _, err := (&Client{BaseURL: srv.URL, Token: StaticToken("")}).GetPullRequest(ctx, "o", "r", 1); err == nil {
		t.Fatal("empty token accepted")
	}
}

func TestEnqueueAndGraphQL(t *testing.T) {
	f, srv := newFake(t)
	c := &Client{BaseURL: srv.URL, Token: StaticToken("t")}
	f.on("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&b)
		if b.Variables["oid"] != sha1 || !strings.Contains(b.Query, "expectedHeadOid") {
			writeJSON(w, 200, map[string]any{"errors": []any{map[string]any{"message": "bad"}}})
			return
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"enqueuePullRequest": map[string]any{
			"mergeQueueEntry": map[string]any{"id": "MQE_1", "state": "QUEUED"}}}})
	})
	id, state, err := c.EnqueuePullRequest(context.Background(), "PR_7", sha1)
	if err != nil || id != "MQE_1" || state != "QUEUED" {
		t.Fatalf("%q %q %v", id, state, err)
	}
	if _, _, err := c.EnqueuePullRequest(context.Background(), "PR_7", ""); !errors.Is(err, ErrHeadSHARequired) {
		t.Fatal(err)
	}
	if _, _, err := c.EnqueuePullRequest(context.Background(), "PR_7", sha2); err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("graphql error: %v", err)
	}
}
