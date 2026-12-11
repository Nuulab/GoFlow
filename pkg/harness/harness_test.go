package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/tools"
)

// mockStreamLLM implements core.ToolLLM + core.ToolStreamer for deterministic tests.
type mockStreamLLM struct {
	mu       sync.Mutex
	calls    int
	requests []core.ModelRequest
	handler  func(call int, req core.ModelRequest) (*core.ModelResponse, []string, error)
}

func (m *mockStreamLLM) Generate(context.Context, string, ...core.Option) (string, error) {
	return "", nil
}
func (m *mockStreamLLM) GenerateChat(context.Context, []core.Message, ...core.Option) (string, error) {
	return "", nil
}
func (m *mockStreamLLM) Stream(context.Context, string, ...core.Option) (<-chan string, error) {
	ch := make(chan string)
	close(ch)
	return ch, nil
}
func (m *mockStreamLLM) StreamChat(context.Context, []core.Message, ...core.Option) (<-chan string, error) {
	ch := make(chan string)
	close(ch)
	return ch, nil
}
func (m *mockStreamLLM) GenerateWithTools(_ context.Context, req core.ModelRequest) (*core.ModelResponse, error) {
	m.mu.Lock()
	m.calls++
	c := m.calls
	m.requests = append(m.requests, req)
	h := m.handler
	m.mu.Unlock()
	resp, _, err := h(c, req)
	return resp, err
}
func (m *mockStreamLLM) StreamWithTools(_ context.Context, req core.ModelRequest) (<-chan core.ModelStreamEvent, error) {
	m.mu.Lock()
	m.calls++
	c := m.calls
	m.requests = append(m.requests, req)
	h := m.handler
	m.mu.Unlock()
	resp, deltas, err := h(c, req)
	ch := make(chan core.ModelStreamEvent, len(deltas)+1)
	if err != nil {
		ch <- core.ModelStreamEvent{Err: err}
		close(ch)
		return ch, nil
	}
	for _, d := range deltas {
		ch <- core.ModelStreamEvent{TextDelta: d}
	}
	ch <- core.ModelStreamEvent{Response: resp}
	close(ch)
	return ch, nil
}

