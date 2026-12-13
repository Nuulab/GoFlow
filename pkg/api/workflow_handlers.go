package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/workflow"
)

// WorkflowRecord represents a workflow run exposed via the API.
type WorkflowRecord struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Status       string         `json:"status"`
	CurrentState string         `json:"current_state"`
	CurrentStep  int            `json:"current_step"`
	States       []string       `json:"states"`
	StartedAt    time.Time      `json:"started_at"`
	CreatedAt    time.Time      `json:"created_at"`
	CompletedAt  *time.Time     `json:"completed_at,omitempty"`
	Input        map[string]any `json:"input"`
	Result       any            `json:"result,omitempty"`
	Error        string         `json:"error,omitempty"`
}

// workflowStates is the coarse lifecycle shown as WorkflowRecord.States.
var workflowStates = []string{"started", "running", "completed"}

// withEngineState returns a copy of rec updated from the engine's view of
// the run (live, finished or persisted).
func (s *Server) withEngineState(ctx context.Context, rec WorkflowRecord) WorkflowRecord {
	rec.States = append([]string(nil), rec.States...)
	if s.engine == nil {
		return rec
	}
	snap, err := s.engine.GetRun(rec.ID).Snapshot(ctx)
	if err != nil || snap == nil {
		return rec
	}
	rec.Status = string(snap.Status)
	rec.CurrentStep = snap.CurrentStep
	switch snap.Status {
	case workflow.StatusRunning:
		rec.CurrentState = "running"
	case workflow.StatusCompleted:
		rec.CurrentState = "completed"
	default:
		rec.CurrentState = string(snap.Status)
	}
	if !snap.CompletedAt.IsZero() {
		t := snap.CompletedAt
		rec.CompletedAt = &t
	}
	if len(snap.Errors) > 0 {
		rec.Error = snap.Errors[len(snap.Errors)-1]
	}
	return rec
}

func (s *Server) handleWorkflows(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	s.mu.RLock()
	recs := make([]WorkflowRecord, 0, len(s.wfOrder))
	for i := len(s.wfOrder) - 1; i >= 0; i-- {
		if wf := s.workflows[s.wfOrder[i]]; wf != nil {
			recs = append(recs, *wf)
		}
	}
	s.mu.RUnlock()

	for i := range recs {
		recs[i] = s.withEngineState(r.Context(), recs[i])
	}
	writeJSON(w, http.StatusOK, page(r, recs, func(a WorkflowRecord) (string, string) { return a.Name + " " + a.ID, a.Status }))
}

