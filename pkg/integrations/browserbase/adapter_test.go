package browserbase

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nuulab/goflow/pkg/tools"
)

type fakeBB struct {
	mu       sync.Mutex
	sessions int
	closed   int
	actions  []Action
}

func (f *fakeBB) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "POST" && r.URL.Path == "/sessions":
			f.sessions++
			w.Write([]byte(`{"id":"s1","status":"RUNNING"}`))
		case r.Method == "POST" && r.URL.Path == "/sessions/s1/actions":
			var a Action
			json.NewDecoder(r.Body).Decode(&a)
			f.actions = append(f.actions, a)
			switch a.Type {
			case "extract":
				json.NewEncoder(w).Encode(map[string]any{"success": true, "data": "page text for " + a.Selector})
			case "screenshot":
				json.NewEncoder(w).Encode(map[string]any{"success": true, "screenshot": []byte{1, 2, 3}})
			default:
				w.Write([]byte(`{"success":true}`))
			}
		case r.Method == "DELETE" && r.URL.Path == "/sessions/s1":
			f.closed++
			w.Write([]byte(`{}`))
		default:
			http.Error(w, "unexpected", 404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAsToolRegistersAndRuns(t *testing.T) {
	f := &fakeBB{}
	srv := f.server(t)
	tool := NewToolWithClient(New("k", "p").WithBaseURL(srv.URL)).AsTool()
	reg := tools.NewRegistry()
	if err := reg.Register(tool); err != nil {
		t.Fatal(err)
	}
	out, err := reg.Execute(context.Background(), "browserbase", `{"action":"extract","selector":"h1"}`)
	if err != nil || out != "page text for h1" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if f.sessions != 1 || f.closed != 1 {
		t.Fatalf("sessions=%d closed=%d", f.sessions, f.closed)
	}
	if tk := Toolkit("k", "p"); len(tk.Tools) != 1 || tk.Tools[0].Name != "browserbase" {
		t.Fatalf("toolkit=%+v", tk)
	}
}

func TestSessionToolkitKeepsOneSession(t *testing.T) {
	f := &fakeBB{}
	srv := f.server(t)
	sess, err := New("k", "p").WithBaseURL(srv.URL).CreateSession(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := SessionToolkit(sess).RegisterTo(reg); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	steps := []struct{ tool, in, want string }{
		{"browser_navigate", `{"url":"https://example.com"}`, "navigate to https://example.com completed"},
		{"browser_type", `{"selector":"#q","text":"go"}`, "type into #q completed"},
		{"browser_click", `{"selector":"button"}`, "click button completed"},
		{"browser_extract_text", `{}`, "page text for body"},
	}
	for _, s := range steps {
		out, err := reg.Execute(ctx, s.tool, s.in)
		if err != nil || out != s.want {
			t.Fatalf("%s: out=%q err=%v", s.tool, out, err)
		}
	}
	out, err := reg.Execute(ctx, "browser_screenshot", `{}`)
	if err != nil || !strings.Contains(out, `"bytes":3`) {
		t.Fatalf("screenshot=%q err=%v", out, err)
	}
	if f.sessions != 1 || f.closed != 0 {
		t.Fatalf("sessions=%d closed=%d", f.sessions, f.closed)
	}
	if len(f.actions) != 5 || f.actions[1].Value != "go" {
		t.Fatalf("actions=%+v", f.actions)
	}
}
