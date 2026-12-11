package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

// RPCRequest is a newline-delimited JSON-RPC 2.0 request read by ServeRPC.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is a standard JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCResponse is a newline-delimited JSON-RPC 2.0 response written by ServeRPC.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCNotification is a server-pushed JSON-RPC 2.0 notification (used for streaming Events).
type RPCNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// ServeRPC runs a headless JSON-RPC 2.0 server over newline-delimited JSON (e.g. stdin/stdout).
// Streaming harness events are pushed as notifications with method "event".
// Prompt requests execute concurrently so callers can send "steer", "abort", or "status"
// while a turn is in flight.
func ServeRPC(ctx context.Context, s *Session, r io.Reader, w io.Writer) error {
	var writeMu sync.Mutex
	writeJSON := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		raw = append(raw, '\n')
		writeMu.Lock()
		_, _ = w.Write(raw)
		writeMu.Unlock()
	}

	replyOK := func(id json.RawMessage, result any) {
		if len(id) == 0 {
			return
		}
		writeJSON(RPCResponse{JSONRPC: "2.0", ID: id, Result: result})
	}
	replyErr := func(id json.RawMessage, code int, msg string) {
		writeJSON(RPCResponse{JSONRPC: "2.0", ID: id, Error: &RPCError{Code: code, Message: msg}})
	}

	unsub := s.Subscribe(func(ev Event) {
		writeJSON(RPCNotification{JSONRPC: "2.0", Method: "event", Params: ev})
	})
	defer unsub()

	var wg sync.WaitGroup
	defer wg.Wait()

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	for sc.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req RPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			replyErr(nil, -32700, "parse error: "+err.Error())
			continue
		}

		switch req.Method {
		case "prompt":
			var p struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				replyErr(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			wg.Add(1)
			go func(id json.RawMessage, text string) {
				defer wg.Done()
				res, err := s.Prompt(ctx, text)
				if err != nil {
					replyErr(id, -32000, err.Error())
					return
				}
				replyOK(id, res)
			}(req.ID, p.Text)

		case "steer":
			var p struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				replyErr(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			s.Steer(p.Text)
			replyOK(req.ID, map[string]any{"queued": true})

		case "abort":
			aborted := s.Abort()
			replyOK(req.ID, map[string]any{"aborted": aborted})

		case "command":
			var p struct {
				Line string `json:"line"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				replyErr(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			out, err := s.RunCommand(ctx, p.Line)
			if err != nil {
				replyErr(req.ID, -32000, err.Error())
				continue
			}
			replyOK(req.ID, map[string]any{"output": out})

		case "set_model":
			var p struct {
				Model string `json:"model"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				replyErr(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			if err := s.SetModel(p.Model); err != nil {
				replyErr(req.ID, -32000, err.Error())
				continue
			}
			replyOK(req.ID, map[string]any{"model": s.Model()})

		case "get_tree":
			replyOK(req.ID, map[string]any{
				"session_id": s.Tree().ID(),
				"leaf_id":    s.Tree().LeafID(),
				"entries":    s.Tree().Entries(),
				"rendered":   s.Tree().RenderTree(),
			})

		case "branch":
			var p struct {
				Target string `json:"target"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				replyErr(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			entry, err := s.Branch(p.Target)
			if err != nil {
				replyErr(req.ID, -32000, err.Error())
				continue
			}
			replyOK(req.ID, map[string]any{"leaf_id": s.Tree().LeafID(), "entry": entry})

		case "label":
			var p struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				replyErr(req.ID, -32602, "invalid params: "+err.Error())
				continue
			}
			entry, err := s.Label(p.Name)
			if err != nil {
				replyErr(req.ID, -32000, err.Error())
				continue
			}
			replyOK(req.ID, entry)

		case "compact":
			var p struct {
				KeepRecent int `json:"keep_recent"`
			}
			if len(req.Params) > 0 {
				_ = json.Unmarshal(req.Params, &p)
			}
			entry, err := s.Compact(ctx, p.KeepRecent)
			if err != nil {
				replyErr(req.ID, -32000, err.Error())
				continue
			}
			replyOK(req.ID, entry)

		case "reload_extensions":
			infos, err := s.ReloadExtensions()
			res := map[string]any{"extensions": infos}
			if err != nil {
				res["error"] = err.Error()
			}
			replyOK(req.ID, res)

		case "list_tools":
			replyOK(req.ID, map[string]any{"tools": s.toolSchemas()})

		case "list_extensions":
			replyOK(req.ID, map[string]any{"extensions": s.Extensions().Info()})

		case "status":
			replyOK(req.ID, s.Status())

		default:
			replyErr(req.ID, -32601, fmt.Sprintf("method not found: %s", req.Method))
		}
	}
	return sc.Err()
}