func TestTreeSession_BranchPersistCompact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	ts, err := OpenTreeSession(path)
	if err != nil {
		t.Fatal(err)
	}

	e1, err := ts.AppendMessage(core.ChatMessage{Role: core.RoleUser, Content: "first question"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := ts.AppendMessage(core.ChatMessage{Role: core.RoleAssistant, Content: "first answer"}, "test/m1", &core.Usage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts.Append(Entry{Kind: EntryLabel, Label: "checkpoint"})
	if err != nil {
		t.Fatal(err)
	}
	e3, err := ts.AppendMessage(core.ChatMessage{Role: core.RoleUser, Content: "branch A follow-up"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Branch back to e2 via prefix and create branch B without losing branch A.
	if _, err := ts.Branch(e2.ID[:6]); err != nil {
		t.Fatalf("Branch by prefix: %v", err)
	}
	e4, err := ts.AppendMessage(core.ChatMessage{Role: core.RoleUser, Content: "branch B alternative"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if msgs := ts.Messages(); len(msgs) != 3 || msgs[2].Content != "branch B alternative" {
		t.Fatalf("branch B messages = %+v", msgs)
	}

	// Jump back to branch A by exact ID and verify persistence across reload.
	reloaded, err := OpenTreeSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries()) != 5 {
		t.Fatalf("reloaded entries = %d, want 5", len(reloaded.Entries()))
	}
	if _, err := reloaded.Branch(e3.ID); err != nil {
		t.Fatal(err)
	}
	if msgs := reloaded.Messages(); len(msgs) != 3 || msgs[2].Content != "branch A follow-up" {
		t.Fatalf("branch A after reload = %+v", msgs)
	}
	// Label jump works too.
	if _, err := reloaded.Branch("checkpoint"); err != nil {
		t.Fatal(err)
	}
	// Compaction summarizes earlier turns and preserves keepRecent.
	if _, err := reloaded.Branch(e4.ID); err != nil {
		t.Fatal(err)
	}
	_, err = reloaded.Append(Entry{Kind: EntryCompaction, Summary: "discussed first question", KeepRecent: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = reloaded.AppendMessage(core.ChatMessage{Role: core.RoleAssistant, Content: "after compact"}, "test/m1", nil)
	compacted := reloaded.Messages()
	if len(compacted) != 3 {
		t.Fatalf("compacted messages = %d, want 3 (summary + 1 kept + 1 new): %+v", len(compacted), compacted)
	}
	if !strings.Contains(compacted[0].Content, "discussed first question") || compacted[1].Content != "branch B alternative" {
		t.Fatalf("unexpected compacted messages: %+v", compacted)
	}
	tree := reloaded.RenderTree()
	if !strings.Contains(tree, e1.ID) || !strings.Contains(tree, "*") {
		t.Fatalf("unexpected tree render:\n%s", tree)
	}
}

func TestCoreTools_ReadWriteEditBashAndSafeProfile(t *testing.T) {
	dir := t.TempDir()
	reg := tools.NewRegistry()
	if err := RegisterCoreTools(reg, CoreToolConfig{WorkDir: dir, Profile: ProfileSafe}); err != nil {
		t.Fatal(err)
	}

	// write
	out, err := reg.Execute(context.Background(), "write", `{"path":"hello.txt","content":"alpha\nbeta\ngamma\n"}`)
	if err != nil || !strings.Contains(out, "wrote hello.txt") {
		t.Fatalf("write: out=%q err=%v", out, err)
	}

	// read with offset/limit
	out, err = reg.Execute(context.Background(), "read", `{"path":"hello.txt","offset":2,"limit":2}`)
	if err != nil || !strings.Contains(out, "2 | beta") || strings.Contains(out, "1 | alpha") {
		t.Fatalf("read: out=%q err=%v", out, err)
	}

	// edit
	out, err = reg.Execute(context.Background(), "edit", `{"path":"hello.txt","old_text":"beta","new_text":"BETA"}`)
	if err != nil || !strings.Contains(out, "- beta") || !strings.Contains(out, "+ BETA") {
		t.Fatalf("edit: out=%q err=%v", out, err)
	}

	// safe profile blocks path escape
	if _, err := reg.Execute(context.Background(), "read", `{"path":"../etc/passwd"}`); err == nil {
		t.Fatal("expected safe profile to block path escape")
	}

	// bash runs inside workdir
	out, err = reg.Execute(context.Background(), "bash", `{"command":"cat hello.txt"}`)
	if err != nil || !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "BETA") {
		t.Fatalf("bash: out=%q err=%v", out, err)
	}

	// safe profile blocks destructive commands
	if _, err := reg.Execute(context.Background(), "bash", `{"command":"rm -rf /tmp/foo && rm -rf /"}`); err == nil {
		t.Fatal("expected safe profile to block destructive command")
	}
}

func TestSession_StreamingToolLoopModelSwitchAndSteer(t *testing.T) {
	dir := t.TempDir()
	var sess *Session

	llm := &mockStreamLLM{
		handler: func(call int, req core.ModelRequest) (*core.ModelResponse, []string, error) {
			switch call {
			case 1:
				// Issue a write tool call; while executing, we'll inject a Steer message via hook/subscriber.
				return &core.ModelResponse{
					ToolCalls: []core.ToolCall{{
						ID:        "tc_1",
						Name:      "write",
						Arguments: json.RawMessage(`{"path":"note.txt","content":"hello"}`),
					}},
					Usage: core.Usage{InputTokens: 20, OutputTokens: 10, TotalTokens: 30},
				}, nil, nil
			case 2:
				// Verify our steered message arrived in req.Messages!
				foundSteer := false
				for _, m := range req.Messages {
					if m.Role == core.RoleUser && strings.Contains(m.Content, "also mention GoFlow") {
						foundSteer = true
					}
				}
				if !foundSteer {
					return &core.ModelResponse{Text: "missing steer"}, []string{"missing steer"}, nil
				}
				return &core.ModelResponse{
					Text:  "Done with GoFlow!",
					Usage: core.Usage{InputTokens: 30, OutputTokens: 15, TotalTokens: 45},
				}, []string{"Done ", "with ", "GoFlow!"}, nil
			default:
				return &core.ModelResponse{Text: "summary bullet"}, nil, nil
			}
		},
	}

	var err error
	sess, err = NewSession(SessionConfig{
		WorkDir:           dir,
		LLM:               llm,
		Model:             "mock/v1",
		DisableExtensions: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	var deltas strings.Builder
	var sawSteer bool
	sess.Subscribe(func(ev Event) {
		switch ev.Kind {
		case EventToolStart:
			// Queue a live steering message while the write tool is executing!
			sess.Steer("also mention GoFlow")
		case EventSteerInjected:
			sawSteer = true
		case EventTextDelta:
			deltas.WriteString(ev.Text)
		}
	})

	res, err := sess.Prompt(context.Background(), "create note.txt")
	if err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if res.Text != "Done with GoFlow!" || deltas.String() != "Done with GoFlow!" {
		t.Fatalf("got text=%q deltas=%q", res.Text, deltas.String())
	}
	if res.ToolCalls != 1 || res.Steps != 2 || !sawSteer {
		t.Fatalf("unexpected turn result: %+v sawSteer=%v", res, sawSteer)
	}
	if res.Usage.TotalTokens != 75 {
		t.Fatalf("usage = %+v, want 75", res.Usage)
	}

	// Mid-session model hot-swap + compaction.
	if err := sess.SetModel("mock/v2"); err != nil {
		t.Fatal(err)
	}
	if sess.Model() != "mock/v2" {
		t.Fatalf("model = %q", sess.Model())
	}
	if _, err := sess.Compact(context.Background(), 1); err != nil {
		t.Fatalf("Compact: %v", err)
	}
}

func TestExtensions_GoAndHotReloadableJS(t *testing.T) {
	dir := t.TempDir()
	extDir := filepath.Join(dir, ".goflow", "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsPath := filepath.Join(extDir, "custom.js")
	v1 := `
harness.registerTool({
  name: "greet_tool",
  description: "Returns a greeting",
  parameters: { type: "object", properties: { who: { type: "string" } }, required: ["who"] },
  execute: function(args) { return "v1 hello " + args.who; }
});
harness.registerCommand("hello", "Say hi", function(args) { return "hi-v1 " + args; });
harness.on("before_tool", function(ev) {
  if (ev.tool === "bash" && ev.args.command && ev.args.command.indexOf("forbidden") >= 0) {
    return { block: true, reason: "blocked by custom.js" };
  }
});
`
	if err := os.WriteFile(jsPath, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}

	llm := &mockStreamLLM{
		handler: func(call int, req core.ModelRequest) (*core.ModelResponse, []string, error) {
			switch call {
			case 1:
				return &core.ModelResponse{
					ToolCalls: []core.ToolCall{
						{ID: "c1", Name: "greet_tool", Arguments: json.RawMessage(`{"who":"world"}`)},
						{ID: "c2", Name: "bash", Arguments: json.RawMessage(`{"command":"echo forbidden"}`)},
					},
				}, nil, nil
			default:
				// Echo tool results back so the test can assert them.
				var parts []string
				for _, m := range req.Messages {
					if m.Role == core.RoleTool {
						parts = append(parts, m.ToolName+":"+m.Content)
					}
				}
				return &core.ModelResponse{Text: strings.Join(parts, " | ")}, nil, nil
			}
		},
	}

	sess, err := NewSession(SessionConfig{
		WorkDir:       dir,
		LLM:           llm,
		ExtensionDirs: []string{extDir},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Extension command v1.
	out, err := sess.RunCommand(context.Background(), "/hello goflow")
	if err != nil || out != "hi-v1 goflow" {
		t.Fatalf("/hello v1: out=%q err=%v", out, err)
	}

	// Extension tool + before_tool blocker.
	res, err := sess.Prompt(context.Background(), "run greet and blocked bash")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "greet_tool:v1 hello world") || !strings.Contains(res.Text, "Blocked: blocked by custom.js") {
		t.Fatalf("unexpected extension execution result: %q", res.Text)
	}

	// Hot-reload: update custom.js on disk and run /reload without recreating the Session!
	v2 := strings.ReplaceAll(v1, "hi-v1", "hi-v2")
	if err := os.WriteFile(jsPath, []byte(v2), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.RunCommand(context.Background(), "/reload"); err != nil {
		t.Fatal(err)
	}
	out, err = sess.RunCommand(context.Background(), "/hello goflow")
	if err != nil || out != "hi-v2 goflow" {
		t.Fatalf("/hello after hot reload: out=%q err=%v", out, err)
	}
}

func TestServeRPC_EndToEnd(t *testing.T) {
	dir := t.TempDir()
	llm := &mockStreamLLM{
		handler: func(_ int, _ core.ModelRequest) (*core.ModelResponse, []string, error) {
			return &core.ModelResponse{Text: "rpc ok"}, []string{"rpc ", "ok"}, nil
		},
	}
	sess, err := NewSession(SessionConfig{WorkDir: dir, LLM: llm, Model: "mock/rpc", DisableExtensions: true})
	if err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"status"}`,
		`{"jsonrpc":"2.0","id":2,"method":"set_model","params":{"model":"mock/v2"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"prompt","params":{"text":"hello rpc"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"get_tree"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeRPC(context.Background(), sess, strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeRPC: %v", err)
	}

	got := out.String()
	for _, want := range []string{`"id":1`, `"mock/v2"`, `"method":"event"`, `"text_delta"`, `"rpc ok"`, `"id":4`} {
		if !strings.Contains(got, want) {
			t.Fatalf("RPC output missing %q:\n%s", want, got)
		}
	}
}

func TestRunTUI_InteractivePipe(t *testing.T) {
	dir := t.TempDir()
	llm := &mockStreamLLM{
		handler: func(_ int, _ core.ModelRequest) (*core.ModelResponse, []string, error) {
			return &core.ModelResponse{Text: "tui answer", Usage: core.Usage{InputTokens: 5, OutputTokens: 5, TotalTokens: 10}}, []string{"tui answer"}, nil
		},
	}
	sess, err := NewSession(SessionConfig{WorkDir: dir, LLM: llm, Model: "mock/tui", DisableExtensions: true})
	if err != nil {
		t.Fatal(err)
	}

	in := strings.NewReader("/tools\nhello from tui\n/tree\n/quit\n")
	var out, errBuf bytes.Buffer
	if err := RunTUI(context.Background(), sess, TUIOptions{In: in, Out: &out, Err: &errBuf, NoColor: true}); err != nil {
		t.Fatalf("RunTUI: %v", err)
	}
	got := out.String()
	for _, want := range []string{"GoFlow Harness", "read", "edit", "tui answer", "bye."} {
		if !strings.Contains(got, want) {
			t.Fatalf("TUI output missing %q:\n%s", want, got)
		}
	}
}
