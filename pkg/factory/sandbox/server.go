package sandbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The driver daemon's wire protocol (JSON over HTTP on a Unix socket):
//
//	GET    /v1/capabilities
//	POST   /v1/sandboxes                  Spec            → Sandbox
//	GET    /v1/sandboxes?label=k=v        (repeatable)    → []Sandbox
//	GET    /v1/sandboxes/{id}                             → Sandbox
//	DELETE /v1/sandboxes/{id}
//	POST   /v1/sandboxes/{id}/verify      Spec
//	POST   /v1/sandboxes/{id}/start       startRequest    → {"pid"}
//	POST   /v1/sandboxes/{id}/exec        execRequest     → NDJSON execFrame stream
//	PUT    /v1/sandboxes/{id}/files?path=&mode=  raw bytes
//	GET    /v1/sandboxes/{id}/files?path=        → raw bytes
//	GET    /v1/sandboxes/{id}/logs?follow=&tail=&since=&timestamps= → raw stream
//	POST   /v1/reap                       ReapOptions     → {"reaped"}
//
// Errors are {"error", "code", "reasons"} with code refused (403), mismatch
// (409), exists (409), not_found (404), unsupported (501), invalid (400) or
// internal (500).

type startRequest struct {
	Cmd     []string          `json:"cmd"`
	Env     map[string]string `json:"env,omitempty"`
	WorkDir string            `json:"workDir,omitempty"`
}

type execRequest struct {
	Cmd            []string          `json:"cmd"`
	Env            map[string]string `json:"env,omitempty"`
	WorkDir        string            `json:"workDir,omitempty"`
	Stdin          []byte            `json:"stdin,omitempty"`
	HasStdin       bool              `json:"hasStdin,omitempty"`
	TimeoutMs      int64             `json:"timeoutMs,omitempty"`
	MaxOutputBytes int               `json:"maxOutputBytes,omitempty"`
}

// execFrame is one line of an exec response: output, or the final result.
type execFrame struct {
	Stream string      `json:"stream,omitempty"` // "stdout" or "stderr"
	Data   string      `json:"data,omitempty"`   // base64
	Result *ExecResult `json:"result,omitempty"` // last frame
	Error  *errorBody  `json:"error,omitempty"`  // last frame, on failure
}

type errorBody struct {
	Error   string   `json:"error"`
	Code    string   `json:"code"`
	Reasons []string `json:"reasons,omitempty"`
	ID      string   `json:"id,omitempty"`
}

// ServerConfig configures a driver daemon.
type ServerConfig struct {
	// Socket is the Unix socket path to listen on (required). Its directory
	// must exist; a stale socket file is replaced, anything else is an error.
	Socket string
	// Provider does the work (normally a DockerProvider).
	Provider Provider
	// SocketMode is the socket's permission bits (0660 when zero). Never
	// world-accessible: any "other" bit is refused.
	SocketMode fs.FileMode
	// SocketGID, when > 0, is the socket's group (the runner's group).
	// Zero leaves the group unchanged (gid 0 is never wanted here).
	SocketGID int
	// AllowedUIDs, when set, admits only peers whose socket credentials name
	// one of these uids (Linux SO_PEERCRED). On platforms without peer
	// credentials a non-empty list makes NewServer fail closed.
	AllowedUIDs []int
	// Logger receives one line per refusal and failure (the driver's audit
	// journal). Nil: slog.Default().
	Logger *slog.Logger
	// MaxRequestBytes bounds JSON request bodies (room for MaxFileSize of
	// base64 stdin when zero).
	MaxRequestBytes int64
}

// Server is the sandbox driver daemon: it serves a Provider on a Unix socket
// only, so a runner can use sandboxes without access to the Docker socket.
type Server struct {
	cfg  ServerConfig
	log  *slog.Logger
	mux  *http.ServeMux
	mu   sync.Mutex
	ln   net.Listener
	http *http.Server
}

