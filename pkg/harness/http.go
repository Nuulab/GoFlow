package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
)

// HandlerPrefix is the canonical mount prefix for the Harness HTTP/SSE API.
const HandlerPrefix = "/api/harness"

// ManagerConfig configures an HTTP-facing Harness session Manager.
//
// Security defaults:
//   - DefaultProfile defaults to ProfileSafe so remote HTTP callers cannot
//     escape the workspace or execute destructive shell commands unless the
//     operator explicitly sets DefaultProfile = ProfileYOLO.
//   - AllowedRootDir defaults to DefaultWorkDir (or cwd) and confines every
//     session's work_dir to that directory tree unless AllowArbitraryWorkDir
//     is explicitly set to true.
type ManagerConfig struct {
	DefaultWorkDir        string
	AllowedRootDir        string
	AllowArbitraryWorkDir bool
	AllowYOLOOverride     bool
	DefaultModel          string
	DefaultProfile        Profile
	SessionsDir           string
	ExtensionDirs         []string
	DisableExtensions     bool
	Gateway               *gateway.Gateway
	LLM                   core.LLM
	MaxTurns              int
}

// CreateSessionRequest describes a new Harness session created over HTTP.
type CreateSessionRequest struct {
	WorkDir           string   `json:"work_dir,omitempty"`
	Model             string   `json:"model,omitempty"`
	Profile           Profile  `json:"profile,omitempty"`
	SessionPath       string   `json:"session_path,omitempty"`
	SystemPrompt      string   `json:"system_prompt,omitempty"`
	ExtensionDirs     []string `json:"extension_dirs,omitempty"`
	DisableExtensions bool     `json:"disable_extensions,omitempty"`
	MaxTurns          int      `json:"max_turns,omitempty"`
}

// Manager owns active Harness sessions served over HTTP + SSE.
type Manager struct {
	cfg      ManagerConfig
	mu       sync.RWMutex
	sessions map[string]*Session
}

// NewManager creates a concurrency-safe Manager for HTTP/SSE Harness sessions.
func NewManager(cfg ManagerConfig) *Manager {
	if strings.TrimSpace(cfg.DefaultWorkDir) == "" {
		if wd, err := os.Getwd(); err == nil {
			cfg.DefaultWorkDir = wd
		} else {
			cfg.DefaultWorkDir = "."
		}
	}
	if abs, err := filepath.Abs(cfg.DefaultWorkDir); err == nil {
		cfg.DefaultWorkDir = abs
	}
	if strings.TrimSpace(cfg.AllowedRootDir) == "" {
		cfg.AllowedRootDir = cfg.DefaultWorkDir
	}
	if abs, err := filepath.Abs(cfg.AllowedRootDir); err == nil {
		cfg.AllowedRootDir = abs
	}
	if cfg.DefaultProfile == "" {
		cfg.DefaultProfile = ProfileSafe
	}
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = 25
	}
	return &Manager{
		cfg:      cfg,
		sessions: make(map[string]*Session),
	}
}

func (m *Manager) resolveWorkDir(requested string) (string, error) {
	dir := strings.TrimSpace(requested)
	if dir == "" {
		dir = m.cfg.DefaultWorkDir
	} else if !filepath.IsAbs(dir) {
		dir = filepath.Join(m.cfg.DefaultWorkDir, dir)
	}
	abs, err := filepath.Abs(filepath.Clean(dir))
	if err != nil {
		return "", fmt.Errorf("invalid work_dir: %w", err)
	}
	if !m.cfg.AllowArbitraryWorkDir {
		root := filepath.Clean(m.cfg.AllowedRootDir)
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return "", fmt.Errorf("work_dir %q escapes allowed root %q", requested, root)
		}
	}
	return abs, nil
}

