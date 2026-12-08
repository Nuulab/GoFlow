package factory

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type client struct {
	t    *testing.T
	base string
}

func (c *client) do(method, path string, body any, wantStatus int, out any) {
	c.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, wantStatus, data)
	}
	if ct := resp.Header.Get("Content-Type"); len(data) > 0 && !strings.HasPrefix(ct, "application/json") {
		c.t.Fatalf("%s %s: content type %q", method, path, ct)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			c.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
}

func (c *client) waitMission(id string, statuses ...string) map[string]any {
	c.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var m map[string]any
	for time.Now().Before(deadline) {
		c.do("GET", "/v1/missions/"+id, nil, 200, &m)
		for _, s := range statuses {
			if m["status"] == s {
				return m
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	c.t.Fatalf("mission %s stayed %v (%v)", id, m["status"], m["blocked_reason"])
	return nil
}

// TestHTTPContract exercises the REST API the console uses, mounted at
// /api/factory without StripPrefix (as pkg/api mounts it).
func TestHTTPContract(t *testing.T) {
	f := newTestFactory(t)
	mux := http.NewServeMux()
	mux.Handle("/api/factory/", Handler(f))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := &client{t: t, base: srv.URL + "/api/factory"}
	repo := newTestRepo(t)

	// Projects.
	var p map[string]any
	c.do("POST", "/v1/projects", map[string]any{
		"key": "gf", "name": "GoFlow", "description": "demo",
		"repo":     map[string]any{"provider": "local", "path": repo},
		"settings": map[string]any{"checks": passingChecks, "simulated": true, "shell_allow": []string{"go"}},
	}, 201, &p)
	pid := p["id"].(string)
	if p["key"] != "GF" || p["repo"].(map[string]any)["default_branch"] != "main" {
		t.Fatalf("project %v", p)
	}
	settings := p["settings"].(map[string]any)
	if tiers := settings["auto_merge_tiers"].([]any); len(tiers) != 3 {
		t.Fatalf("default auto-merge tiers %v", tiers)
	}
	for _, k := range []string{"created_at", "updated_at"} {
		if _, err := time.Parse(time.RFC3339, p[k].(string)); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
	}
	c.do("POST", "/v1/projects", map[string]any{"key": "GF", "repo": map[string]any{"provider": "local", "path": repo}}, 409, nil)
	c.do("POST", "/v1/projects", map[string]any{"key": "X", "repo": map[string]any{"provider": "local", "path": repo}}, 400, nil)
	c.do("POST", "/v1/projects", map[string]any{"key": "NOPE", "repo": map[string]any{"provider": "local", "path": t.TempDir()}}, 400, nil)
	c.do("POST", "/v1/projects", map[string]any{"key": "T3", "repo": map[string]any{"provider": "github", "owner": "a", "name": "b"},
		"settings": map[string]any{"auto_merge_tiers": []string{"t3"}}}, 400, nil)
	c.do("POST", "/v1/projects", `not json`, 400, nil)

	var list struct{ Projects []map[string]any }
	c.do("GET", "/v1/projects", nil, 200, &list)
	if len(list.Projects) != 1 {
		t.Fatalf("%d projects", len(list.Projects))
	}
	c.do("PATCH", "/v1/projects/"+pid, map[string]any{"name": "GoFlow Core", "settings": map[string]any{"model": "anthropic/claude-opus-5-5"}}, 200, &p)
	if p["name"] != "GoFlow Core" || p["settings"].(map[string]any)["model"] != "anthropic/claude-opus-5-5" || p["settings"].(map[string]any)["simulated"] != true {
		t.Fatalf("patched %v", p)
	}
	c.do("GET", "/v1/projects/"+pid, nil, 200, &p)
	c.do("GET", "/v1/projects/nope", nil, 404, nil)

	// Work orders.
	var wo map[string]any
	c.do("POST", "/v1/projects/"+pid+"/work-orders", map[string]any{
		"title": "Add a status page", "description": "Show the build status.",
		"acceptance_criteria": []string{"The page shows the build status"},
		"risk_tier":           "t1", "priority": "high", "labels": []string{"ui"},
		"assignee": map[string]any{"type": "agent", "id": "factory"}, "created_by": "pat",
	}, 201, &wo)
	woID := wo["id"].(string)
	if wo["key"] != "GF-1" || wo["status"] != "approved" || wo["risk_tier"] != "t1" || len(wo["mission_ids"].([]any)) != 0 {
		t.Fatalf("work order %v", wo)
	}
	var wo2 map[string]any
	c.do("POST", "/v1/projects/"+pid+"/work-orders", map[string]any{"title": "Rotate the signing key", "risk_tier": "t3", "status": "new",
		"acceptance_criteria": []string{"The key rotates"}}, 201, &wo2)
	c.do("POST", "/v1/projects/"+pid+"/work-orders", map[string]any{"title": ""}, 400, nil)
	c.do("POST", "/v1/projects/"+pid+"/work-orders", map[string]any{"title": "x", "risk_tier": "t7"}, 400, nil)
	c.do("POST", "/v1/projects/"+pid+"/work-orders", map[string]any{"title": "x", "status": "done"}, 400, nil)

	var wos struct {
		WorkOrders []map[string]any `json:"work_orders"`
	}
	c.do("GET", "/v1/projects/"+pid+"/work-orders?status=new", nil, 200, &wos)
	if len(wos.WorkOrders) != 1 || wos.WorkOrders[0]["key"] != "GF-2" {
		t.Fatalf("status filter %v", wos.WorkOrders)
	}
	c.do("GET", "/v1/projects/"+pid+"/work-orders?q=STATUS", nil, 200, &wos)
	if len(wos.WorkOrders) != 1 || wos.WorkOrders[0]["key"] != "GF-1" {
		t.Fatalf("q filter %v", wos.WorkOrders)
	}
	// Transitions: new → done is refused (409), a person cannot do a system move (403).
	c.do("PATCH", "/v1/work-orders/"+wo2["id"].(string), map[string]any{"status": "done"}, 409, nil)
	c.do("PATCH", "/v1/work-orders/"+wo2["id"].(string), map[string]any{"status": "approved", "labels": []string{"security"}}, 200, &wo2)
	if wo2["status"] != "approved" {
		t.Fatalf("%v", wo2)
	}
	c.do("PATCH", "/v1/work-orders/"+wo2["id"].(string), map[string]any{"status": "blocked"}, 400, nil)
	c.do("PATCH", "/v1/work-orders/"+wo2["id"].(string), map[string]any{"status": "blocked", "blocked_reason": "dependency"}, 200, &wo2)
	c.do("PATCH", "/v1/work-orders/"+wo2["id"].(string), map[string]any{"status": "approved"}, 200, &wo2)
	c.do("GET", "/v1/work-orders/"+woID, nil, 200, &wo)

	// SSE: subscribe before starting.
	evReq, _ := http.NewRequestWithContext(context.Background(), "GET", c.base+"/v1/events?project_id="+pid, nil)
	evResp, err := http.DefaultClient.Do(evReq)
	if err != nil {
		t.Fatal(err)
	}
	defer evResp.Body.Close()
	if ct := evResp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("events content type %q", ct)
	}
	evCh := make(chan map[string]any, 512)
	go func() {
		sc := bufio.NewScanner(evResp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var e map[string]any
				if json.Unmarshal([]byte(data), &e) == nil {
					evCh <- e
				}
			}
		}
		close(evCh)
	}()

	// Start → 201 {mission}; a second start is refused.
	var started struct{ Mission map[string]any }
	c.do("POST", "/v1/work-orders/"+woID+"/start", nil, 201, &started)
	mid := started.Mission["id"].(string)
	if started.Mission["work_order_id"] != woID || started.Mission["branch"] != "factory/GF-1-1" || len(started.Mission["stages"].([]any)) != 6 {
		t.Fatalf("mission %v", started.Mission)
	}
	c.do("POST", "/v1/work-orders/"+woID+"/start", nil, 409, nil)
	c.do("PATCH", "/v1/work-orders/"+woID, map[string]any{"title": "changed mid-mission"}, 409, nil)

	m := c.waitMission(mid, "merged", "blocked")
	if m["status"] != "merged" {
		t.Fatalf("mission %v", m)
	}
	for _, s := range m["stages"].([]any) {
		st := s.(map[string]any)
		for _, k := range []string{"name", "status", "attempts", "role", "started_at", "finished_at", "summary"} {
			if _, ok := st[k]; !ok {
				t.Errorf("stage %v lacks %s", st["name"], k)
			}
		}
	}
	md := m["merge_decision"].(map[string]any)
	if md["decision"] != "auto_merge" || md["tier"] != "t1" || md["reason"] == "" || md["decided_at"] == "" {
		t.Fatalf("merge decision %v", md)
	}
	if u := m["usage"].(map[string]any); u["tokens_in"].(float64) <= 0 {
		t.Fatalf("usage %v", u)
	}

	var missions struct{ Missions []map[string]any }
	c.do("GET", "/v1/missions?project_id="+pid+"&status=merged", nil, 200, &missions)
	if len(missions.Missions) != 1 {
		t.Fatalf("%d merged missions", len(missions.Missions))
	}
	c.do("GET", "/v1/missions?work_order_id=nope", nil, 200, &missions)
	if len(missions.Missions) != 0 {
		t.Fatal("work_order_id filter")
	}
	c.do("POST", "/v1/missions/"+mid+"/cancel", nil, 409, nil) // a merged mission is never cancelled
	c.do("POST", "/v1/missions/"+mid+"/retry", nil, 409, nil)

	// Receipts and keys.
	var rec map[string]any
	c.do("GET", "/v1/receipts/"+m["receipt_id"].(string), nil, 200, &rec)
	for _, k := range []string{"id", "mission_id", "repo", "branch", "head_sha", "checks", "verdict", "created_at", "key_id", "signature"} {
		if _, ok := rec[k]; !ok {
			t.Errorf("receipt lacks %s", k)
		}
	}
	if rec["head_sha"] != m["head_sha"] || rec["verdict"] != "pass" {
		t.Fatalf("receipt %v", rec)
	}
	var keys map[string]any
	c.do("GET", "/v1/keys", nil, 200, &keys)
	if keys["key_id"] != rec["key_id"] || keys["public_key"] == "" {
		t.Fatalf("keys %v", keys)
	}
	var vr VerifyResult
	c.do("POST", "/v1/receipts/verify", map[string]any{"receipt": rec}, 200, &vr)
	if !vr.Valid {
		t.Fatalf("verify: %s", vr.Reason)
	}
	c.do("POST", "/v1/receipts/verify", map[string]any{"receipt": rec, "head_sha": strings.Repeat("0", 40)}, 200, &vr)
	if vr.Valid || !strings.Contains(vr.Reason, "receipt_stale") {
		t.Fatalf("wrong head: %+v", vr)
	}
	tampered := map[string]any{}
	for k, v := range rec {
		tampered[k] = v
	}
	tampered["verdict"] = "fail"
	c.do("POST", "/v1/receipts/verify", map[string]any{"receipt": tampered}, 200, &vr)
	if vr.Valid || !strings.Contains(vr.Reason, "receipt_signature_invalid") {
		t.Fatalf("tampered: %+v", vr)
	}
	c.do("POST", "/v1/receipts/verify", map[string]any{}, 400, nil)
	c.do("GET", "/v1/receipts/nope", nil, 404, nil)

	// A t3 mission waits for one person's approval over HTTP.
	c.do("POST", "/v1/work-orders/"+wo2["id"].(string)+"/start", nil, 201, &started)
	m3 := c.waitMission(started.Mission["id"].(string), "awaiting_review", "blocked")
	if m3["status"] != "awaiting_review" {
		t.Fatalf("t3 mission %v", m3)
	}
	var appr struct{ Approvals []map[string]any }
	c.do("GET", "/v1/approvals?status=pending", nil, 200, &appr)
	if len(appr.Approvals) != 1 {
		t.Fatalf("%d pending", len(appr.Approvals))
	}
	a := appr.Approvals[0]
	for _, k := range []string{"id", "mission_id", "kind", "status", "requested_at", "receipt_id"} {
		if _, ok := a[k]; !ok {
			t.Errorf("approval lacks %s", k)
		}
	}
	if a["kind"] != "merge_t3" || a["receipt_id"] != m3["receipt_id"] {
		t.Fatalf("approval %v", a)
	}
	c.do("POST", "/v1/approvals/"+a["id"].(string)+"/approve", map[string]any{"decided_by": "agent:sa"}, 403, nil)
	c.do("POST", "/v1/approvals/"+a["id"].(string)+"/approve", map[string]any{"comment": "no name"}, 400, nil)
	var decided map[string]any
	c.do("POST", "/v1/approvals/"+a["id"].(string)+"/approve", map[string]any{"decided_by": "alice", "comment": "lgtm"}, 200, &decided)
	if decided["status"] != "approved" || decided["decided_by"] != "alice" || decided["decided_at"] == nil {
		t.Fatalf("decided %v", decided)
	}
	c.do("POST", "/v1/approvals/"+a["id"].(string)+"/reject", map[string]any{"decided_by": "bob"}, 409, nil)
	c.waitMission(started.Mission["id"].(string), "merged")

	// Stats.
	var st map[string]any
	c.do("GET", "/v1/stats", nil, 200, &st)
	if st["missions"].(map[string]any)["merged"].(float64) != 2 || st["work_orders"].(map[string]any)["done"].(float64) != 2 {
		t.Fatalf("stats %v", st)
	}
	if st["merged_last_7d"].(float64) != 2 {
		t.Fatalf("throughput %v", st)
	}

	// Events carried the loop.
	types := map[string]bool{}
	timeout := time.After(3 * time.Second)
collect:
	for {
		select {
		case e, ok := <-evCh:
			if !ok {
				break collect
			}
			types[e["type"].(string)] = true
			if e["project_id"] != pid {
				t.Errorf("event for another project: %v", e)
			}
			if _, err := time.Parse(time.RFC3339, e["at"].(string)); err != nil {
				t.Errorf("event time %v", e["at"])
			}
			if types["approval.decided"] && types["receipt.issued"] && types["merge.decided"] && types["approval.requested"] {
				break collect
			}
		case <-timeout:
			break collect
		}
	}
	for _, typ := range []string{"mission.created", "mission.updated", "work_order.updated", "receipt.issued", "merge.decided", "approval.requested", "approval.decided"} {
		if !types[typ] {
			t.Errorf("no %s event over SSE (saw %v)", typ, types)
		}
	}

	// Without StripPrefix-style mounting, /v1 paths work too.
	direct := httptest.NewServer(Handler(f))
	defer direct.Close()
	(&client{t: t, base: direct.URL}).do("GET", "/v1/keys", nil, 200, nil)
	(&client{t: t, base: direct.URL}).do("GET", "/v1/nothing", nil, 404, nil)

	// Delete: refused while a mission is active, allowed otherwise.
	c.do("DELETE", "/v1/projects/"+pid, nil, 204, nil)
	c.do("GET", "/v1/projects/"+pid, nil, 404, nil)
}

func TestCloneKeepsTokenOutOfConfig(t *testing.T) {
	src := newTestRepo(t)
	remotes := t.TempDir()
	if err := os.MkdirAll(filepath.Join(remotes, "acme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := git(context.Background(), remotes, "clone", "-q", "--bare", src, filepath.Join(remotes, "acme", "app.git")); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(t.TempDir(), "ws")
	if _, err := cloneWorkspace(context.Background(), "file://"+remotes+"/acme/app.git", "file://"+remotes, "ghs_supersecret", ws, "factory/X-1-1", "main"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := os.ReadFile(filepath.Join(ws, ".git", "config"))
	if bytes.Contains(cfg, []byte("supersecret")) {
		t.Fatal("the token was written to .git/config")
	}
	if got := gitOut(t, ws, "rev-parse", "--abbrev-ref", "HEAD"); got != "factory/X-1-1" {
		t.Fatalf("branch %s", got)
	}
}
