// Package api provides REST handlers for GoFlow.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/agent"
)

// handleAgents handles /api/agents
func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		s.listAgents(w, r)
	case "POST":
		s.createAgentHandler(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// listAgents returns all agents, oldest first.
func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	agents := make([]*AgentInfo, 0, len(s.agents))
	for _, a := range s.agents {
		agents = append(agents, a.infoLocked())
	}
	s.mu.RUnlock()
	sort.Slice(agents, func(i, j int) bool {
		if !agents[i].CreatedAt.Equal(agents[j].CreatedAt) {
			return agents[i].CreatedAt.Before(agents[j].CreatedAt)
		}
		return agents[i].ID < agents[j].ID
	})

	agents = page(r, agents, func(a *AgentInfo) (string, string) { return a.ID, string(a.Status) })
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

// AgentInfo is a serializable agent representation.
type AgentInfo struct {
	ID            string      `json:"id"`
	Status        AgentStatus `json:"status"`
	MaxIterations int         `json:"max_iterations"`
	CreatedAt     time.Time   `json:"created_at"`
	LastRunAt     time.Time   `json:"last_run_at,omitzero"`
}

// infoLocked snapshots the agent; the caller holds s.mu.
func (m *ManagedAgent) infoLocked() *AgentInfo {
	return &AgentInfo{
		ID:            m.ID,
		Status:        m.Status,
		MaxIterations: m.MaxIterations,
		CreatedAt:     m.CreatedAt,
		LastRunAt:     m.LastRunAt,
	}
}

func (s *Server) agentInfo(m *ManagedAgent) *AgentInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return m.infoLocked()
}

// CreateAgentRequest is the request body for creating an agent.
type CreateAgentRequest struct {
	ID            string `json:"id"`
	MaxIterations int    `json:"max_iterations,omitempty"`
}

// createAgentHandler creates a new agent.
func (s *Server) createAgentHandler(w http.ResponseWriter, r *http.Request) {
	var req CreateAgentRequest
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.MaxIterations < 0 {
		writeError(w, http.StatusBadRequest, "max_iterations must be positive")
		return
	}
	if req.ID == "" {
		req.ID = generateID()
	}
	if strings.Contains(req.ID, "/") {
		writeError(w, http.StatusBadRequest, "agent id must not contain '/'")
		return
	}

	managed, created := s.createAgentIfAbsent(req.ID, req.MaxIterations)
	if !created {
		writeError(w, http.StatusConflict, "agent already exists")
		return
	}
	writeJSON(w, http.StatusCreated, s.agentInfo(managed))
}

// handleAgent handles /api/agents/:id/*
func (s *Server) handleAgent(w http.ResponseWriter, r *http.Request) {
	// Parse path: /api/agents/:id or /api/agents/:id/action
	path := strings.TrimPrefix(r.URL.Path, "/api/agents/")
	parts := strings.Split(path, "/")

	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusBadRequest, "agent ID required")
		return
	}

	agentID := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch action {
	case "":
		s.handleAgentInfo(w, r, agentID)
	case "run":
		s.handleAgentRun(w, r, agentID)
	case "stream":
		s.handleAgentStream(w, r, agentID)
	case "stop":
		s.handleAgentStop(w, r, agentID)
	case "reset":
		s.handleAgentReset(w, r, agentID)
	default:
		writeError(w, http.StatusNotFound, "unknown action")
	}
}

