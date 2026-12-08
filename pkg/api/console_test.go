package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/api"
	"github.com/nuulab/goflow/pkg/console"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/workflow"
)

func consoleServer(t *testing.T, cfg console.Config) *httptest.Server {
	t.Helper()
	s := api.NewServer(api.Config{APIKey: "api-key", Console: console.New(cfg)})
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestConsoleSessionIsAnAPICredential(t *testing.T) {
	ts := consoleServer(t, console.Config{Mode: console.ModePassword, Password: "pw", Secret: []byte("0123456789abcdef0123456789abcdef")})
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}

	resp, err := c.Get(ts.URL + "/console/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("console page must not need the API key: %v %d", err, resp.StatusCode)
	}
	if resp, _ := c.Get(ts.URL + "/api/agents"); resp.StatusCode != 401 {
		t.Fatalf("API without credentials: %d", resp.StatusCode)
	}

	login := func(pw string) int {
		req, _ := http.NewRequest("POST", ts.URL+"/console/api/session", bytes.NewBufferString(`{"password":"`+pw+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", ts.URL)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	if code := login("wrong"); code < 400 {
		t.Fatalf("wrong password accepted: %d", code)
	}
	if code := login("pw"); code >= 300 {
		t.Fatalf("login failed: %d", code)
	}
	if resp, _ := c.Get(ts.URL + "/api/agents"); resp.StatusCode != 200 {
		t.Fatalf("console session should authorize the API: %d", resp.StatusCode)
	}

	forged := &http.Client{}
	req, _ := http.NewRequest("GET", ts.URL+"/api/agents", nil)
	req.AddCookie(&http.Cookie{Name: console.CookieName, Value: "forged.value"})
	if resp, _ := forged.Do(req); resp.StatusCode != 401 {
		t.Fatalf("forged session cookie accepted: %d", resp.StatusCode)
	}
}

func TestConsoleOffNeverOpensTheAPI(t *testing.T) {
	ts := consoleServer(t, console.Config{Mode: console.ModeOff})
	if resp, _ := http.Get(ts.URL + "/console/"); resp.StatusCode != 200 {
		t.Fatalf("console page in off mode: %d", resp.StatusCode)
	}
	if resp, _ := http.Get(ts.URL + "/api/agents"); resp.StatusCode != 401 {
		t.Fatalf("GOFLOW_CONSOLE_AUTH=off must not disable the API key: %d", resp.StatusCode)
	}
}

func TestSchedulesEndpoint(t *testing.T) {
	eng := workflow.NewEngine(nil)
	eng.Register(workflow.New("report").Step("s", func(context.Context, *workflow.State) (any, error) { return nil, nil }).Then().Build())
	cron := workflow.NewCron(eng)
	if err := cron.Add("nightly", "report", "0 2 * * *", nil); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(api.NewServer(api.Config{Cron: cron}).Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/schedules")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("schedules: %v %d", err, resp.StatusCode)
	}
	var body struct {
		Schedules []struct {
			Name, Spec, Workflow string
			NextRun              *time.Time `json:"next_run"`
		} `json:"schedules"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if len(body.Schedules) != 1 || body.Schedules[0].Spec != "0 2 * * *" || body.Schedules[0].Workflow != "report" || body.Schedules[0].NextRun == nil {
		t.Fatalf("schedules = %+v", body.Schedules)
	}
	none := httptest.NewServer(api.NewServer(api.Config{}).Handler())
	defer none.Close()
	if resp, _ := http.Get(none.URL + "/api/schedules"); resp.StatusCode != 404 {
		t.Fatalf("no cron: %d", resp.StatusCode)
	}
}

func TestQueueScheduledEndpoint(t *testing.T) {
	q := queue.NewMemoryQueue(queue.Config{})
	srv := api.NewServer(api.Config{Queue: q})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	later := time.Now().Add(time.Hour)
	for _, d := range []time.Duration{2 * time.Hour, time.Hour} {
		j, err := queue.NewJob("email", map[string]string{"to": "a"})
		if err != nil {
			t.Fatal(err)
		}
		if err := queue.EnqueueAt(context.Background(), q, j, time.Now().Add(d)); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := http.Get(ts.URL + "/api/queue/scheduled")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("scheduled: %v %d", err, resp.StatusCode)
	}
	var body struct {
		Jobs []struct {
			Type   string    `json:"type"`
			Status string    `json:"status"`
			RunAt  time.Time `json:"run_at"`
		} `json:"jobs"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if len(body.Jobs) != 2 || body.Jobs[0].Status != "scheduled" || body.Jobs[0].RunAt.After(body.Jobs[1].RunAt) ||
		body.Jobs[0].RunAt.Sub(later).Abs() > time.Minute {
		t.Fatalf("jobs = %+v", body.Jobs)
	}
}