// NewServer validates cfg and returns a server (not yet listening).
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.Socket == "" {
		return nil, errors.New("sandbox server: socket path is required")
	}
	if cfg.Provider == nil {
		return nil, errors.New("sandbox server: provider is required")
	}
	if cfg.SocketMode == 0 {
		cfg.SocketMode = 0o660
	}
	if cfg.SocketMode&0o007 != 0 {
		return nil, fmt.Errorf("sandbox server: socket mode %o is accessible to other users", cfg.SocketMode)
	}
	if len(cfg.AllowedUIDs) > 0 && !peerCredSupported {
		return nil, errors.New("sandbox server: peer credential checks are not supported on this platform")
	}
	if cfg.MaxRequestBytes <= 0 {
		cfg.MaxRequestBytes = MaxFileSize*3/2 + 1<<20 // base64 stdin
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	s := &Server{cfg: cfg, log: log.With("component", "goflow-sandboxd")}
	s.routes()
	return s, nil
}

// Handler returns the HTTP handler (for tests or a custom listener).
func (s *Server) Handler() http.Handler { return s.mux }

// Listen binds the Unix socket with the configured mode and group.
func (s *Server) Listen() error {
	if err := removeStaleSocket(s.cfg.Socket); err != nil {
		return err
	}
	ln, err := net.Listen("unix", s.cfg.Socket)
	if err != nil {
		return fmt.Errorf("sandbox server: listen: %w", err)
	}
	if err := os.Chmod(s.cfg.Socket, s.cfg.SocketMode); err != nil {
		ln.Close()
		return fmt.Errorf("sandbox server: chmod socket: %w", err)
	}
	if s.cfg.SocketGID > 0 {
		if err := os.Chown(s.cfg.Socket, -1, s.cfg.SocketGID); err != nil {
			ln.Close()
			return fmt.Errorf("sandbox server: chown socket: %w", err)
		}
	}
	if len(s.cfg.AllowedUIDs) > 0 {
		ln = &peerCheckListener{Listener: ln, allowed: s.cfg.AllowedUIDs, log: s.log}
	}
	s.mu.Lock()
	s.ln = ln
	s.http = &http.Server{Handler: s.mux, ReadHeaderTimeout: 10 * time.Second}
	s.mu.Unlock()
	return nil
}

// Serve serves on the bound socket until ctx is done or Close is called.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	srv, ln := s.http, s.ln
	s.mu.Unlock()
	if srv == nil {
		return errors.New("sandbox server: Listen first")
	}
	stop := context.AfterFunc(ctx, func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	})
	defer stop()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// ListenAndServe binds the socket and serves until ctx is done.
func (s *Server) ListenAndServe(ctx context.Context) error {
	if err := s.Listen(); err != nil {
		return err
	}
	defer os.Remove(s.cfg.Socket)
	return s.Serve(ctx)
}

// Close stops the server immediately.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.http != nil {
		return s.http.Close()
	}
	return nil
}

func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode().Type() != fs.ModeSocket {
		return fmt.Errorf("sandbox server: %s exists and is not a socket", path)
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return fmt.Errorf("sandbox server: %s is in use by another server", path)
	}
	return os.Remove(path)
}

