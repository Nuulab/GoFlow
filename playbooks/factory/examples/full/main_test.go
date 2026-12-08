package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

// TestRunServesTheWholeFactory starts the program on a random port with the
// demo project and drives one t1 work order to merged over HTTP.
func TestRunServesTheWholeFactory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GOFLOW_SANDBOX_SOCKET", "")
	t.Setenv("GOFLOW_CONSOLE_AUTH", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	result := make(chan error, 1)
	o := options{Addr: "127.0.0.1:0", Dir: t.TempDir(), APIKey: "k", Demo: true}
	o.ready = func(base string, f *factory.Factory) {
		result <- drive(ctx, base)
		cancel()
	}
	var logs bytes.Buffer
	if err := run(ctx, o, &logs); err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	if err := <-result; err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
}

func drive(ctx context.Context, base string) error {
	call := func(method, path, body string, out any) (int, error) {
		req, _ := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if out != nil && resp.StatusCode < 300 {
			if err := json.Unmarshal(data, out); err != nil {
				return resp.StatusCode, fmt.Errorf("%s %s: %v: %s", method, path, err, data)
			}
		}
		return resp.StatusCode, nil
	}
	if code, _ := call("GET", "/api/factory/v1/projects", "", nil); code != 200 {
		return fmt.Errorf("projects: %d", code)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/api/factory/v1/projects", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("unauthenticated call: %v %v", resp, err)
	}
	var list struct{ Projects []factory.Project }
	if _, err := call("GET", "/api/factory/v1/projects", "", &list); err != nil || len(list.Projects) != 1 {
		return fmt.Errorf("demo project: %v %+v", err, list)
	}
	var wo factory.WorkOrder
	if _, err := call("POST", "/api/factory/v1/projects/"+list.Projects[0].ID+"/work-orders",
		`{"title":"Add a status page","acceptance_criteria":["The page shows the build status"],"risk_tier":"t1"}`, &wo); err != nil {
		return err
	}
	var started struct{ Mission factory.Mission }
	if _, err := call("POST", "/api/factory/v1/work-orders/"+wo.ID+"/start", "", &started); err != nil {
		return err
	}
	for {
		var m factory.Mission
		if _, err := call("GET", "/api/factory/v1/missions/"+started.Mission.ID, "", &m); err != nil {
			return err
		}
		switch m.Status {
		case factory.MissionMerged:
			var traces struct {
				Traces []json.RawMessage `json:"traces"`
			}
			if _, err := call("GET", "/api/traces?kind=mission", "", &traces); err != nil || len(traces.Traces) == 0 {
				return fmt.Errorf("no mission trace: %v", err)
			}
			if code, _ := call("GET", "/healthz", "", nil); code != 200 {
				return fmt.Errorf("healthz: %d", code)
			}
			return nil
		case factory.MissionBlocked, factory.MissionCancelled:
			return fmt.Errorf("mission %s: %s", m.Status, m.BlockedReason)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
