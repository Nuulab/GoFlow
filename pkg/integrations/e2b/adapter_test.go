package e2b

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nuulab/goflow/pkg/agent"
	"github.com/nuulab/goflow/pkg/tools"
)

type fakeE2B struct {
	mu     sync.Mutex
	files  map[string]string
	killed int
	ran    []map[string]any
}

func (f *fakeE2B) server(t *testing.T) *httptest.Server {
	f.files = map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("X-E2B-API-Key") != "key" {
			http.Error(w, "no key", 401)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/sandboxes":
			w.Write([]byte(`{"sandboxId":"sb1","template":"base"}`))
		case r.Method == "POST" && r.URL.Path == "/sandboxes/sb1/code/run":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.ran = append(f.ran, body)
			w.Write([]byte(`{"stdout":"ran ` + body["language"].(string) + `\n"}`))
		case r.Method == "POST" && r.URL.Path == "/sandboxes/sb1/files":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			f.files[body["path"]] = body["content"]
			w.Write([]byte(`{}`))
		case r.Method == "GET" && r.URL.Path == "/sandboxes/sb1/files":
			json.NewEncoder(w).Encode(map[string]string{"content": f.files[r.URL.Query().Get("path")]})
		case r.Method == "DELETE" && r.URL.Path == "/sandboxes/sb1":
			f.killed++
			w.Write([]byte(`{}`))
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.String(), 404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAsToolRegistersAndRuns(t *testing.T) {
	f := &fakeE2B{}
	srv := f.server(t)
	var tool *tools.Tool = NewToolWithClient(New("key").WithBaseURL(srv.URL), "base").AsTool()

	reg := tools.NewRegistry()
	if err := reg.Register(tool); err != nil {
		t.Fatal(err)
	}
	if tool.Name != "e2b_sandbox" || tool.Parameters.Properties["code"].Type != "string" {
		t.Fatalf("tool=%+v", tool)
	}
	out, err := reg.Execute(context.Background(), "e2b_sandbox", `{"code":"echo hi","language":"bash"}`)
	if err != nil || out != "ran bash\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if f.killed != 1 {
		t.Fatalf("sandbox not killed: %d", f.killed)
	}
	if tk := Toolkit("key", "base"); len(tk.Tools) != 1 || tk.Tools[0].Name != "e2b_sandbox" {
		t.Fatalf("toolkit=%+v", tk)
	}
}

func TestAsToolWorksInAgent(t *testing.T) {
	f := &fakeE2B{}
	srv := f.server(t)
	reg := tools.NewRegistry()
	reg.Register(NewToolWithClient(New("key").WithBaseURL(srv.URL), "").AsTool())
	llm := &oneShotLLM{responses: []string{
		`{"action":"e2b_sandbox","action_input":{"code":"print(1)","language":"python"}}`,
		`{"action":"final_answer","action_input":"done"}`,
	}}
	res, err := agent.New(llm, reg).Run(context.Background(), "run it")
	if err != nil || len(res.ToolCalls) != 1 || res.ToolCalls[0].Output != "ran python\n" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestSandboxToolkit(t *testing.T) {
	f := &fakeE2B{}
	srv := f.server(t)
	sb, err := New("key").WithBaseURL(srv.URL).CreateSandbox(context.Background(), CreateSandboxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tk := SandboxToolkit(sb)
	reg := tools.NewRegistry()
	if err := tk.RegisterTo(reg); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := reg.Execute(ctx, "e2b_write_file", `{"path":"/tmp/a b.txt","content":"hello"}`); err != nil {
		t.Fatal(err)
	}
	out, err := reg.Execute(ctx, "e2b_read_file", `{"path":"/tmp/a b.txt"}`)
	if err != nil || out != "hello" {
		t.Fatalf("read=%q err=%v", out, err)
	}
	out, err = reg.Execute(ctx, "e2b_run_code", `{"code":"1+1"}`)
	if err != nil || !strings.Contains(out, "ran python") {
		t.Fatalf("run=%q err=%v", out, err)
	}
	if _, err := reg.Execute(ctx, "e2b_install_package", `{"manager":"pip","package":"x; rm -rf /"}`); err == nil {
		t.Fatal("expected injection to be rejected")
	}
	if f.killed != 0 {
		t.Fatal("toolkit must not kill caller's sandbox")
	}
}