func (s *Server) routes() {
	m := http.NewServeMux()
	m.HandleFunc("GET /v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.cfg.Provider.Capabilities())
	})
	m.HandleFunc("POST /v1/sandboxes", s.handleCreate)
	m.HandleFunc("GET /v1/sandboxes", s.handleList)
	m.HandleFunc("GET /v1/sandboxes/{id}", func(w http.ResponseWriter, r *http.Request) {
		sb, err := s.cfg.Provider.Inspect(r.Context(), r.PathValue("id"))
		s.reply(w, r, sb, err)
	})
	m.HandleFunc("DELETE /v1/sandboxes/{id}", func(w http.ResponseWriter, r *http.Request) {
		err := s.cfg.Provider.Destroy(r.Context(), r.PathValue("id"))
		s.reply(w, r, map[string]bool{"ok": true}, err)
	})
	m.HandleFunc("POST /v1/sandboxes/{id}/verify", s.handleVerify)
	m.HandleFunc("POST /v1/sandboxes/{id}/start", s.handleStart)
	m.HandleFunc("POST /v1/sandboxes/{id}/exec", s.handleExec)
	m.HandleFunc("PUT /v1/sandboxes/{id}/files", s.handleWriteFile)
	m.HandleFunc("GET /v1/sandboxes/{id}/files", s.handleReadFile)
	m.HandleFunc("GET /v1/sandboxes/{id}/logs", s.handleLogs)
	m.HandleFunc("POST /v1/reap", s.handleReap)
	s.mux = m
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.cfg.MaxRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		s.fail(w, r, refused("request: "+err.Error()))
		return false
	}
	return true
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		s.fail(w, r, refused("request: "+err.Error()))
		return
	}
	spec, err := DecodeSpec(body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sb, err := s.cfg.Provider.Create(r.Context(), spec)
	if err == nil {
		s.log.Info("sandbox.created", "sandbox", spec.Sandbox, "key", spec.Key, "image", spec.Image)
	}
	s.reply(w, r, sb, err)
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		s.fail(w, r, refused("request: "+err.Error()))
		return
	}
	spec, err := DecodeSpec(body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	err = s.cfg.Provider.Verify(r.Context(), r.PathValue("id"), spec)
	s.reply(w, r, map[string]bool{"ok": true}, err)
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	labels := map[string]string{}
	for _, l := range r.URL.Query()["label"] {
		k, v, ok := strings.Cut(l, "=")
		if !ok || k == "" {
			s.fail(w, r, refused("label filter "+strconv.Quote(l)+": want key=value"))
			return
		}
		labels[k] = v
	}
	list, err := s.cfg.Provider.List(r.Context(), labels)
	if list == nil {
		list = []*Sandbox{}
	}
	s.reply(w, r, list, err)
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	var req startRequest
	if !s.decode(w, r, &req) {
		return
	}
	pid, err := s.cfg.Provider.Start(r.Context(), r.PathValue("id"), req.Cmd, StartOptions{Env: req.Env, WorkDir: req.WorkDir})
	s.reply(w, r, map[string]string{"pid": pid}, err)
}

// frameWriter turns writes into NDJSON frames, flushing each one.
type frameWriter struct {
	mu     *sync.Mutex
	enc    *json.Encoder
	flush  func()
	stream string
}

func (f *frameWriter) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enc.Encode(execFrame{Stream: f.stream, Data: base64.StdEncoding.EncodeToString(p)}); err != nil {
		return 0, err
	}
	f.flush()
	return len(p), nil
}

func (s *Server) handleExec(w http.ResponseWriter, r *http.Request) {
	var req execRequest
	if !s.decode(w, r, &req) {
		return
	}
	opts := ExecOptions{Env: req.Env, WorkDir: req.WorkDir, Timeout: time.Duration(req.TimeoutMs) * time.Millisecond,
		MaxOutputBytes: req.MaxOutputBytes}
	if req.HasStdin {
		opts.Stdin = strings.NewReader(string(req.Stdin))
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	flush := func() {
		if fl != nil {
			fl.Flush()
		}
	}
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	opts.Stdout = &frameWriter{mu: &mu, enc: enc, flush: flush, stream: "stdout"}
	opts.Stderr = &frameWriter{mu: &mu, enc: enc, flush: flush, stream: "stderr"}
	res, err := s.cfg.Provider.Exec(r.Context(), r.PathValue("id"), req.Cmd, opts)
	mu.Lock()
	defer mu.Unlock()
	if err != nil {
		s.logErr(r, err)
		_ = enc.Encode(execFrame{Error: toErrorBody(err)})
		return
	}
	final := *res
	final.Stdout, final.Stderr = nil, nil // already streamed
	_ = enc.Encode(execFrame{Result: &final})
	flush()
}

func (s *Server) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	mode := fs.FileMode(0o644)
	if m := r.URL.Query().Get("mode"); m != "" {
		v, err := strconv.ParseUint(m, 8, 32)
		if err != nil || v > 0o777 {
			s.fail(w, r, refused("mode "+strconv.Quote(m)+": want octal permission bits"))
			return
		}
		mode = fs.FileMode(v)
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxFileSize))
	if err != nil {
		s.fail(w, r, refused("file: "+err.Error()))
		return
	}
	err = s.cfg.Provider.WriteFile(r.Context(), r.PathValue("id"), p, data, mode)
	s.reply(w, r, map[string]bool{"ok": true}, err)
}