// handleAgentInfo returns (GET) or deletes (DELETE) an agent.
func (s *Server) handleAgentInfo(w http.ResponseWriter, r *http.Request, agentID string) {
	switch r.Method {
	case http.MethodGet:
		managed, ok := s.GetAgent(agentID)
		if !ok {
			writeError(w, http.StatusNotFound, "agent not found")
			return
		}
		writeJSON(w, http.StatusOK, s.agentInfo(managed))

	case http.MethodDelete:
		s.mu.Lock()
		managed, ok := s.agents[agentID]
		var cancel context.CancelFunc
		if ok {
			delete(s.agents, agentID)
			cancel = managed.cancel
			managed.cancel = nil
			managed.Status = AgentStopped
		}
		s.mu.Unlock()
		if !ok {
			writeError(w, http.StatusNotFound, "agent not found")
			return
		}
		if cancel != nil {
			cancel()
		}
		managed.Agent.Cancel()
		writeJSON(w, http.StatusOK, map[string]string{"deleted": agentID})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// RunRequest is the request body for running an agent.
type RunRequest struct {
	Task    string `json:"task"`
	Timeout int    `json:"timeout,omitempty"` // seconds
}

// RunResponse is the body of POST /api/agents/:id/run. Success is true for
// 200 responses. A failed run returns a non-2xx status (see runErrorStatus)
// with Success false, Error set, and any partial Output and Iterations.
type RunResponse struct {
	Output     string `json:"output"`
	Iterations int    `json:"iterations"`
	Success    bool   `json:"success"`
	Error      string `json:"error,omitempty"`
}

// runErrorStatus maps an agent run error to an HTTP status:
// 504 when the run timed out, 409 when it was stopped (POST /stop, DELETE)
// or the client went away, and 502 otherwise (LLM or tool failure, or the
// agent reached max_iterations without a final answer).
func runErrorStatus(err error) int {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout
	case errors.Is(err, context.Canceled):
		return http.StatusConflict
	default:
		return http.StatusBadGateway
	}
}

// prepareAgentRun decodes the run request, finds or auto-creates the agent
// and marks it running. It writes the error response and returns ok=false
// on failure. The caller must call the returned finish func.
func (s *Server) prepareAgentRun(w http.ResponseWriter, r *http.Request, agentID string) (managed *ManagedAgent, task string, ctx context.Context, finish func(), ok bool) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return nil, "", nil, nil, false
	}
	var req RunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return nil, "", nil, nil, false
	}
	if req.Task == "" {
		writeError(w, http.StatusBadRequest, "task is required")
		return nil, "", nil, nil, false
	}
	if req.Timeout < 0 {
		writeError(w, http.StatusBadRequest, "timeout must be positive")
		return nil, "", nil, nil, false
	}

	timeout := time.Duration(req.Timeout) * time.Second
	if timeout == 0 {
		s.settings.mu.RLock()
		timeout = s.settings.DefaultTimeout
		s.settings.mu.RUnlock()
	}

	// Unknown agents are auto-created on run/stream.
	managed, _ = s.createAgentIfAbsent(agentID, 0)

	runCtx, cancel := context.WithTimeout(r.Context(), timeout)
	s.mu.Lock()
	if managed.Status == AgentRunning {
		s.mu.Unlock()
		cancel()
		writeError(w, http.StatusConflict, "agent is already running")
		return nil, "", nil, nil, false
	}
	managed.Status = AgentRunning
	managed.LastRunAt = time.Now()
	managed.cancel = cancel
	managed.runSeq++
	seq := managed.runSeq
	s.mu.Unlock()

	finish = func() {
		cancel()
		s.mu.Lock()
		if managed.runSeq == seq {
			if managed.Status == AgentRunning {
				managed.Status = AgentIdle
			}
			managed.cancel = nil
		}
		s.mu.Unlock()
	}
	return managed, req.Task, runCtx, finish, true
}