// workflowError maps engine errors to HTTP statuses.
func workflowError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, workflow.ErrRunNotFound), errors.Is(err, workflow.ErrStateNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, workflow.ErrRunNotActive),
		errors.Is(err, workflow.ErrRunAlreadyRunning),
		errors.Is(err, workflow.ErrRunFinished):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, workflow.ErrSignalBufferFull):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, workflow.ErrHookNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, workflow.ErrHookValidation):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) handleWorkflow(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/workflows/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusBadRequest, "workflow ID required")
		return
	}

	wfID := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	if action == "" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleWorkflowGet(w, r, wfID)
		return
	}
	if action == "stream" {
		s.handleWorkflowStream(w, r, wfID)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow engine not configured")
		return
	}

	switch action {
	case "start":
		s.handleWorkflowStart(w, r, wfID)

	case "pause":
		if err := s.engine.Pause(wfID); err != nil {
			workflowError(w, err)
			return
		}
		s.recordEvent(EventRecord{Type: "workflow.paused", JobID: wfID, JobType: s.workflowName(wfID)})
		writeJSON(w, http.StatusOK, map[string]string{"status": "paused", "id": wfID})

	case "resume":
		// The run outlives this request, so it must not use r.Context().
		if err := s.engine.Resume(context.Background(), wfID); err != nil {
			workflowError(w, err)
			return
		}
		s.mu.Lock()
		if wf, ok := s.workflows[wfID]; ok {
			wf.Error = ""
		}
		s.mu.Unlock()
		s.recordEvent(EventRecord{Type: "workflow.resumed", JobID: wfID, JobType: s.workflowName(wfID)})
		writeJSON(w, http.StatusOK, map[string]string{"status": "running", "id": wfID})

	case "signal":
		var req struct {
			Signal string `json:"signal"`
			Data   any    `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Signal == "" {
			writeError(w, http.StatusBadRequest, "signal name is required")
			return
		}
		if err := s.engine.SendSignalTo(r.Context(), wfID, req.Signal, req.Data); err != nil {
			workflowError(w, err)
			return
		}
		s.recordEvent(EventRecord{
			Type:    "workflow.signal",
			JobID:   wfID,
			JobType: s.workflowName(wfID),
			Data:    map[string]any{"signal": req.Signal, "data": req.Data},
		})
		writeJSON(w, http.StatusOK, map[string]string{"status": "signaled", "signal": req.Signal, "id": wfID})

	default:
		writeError(w, http.StatusNotFound, "unknown workflow action")
	}
}

// workflowName returns the workflow name of a run known to the server.
func (s *Server) workflowName(runID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if wf, ok := s.workflows[runID]; ok {
		return wf.Name
	}
	return ""
}

func (s *Server) handleWorkflowGet(w http.ResponseWriter, r *http.Request, runID string) {
	s.mu.RLock()
	wf, ok := s.workflows[runID]
	var rec WorkflowRecord
	if ok {
		rec = *wf
	}
	s.mu.RUnlock()

	if !ok {
		// Runs started outside the API (Go code, cron, resumed from
		// persistence) are still visible through the engine.
		if s.engine == nil || !s.engine.RunExists(r.Context(), runID) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		rec = WorkflowRecord{ID: runID, States: workflowStates}
		if snap, err := s.engine.GetRun(runID).Snapshot(r.Context()); err == nil && snap != nil {
			rec.Name = snap.WorkflowName
			rec.StartedAt = snap.StartedAt
			rec.CreatedAt = snap.StartedAt
			rec.Input = snap.Data
		}
	}
	writeJSON(w, http.StatusOK, s.withEngineState(r.Context(), rec))
}

func (s *Server) handleWorkflowStart(w http.ResponseWriter, r *http.Request, name string) {
	var req struct {
		Input json.RawMessage `json:"input"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// The engine owns (and mutates) the map it is given as run state, so the
	// record keeps its own copy.
	input, runInput := map[string]any{}, map[string]any{}
	if trimmed := strings.TrimSpace(string(req.Input)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(req.Input, &input); err != nil || input == nil {
			writeError(w, http.StatusBadRequest, "input must be a JSON object")
			return
		}
		_ = json.Unmarshal(req.Input, &runInput)
	}

	// The run outlives this request, so it must not use r.Context().
	handle, err := s.engine.StartRun(context.Background(), name, runInput)
	if err != nil {
		if strings.HasPrefix(err.Error(), "workflow not found") {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		workflowError(w, err)
		return
	}

	now := time.Now()
	s.metrics.WorkflowsStarted.Inc()
	go func() {
		snap, err := handle.Wait(context.Background())
		if err != nil || snap == nil {
			return
		}
		switch snap.Status {
		case workflow.StatusCompleted:
			s.metrics.WorkflowsCompleted.Inc()
		case workflow.StatusFailed:
			s.metrics.WorkflowsFailed.Inc()
		default:
			return
		}
		s.metrics.WorkflowDuration.ObserveDuration(now)
	}()
	rec := &WorkflowRecord{
		ID:           handle.ID,
		Name:         name,
		Status:       string(workflow.StatusRunning),
		CurrentState: "started",
		States:       workflowStates,
		StartedAt:    now,
		CreatedAt:    now,
		Input:        input,
	}

	s.mu.Lock()
	s.workflows[rec.ID] = rec
	s.wfOrder = append(s.wfOrder, rec.ID)
	if over := len(s.wfOrder) - maxJobRecords; over > 0 {
		for _, id := range s.wfOrder[:over] {
			delete(s.workflows, id)
		}
		s.wfOrder = append([]string(nil), s.wfOrder[over:]...)
	}
	out := *rec
	s.mu.Unlock()

	s.recordEvent(EventRecord{
		Type:    "workflow.started",
		JobID:   out.ID,
		JobType: out.Name,
		Data:    map[string]any{"workflow_id": out.ID, "name": out.Name},
	})

	writeJSON(w, http.StatusCreated, &out)
}

// handleWorkflowStream streams a run's step output as SSE: every chunk
// written with workflow.GetWritable (history first, then live), then
// "data: [DONE]" when the run ends. Unknown runs get 404 immediately.
func (s *Server) handleWorkflowStream(w http.ResponseWriter, r *http.Request, runID string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow engine not configured")
		return
	}

	run, err := s.engine.LookupRun(r.Context(), runID)
	if err != nil {
		workflowError(w, err)
		return
	}

	sse := newSSEWriter(w)
	for chunk := range run.ReadableContext(r.Context()) {
		sse.send(chunk)
	}
	if r.Context().Err() == nil {
		sse.done()
	}
}

// handleWorkflowWebhook serves /.well-known/workflow/v1/webhook/:token: the
// request (method, headers, query, body) resumes the run waiting on the
// token. Success is {"ok":true}; errors are JSON {"error"} (400 missing token
// or validation failure, 404 unknown token, 503 no engine).
func (s *Server) handleWorkflowWebhook(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow engine not configured")
		return
	}
	token := strings.Trim(strings.TrimPrefix(r.URL.Path, "/.well-known/workflow/v1/webhook/"), "/")
	if token == "" {
		writeError(w, http.StatusBadRequest, "missing webhook token")
		return
	}
	body, err := readBody(w, r)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	req := &workflow.WebhookRequest{
		Method:  r.Method,
		Headers: r.Header.Clone(),
		Query:   r.URL.Query(),
		Body:    body,
	}
	if err := s.engine.ResumeWebhook(token, req); err != nil {
		if errors.Is(err, workflow.ErrHookValidation) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleWorkflowHookResume resumes a hook with the raw JSON request body.
func (s *Server) handleWorkflowHookResume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "workflow engine not configured")
		return
	}
	token := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/workflows/hooks/"), "/")
	if token == "" || strings.Contains(token, "/") {
		writeError(w, http.StatusBadRequest, "hook token required")
		return
	}
	body, err := readBody(w, r)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	if err := s.engine.ResumeHookJSON(token, body); err != nil {
		workflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "resumed"})
}