func (s *Server) handleReadFile(w http.ResponseWriter, r *http.Request) {
	data, err := s.cfg.Provider.ReadFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	opts := LogOptions{Follow: q.Get("follow") == "1", Timestamps: q.Get("timestamps") == "1"}
	if t := q.Get("tail"); t != "" {
		opts.Tail, _ = strconv.Atoi(t)
	}
	if t := q.Get("since"); t != "" {
		if n, err := strconv.ParseInt(t, 10, 64); err == nil {
			opts.Since = time.Unix(n, 0)
		}
	}
	rc, err := s.cfg.Provider.Logs(r.Context(), r.PathValue("id"), opts)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := rc.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Server) handleReap(w http.ResponseWriter, r *http.Request) {
	var opts ReapOptions
	if !s.decode(w, r, &opts) {
		return
	}
	reaped, err := s.cfg.Provider.Reap(r.Context(), opts)
	if reaped == nil {
		reaped = []string{}
	}
	if len(reaped) > 0 {
		s.log.Info("sandbox.reaped", "sandboxes", reaped)
	}
	s.reply(w, r, map[string][]string{"reaped": reaped}, err)
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) logErr(r *http.Request, err error) {
	b := toErrorBody(err)
	switch b.Code {
	case "refused":
		s.log.Warn("sandbox.refused", "method", r.Method, "path", r.URL.Path, "reasons", b.Reasons)
	case "mismatch":
		s.log.Error("sandbox.verify_failed", "method", r.Method, "path", r.URL.Path, "error", b.Error)
	case "not_found":
	default:
		s.log.Error("sandbox.error", "method", r.Method, "path", r.URL.Path, "error", b.Error)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.logErr(r, err)
	b := toErrorBody(err)
	writeJSON(w, statusFor(b.Code), b)
}

func toErrorBody(err error) *errorBody {
	b := &errorBody{Error: err.Error(), Code: "internal"}
	var re *RefusedError
	var me *MismatchError
	switch {
	case errors.As(err, &re):
		b.Code, b.Reasons = "refused", re.Reasons
	case errors.As(err, &me):
		b.Code, b.Reasons, b.ID = "mismatch", me.Diffs, me.ID
	case errors.Is(err, ErrNotFound), errors.Is(err, fs.ErrNotExist):
		b.Code = "not_found"
	case errors.Is(err, ErrExists):
		b.Code = "exists"
	case errors.Is(err, ErrUnsupported):
		b.Code = "unsupported"
	}
	return b
}

func statusFor(code string) int {
	switch code {
	case "refused":
		return http.StatusForbidden
	case "mismatch", "exists":
		return http.StatusConflict
	case "not_found":
		return http.StatusNotFound
	case "unsupported":
		return http.StatusNotImplemented
	case "invalid":
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// peerCheckListener drops connections from peers whose uid is not allowed.
type peerCheckListener struct {
	net.Listener
	allowed []int
	log     *slog.Logger
}

func (l *peerCheckListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(c)
		if err == nil && containsInt(l.allowed, uid) {
			return c, nil
		}
		l.log.Warn("sandbox.peer_refused", "uid", uid, "error", err)
		c.Close()
	}
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