// handleAgentRun runs a task on an agent and returns the final answer.
func (s *Server) handleAgentRun(w http.ResponseWriter, r *http.Request, agentID string) {
	managed, task, ctx, finish, ok := s.prepareAgentRun(w, r, agentID)
	if !ok {
		return
	}
	result, err := managed.Agent.Run(ctx, task)
	finish()

	response := RunResponse{Success: err == nil}
	if result != nil {
		response.Iterations = result.Iterations
		response.Output = result.Output
	}
	if err != nil {
		response.Error = err.Error()
		writeJSON(w, runErrorStatus(err), response)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleAgentStream runs a task and streams its events as Server-Sent Events.
// Each frame is "data: <json>" with a "type" of start, token, thought,
// tool_call, tool_result, step, done or error (see agent.RunEvent). The done
// frame adds "output" and "iterations"; the error frame adds "status" (the
// HTTP status /run would have used) and "iterations". The stream ends after
// done or error.
func (s *Server) handleAgentStream(w http.ResponseWriter, r *http.Request, agentID string) {
	managed, task, ctx, finish, ok := s.prepareAgentRun(w, r, agentID)
	if !ok {
		return
	}
	defer finish()

	sse := newSSEWriter(w)
	for ev := range managed.Agent.Stream(ctx, task) {
		switch ev.Type {
		case agent.EventDone:
			frame := map[string]any{
				"type":    ev.Type,
				"content": ev.Content,
				"output":  ev.Content,
				"time":    ev.Time,
			}
			if ev.Result != nil {
				frame["iterations"] = ev.Result.Iterations
			}
			sse.send(frame)
		case agent.EventError:
			frame := map[string]any{
				"type":   ev.Type,
				"error":  ev.Error,
				"status": runErrorStatus(ev.Err),
				"time":   ev.Time,
			}
			if ev.Result != nil {
				frame["iterations"] = ev.Result.Iterations
			}
			sse.send(frame)
		default:
			sse.send(ev)
		}
	}
}

// handleAgentStop cancels the agent's current run, if any.
func (s *Server) handleAgentStop(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	managed, ok := s.GetAgent(agentID)
	if !ok {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	s.mu.Lock()
	cancel := managed.cancel
	wasRunning := managed.Status == AgentRunning
	managed.Status = AgentStopped
	managed.cancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if managed.Agent.Cancel() {
		wasRunning = true
	}

	writeJSON(w, http.StatusOK, map[string]any{"status": "stopped", "was_running": wasRunning})
}

// handleAgentReset clears an agent's conversation memory.
func (s *Server) handleAgentReset(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	managed, ok := s.GetAgent(agentID)
	if !ok {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	s.mu.RLock()
	running := managed.Status == AgentRunning
	s.mu.RUnlock()
	if running {
		writeError(w, http.StatusConflict, "agent is running; stop it first")
		return
	}

	managed.Agent.Reset()

	s.mu.Lock()
	managed.Status = AgentIdle
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
}

// handleSettings handles /api/settings. PUT is a partial update: omitted
// fields keep their value. Both methods return the current settings.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.settings.snapshot())

	case http.MethodPut, http.MethodPatch:
		var update SettingsUpdate
		if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
		if update.MaxIterations != nil && *update.MaxIterations <= 0 {
			writeError(w, http.StatusBadRequest, "max_iterations must be greater than 0")
			return
		}
		if update.DefaultTimeout != nil && *update.DefaultTimeout <= 0 {
			writeError(w, http.StatusBadRequest, "default_timeout must be greater than 0")
			return
		}

		s.settings.mu.Lock()
		if update.MaxIterations != nil {
			s.settings.MaxIterations = *update.MaxIterations
		}
		if update.DefaultTimeout != nil {
			s.settings.DefaultTimeout = time.Duration(*update.DefaultTimeout)
		}
		if update.VerboseLogging != nil {
			s.settings.VerboseLogging = *update.VerboseLogging
		}
		if update.AllowedOrigins != nil {
			s.settings.AllowedOrigins = append([]string{}, (*update.AllowedOrigins)...)
		}
		s.settings.mu.Unlock()

		writeJSON(w, http.StatusOK, s.settings.snapshot())

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleChannels handles /api/channels
func (s *Server) handleChannels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		// Publish a message to a channel
		var req ChannelPayload
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Channel == "" {
			writeError(w, http.StatusBadRequest, "channel is required")
			return
		}
		s.hub.Broadcast(channelEvent(req))
		writeJSON(w, http.StatusOK, map[string]string{"status": "published"})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// generateID creates a unique ID.
func generateID() string {
	return nextID("agent")
}