// Create starts and registers a new Harness session.
func (m *Manager) Create(req CreateSessionRequest) (*Session, error) {
	workDir, err := m.resolveWorkDir(req.WorkDir)
	if err != nil {
		return nil, err
	}

	profile := req.Profile
	if profile == "" {
		profile = m.cfg.DefaultProfile
	}
	if profile == ProfileYOLO && m.cfg.DefaultProfile != ProfileYOLO && !m.cfg.AllowYOLOOverride {
		return nil, errors.New("profile=yolo is disabled on this harness manager")
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = m.cfg.DefaultModel
	}

	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = m.cfg.MaxTurns
	}

	sessionPath := strings.TrimSpace(req.SessionPath)
	if sessionPath != "" && !m.cfg.AllowArbitraryWorkDir {
		if !filepath.IsAbs(sessionPath) {
			sessionPath = filepath.Join(workDir, sessionPath)
		}
		absSess, err := filepath.Abs(filepath.Clean(sessionPath))
		if err != nil {
			return nil, fmt.Errorf("invalid session_path: %w", err)
		}
		root := filepath.Clean(m.cfg.AllowedRootDir)
		rel, err := filepath.Rel(root, absSess)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return nil, fmt.Errorf("session_path %q escapes allowed root", req.SessionPath)
		}
		sessionPath = absSess
	} else if sessionPath == "" && m.cfg.SessionsDir != "" {
		if err := os.MkdirAll(m.cfg.SessionsDir, 0o755); err == nil {
			sessionPath = filepath.Join(m.cfg.SessionsDir, fmt.Sprintf("harness-%d.jsonl", time.Now().UnixNano()))
		}
	}

	extDirs := append([]string(nil), m.cfg.ExtensionDirs...)
	for _, d := range req.ExtensionDirs {
		resolved, err := m.resolveWorkDir(d)
		if err != nil {
			return nil, fmt.Errorf("extension_dir: %w", err)
		}
		extDirs = append(extDirs, resolved)
	}

	var directLLM core.ToolLLM
	if m.cfg.LLM != nil {
		if tl, ok := m.cfg.LLM.(core.ToolLLM); ok {
			directLLM = tl
		} else {
			directLLM = plainLLMAdapter{LLM: m.cfg.LLM}
		}
	}

	sess, err := NewSession(SessionConfig{
		WorkDir:           workDir,
		SessionPath:       sessionPath,
		Model:             model,
		Gateway:           m.cfg.Gateway,
		LLM:               directLLM,
		Profile:           profile,
		SystemPrompt:      req.SystemPrompt,
		MaxTurns:          maxTurns,
		ExtensionDirs:     extDirs,
		DisableExtensions: m.cfg.DisableExtensions || req.DisableExtensions,
	})
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.sessions[sess.Tree().ID()] = sess
	m.mu.Unlock()
	return sess, nil
}

// Get returns the active session by ID.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

// List returns status snapshots for all managed sessions sorted by session ID.
func (m *Manager) List() []SessionStatus {
	m.mu.RLock()
	out := make([]SessionStatus, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s.Status())
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out
}

// Delete aborts any running turn and removes a session from the manager.
func (m *Manager) Delete(id string) bool {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if ok {
		s.Abort()
	}
	return ok
}

// CloseAll aborts and removes every active session.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.sessions = make(map[string]*Session)
	m.mu.Unlock()
	for _, s := range sessions {
		s.Abort()
	}
}

// Handler serves the Harness REST + SSE API.
//
// Mount it at /api/harness with or without http.StripPrefix:
//
//	GET    /sessions                       list active sessions
//	POST   /sessions                       create a new session
//	GET    /sessions/{id}                  session status
//	DELETE /sessions/{id}                  abort & delete session
//	POST   /sessions/{id}/prompt           run a prompt turn
//	POST   /sessions/{id}/steer            inject steering text mid-turn
//	POST   /sessions/{id}/abort            abort active turn
//	POST   /sessions/{id}/model            hot-swap model mid-session
//	GET    /sessions/{id}/tree             get tree entries + ASCII view
//	POST   /sessions/{id}/branch           branch to entry_id
//	POST   /sessions/{id}/label            label entry_id
//	POST   /sessions/{id}/compact          compact context into summary node
//	POST   /sessions/{id}/reload           hot-reload extensions
//	POST   /sessions/{id}/command          run a slash command
//	GET    /sessions/{id}/tools            list registered tools
//	GET    /sessions/{id}/extensions       list loaded extensions + commands
//	GET    /sessions/{id}/events           SSE stream of live harness.Event frames
func Handler(m *Manager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasPrefix(path, HandlerPrefix) {
			path = strings.TrimPrefix(path, HandlerPrefix)
		}
		path = "/" + strings.Trim(path, "/")

		if path == "/sessions" {
			switch r.Method {
			case http.MethodGet:
				writeHTTPJSON(w, http.StatusOK, map[string]any{"sessions": m.List()})
			case http.MethodPost:
				var req CreateSessionRequest
				if err := decodeHTTPJSON(w, r, &req, true); err != nil {
					writeHTTPError(w, http.StatusBadRequest, err.Error())
					return
				}
				sess, err := m.Create(req)
				if err != nil {
					writeHTTPError(w, http.StatusBadRequest, err.Error())
					return
				}
				writeHTTPJSON(w, http.StatusCreated, sess.Status())
			default:
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
			return
		}

		if !strings.HasPrefix(path, "/sessions/") {
			writeHTTPError(w, http.StatusNotFound, "not found")
			return
		}

		rest := strings.TrimPrefix(path, "/sessions/")
		parts := strings.Split(rest, "/")
		id := parts[0]
		if id == "" {
			writeHTTPError(w, http.StatusNotFound, "session id required")
			return
		}
		sess, ok := m.Get(id)
		if !ok {
			writeHTTPError(w, http.StatusNotFound, fmt.Sprintf("session %q not found", id))
			return
		}

		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				writeHTTPJSON(w, http.StatusOK, sess.Status())
			case http.MethodDelete:
				m.Delete(id)
				writeHTTPJSON(w, http.StatusOK, map[string]any{"deleted": true, "session_id": id})
			default:
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
			return
		}

		if len(parts) != 2 {
			writeHTTPError(w, http.StatusNotFound, "not found")
			return
		}
		action := parts[1]

		switch action {
		case "prompt":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				Text string `json:"text"`
			}
			if err := decodeHTTPJSON(w, r, &body, false); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			res, err := sess.Prompt(r.Context(), body.Text)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					writeHTTPJSON(w, http.StatusOK, res)
					return
				}
				writeHTTPError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeHTTPJSON(w, http.StatusOK, res)

		case "steer":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				Text string `json:"text"`
			}
			if err := decodeHTTPJSON(w, r, &body, false); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			sess.Steer(body.Text)
			writeHTTPJSON(w, http.StatusOK, map[string]any{"queued": true})

		case "abort":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{"aborted": sess.Abort()})

		case "model":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				Model string `json:"model"`
			}
			if err := decodeHTTPJSON(w, r, &body, false); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := sess.SetModel(body.Model); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{"model": sess.Model()})

		case "tree":
			if r.Method != http.MethodGet {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{
				"session_id": sess.Tree().ID(),
				"leaf_id":    sess.Tree().LeafID(),
				"entries":    sess.Tree().Entries(),
				"rendered":   sess.Tree().RenderTree(),
			})

		case "branch":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				Target  string `json:"target"`
				EntryID string `json:"entry_id"`
			}
			if err := decodeHTTPJSON(w, r, &body, false); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			target := strings.TrimSpace(body.Target)
			if target == "" {
				target = strings.TrimSpace(body.EntryID)
			}
			entry, err := sess.Branch(target)
			if err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{"leaf_id": sess.Tree().LeafID(), "entry": entry})

		case "label":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				Name  string `json:"name"`
				Label string `json:"label"`
			}
			if err := decodeHTTPJSON(w, r, &body, false); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			name := strings.TrimSpace(body.Name)
			if name == "" {
				name = strings.TrimSpace(body.Label)
			}
			entry, err := sess.Label(name)
			if err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeHTTPJSON(w, http.StatusOK, entry)

		case "compact":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				KeepRecent int `json:"keep_recent"`
			}
			if err := decodeHTTPJSON(w, r, &body, true); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			entry, err := sess.Compact(r.Context(), body.KeepRecent)
			if err != nil {
				writeHTTPError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeHTTPJSON(w, http.StatusOK, entry)

		case "reload":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			infos, err := sess.ReloadExtensions()
			res := map[string]any{"extensions": infos}
			if err != nil {
				res["error"] = err.Error()
			}
			writeHTTPJSON(w, http.StatusOK, res)

		case "command":
			if r.Method != http.MethodPost {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var body struct {
				Line string `json:"line"`
			}
			if err := decodeHTTPJSON(w, r, &body, false); err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			out, err := sess.RunCommand(r.Context(), body.Line)
			if err != nil {
				writeHTTPError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{"output": out})

		case "tools":
			if r.Method != http.MethodGet {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{"tools": sess.toolSchemas()})

		case "extensions":
			if r.Method != http.MethodGet {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			writeHTTPJSON(w, http.StatusOK, map[string]any{
				"extensions": sess.Extensions().Info(),
			})

		case "events":
			if r.Method != http.MethodGet {
				writeHTTPError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			serveHarnessSSE(w, r, sess)

		default:
			writeHTTPError(w, http.StatusNotFound, "not found")
		}
	})
}

func serveHarnessSSE(w http.ResponseWriter, r *http.Request, sess *Session) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	ch := make(chan Event, 128)
	unsub := sess.Subscribe(func(ev Event) {
		select {
		case ch <- ev:
		default:
		}
	})
	defer unsub()

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		case <-keepalive.C:
			fmt.Fprint(w, ": ping\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func decodeHTTPJSON(w http.ResponseWriter, r *http.Request, dst any, optional bool) error {
	if r.Body == nil {
		if optional {
			return nil
		}
		return errors.New("request body required")
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		if optional {
			return nil
		}
		return errors.New("request body required")
	}
	return json.Unmarshal(raw, dst)
}

func writeHTTPJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeHTTPError(w http.ResponseWriter, status int, msg string) {
	writeHTTPJSON(w, status, map[string]string{"error": msg})
}

// plainLLMAdapter adapts a core.LLM that does not implement core.ToolLLM
// (such as a simple text-only or stub LLM) into a core.ToolLLM.
type plainLLMAdapter struct {
	core.LLM
}

func (a plainLLMAdapter) GenerateWithTools(ctx context.Context, req core.ModelRequest) (*core.ModelResponse, error) {
	msgs := make([]core.Message, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, core.Message{Role: core.RoleSystem, Content: req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, core.Message{Role: m.Role, Content: m.Content})
	}
	text, err := a.LLM.GenerateChat(ctx, msgs)
	if err != nil {
		return nil, err
	}
	return &core.ModelResponse{Text: text, FinishReason: "stop"}, nil
}
