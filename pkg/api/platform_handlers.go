package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/tools"
)

type aiOutputRequest struct {
	Kind    string         `json:"kind,omitempty"`
	Name    string         `json:"name,omitempty"`
	Schema  map[string]any `json:"schema,omitempty"`
	Choices []string       `json:"choices,omitempty"`
	Strict  bool           `json:"strict,omitempty"`
}

type gatewayRoutingRequest struct {
	Order             []string `json:"order,omitempty"`
	Only              []string `json:"only,omitempty"`
	Sort              string   `json:"sort,omitempty"`
	Fallbacks         []string `json:"fallbacks,omitempty"`
	AllowBYOKFallback bool     `json:"allow_byok_fallback,omitempty"`
}

type aiGenerateAPIRequest struct {
	Reasoning    string                 `json:"reasoning_effort,omitempty"`
	Thinking     *int                   `json:"thinking_budget,omitempty"`
	Cache        string                 `json:"prompt_cache,omitempty"`
	Model        string                 `json:"model,omitempty"`
	System       string                 `json:"system,omitempty"`
	Instructions string                 `json:"instructions,omitempty"`
	Prompt       string                 `json:"prompt,omitempty"`
	Messages     []core.ChatMessage     `json:"messages,omitempty"`
	ToolNames    []string               `json:"tools,omitempty"`
	ToolChoice   *core.ToolChoice       `json:"tool_choice,omitempty"`
	Output       *aiOutputRequest       `json:"output,omitempty"`
	MaxSteps     int                    `json:"max_steps,omitempty"`
	Gateway      *gatewayRoutingRequest `json:"gateway,omitempty"`
	Routing      *gatewayRoutingRequest `json:"routing,omitempty"`
}

func (r *gatewayRoutingRequest) options() []gateway.RoutingOptions {
	if r == nil {
		return nil
	}
	return []gateway.RoutingOptions{{
		Order:             r.Order,
		Only:              r.Only,
		Sort:              gateway.SortStrategy(r.Sort),
		Fallbacks:         r.Fallbacks,
		AllowBYOKFallback: r.AllowBYOKFallback,
	}}
}

// resolveModel picks the model for an AI request. With a gateway, a model
// spec or routing options select a routed gateway model ("" and "default"
// mean the gateway default). Otherwise the server's LLM is used, then the
// gateway default. The returned label is the "provider/model" the gateway
// tries first, the requested spec, or "default" for the server LLM.
func (s *Server) resolveModel(modelSpec string, routingReq *gatewayRoutingRequest) (core.LLM, string, error) {
	useGateway := s.gateway != nil && (modelSpec != "" || routingReq != nil || s.llm == nil)
	if useGateway {
		label := modelSpec
		if provider, model, err := s.gateway.ResolveModel(modelSpec); err == nil {
			label = provider + "/" + model
		} else if label == "" {
			label = gateway.DefaultModelAlias
		}
		return s.gateway.Model(modelSpec, routingReq.options()...), label, nil
	}
	if s.llm != nil {
		label := modelSpec
		if label == "" {
			label = gateway.DefaultModelAlias
		}
		return s.llm, label, nil
	}
	return nil, "", fmt.Errorf("no LLM or AI Gateway configured")
}

func (req *aiGenerateAPIRequest) routing() *gatewayRoutingRequest {
	if req.Gateway != nil {
		return req.Gateway
	}
	return req.Routing
}

func (req *aiGenerateAPIRequest) validate() string {
	if req.Prompt == "" && len(req.Messages) == 0 {
		return "prompt or messages is required"
	}
	if req.MaxSteps < 0 {
		return "max_steps must not be negative"
	}
	return ""
}

func (s *Server) resolveToolRegistry(names []string) *tools.Registry {
	if s.registry == nil || len(names) == 0 {
		return nil
	}
	reg := tools.NewRegistry()
	for _, name := range names {
		if t, ok := s.registry.Get(name); ok {
			_ = reg.Register(t)
		}
	}
	if len(reg.List()) == 0 {
		return nil
	}
	return reg
}

func buildOutputSpec(req *aiOutputRequest) *ai.OutputSpec {
	if req == nil {
		return nil
	}
	kind := ai.OutputKind(strings.ToLower(strings.TrimSpace(req.Kind)))
	if kind == "" {
		if len(req.Choices) > 0 {
			kind = ai.OutputChoice
		} else if len(req.Schema) > 0 {
			kind = ai.OutputObject
		} else {
			kind = ai.OutputJSON
		}
	}
	switch kind {
	case ai.OutputText:
		return ai.Output.Text()
	case ai.OutputChoice:
		return ai.ChoiceOutput(req.Choices...)
	case ai.OutputJSON:
		if len(req.Schema) == 0 {
			return ai.Output.JSON()
		}
	}
	name := req.Name
	if name == "" {
		name = "output"
	}
	return &ai.OutputSpec{
		Kind:    kind,
		Name:    name,
		Schema:  req.Schema,
		Choices: req.Choices,
		Strict:  req.Strict,
	}
}

func (s *Server) handleAIGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req aiGenerateAPIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if msg := req.validate(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	model, label, err := s.resolveModel(req.Model, req.routing())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	res, err := ai.GenerateText(r.Context(), s.textRequest(r, &req, model))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, aiResultBody(res, label))
}

func (s *Server) textRequest(r *http.Request, req *aiGenerateAPIRequest, model core.LLM) ai.GenerateTextRequest {
	return ai.GenerateTextRequest{Guardrails: s.guardrails,
		OnStepFinish: func(step ai.StepResult) { charge(r, step.Usage) },
		StopWhen:     budgetStop(r, req),
		Options: []core.Option{func(o *core.CallOptions) {
			o.ReasoningEffort = req.Reasoning
			o.ThinkingBudget = req.Thinking
			o.PromptCache = req.Cache
		}},
		Model:        model,
		System:       req.System,
		Instructions: req.Instructions,
		Prompt:       req.Prompt,
		Messages:     req.Messages,
		Tools:        s.resolveToolRegistry(req.ToolNames),
		ToolChoice:   req.ToolChoice,
		Output:       buildOutputSpec(req.Output),
		MaxSteps:     req.MaxSteps,
	}
}

// aiResultBody is the JSON body of /api/ai/generate and the "result" SSE
// frame of /api/ai/stream.
func aiResultBody(res *ai.GenerateTextResult, model string) map[string]any {
	var parsedOutput any = res.Output
	if parsedOutput == nil && len(res.RawJSON) > 0 {
		var tmp any
		if json.Unmarshal(res.RawJSON, &tmp) == nil {
			parsedOutput = tmp
		}
	}
	return map[string]any{
		"text":              res.Text,
		"output":            parsedOutput,
		"raw_json":          res.RawJSON,
		"steps":             res.Steps,
		"tool_calls":        res.ToolCalls,
		"tool_results":      res.ToolResults,
		"usage":             res.Usage,
		"finish_reason":     res.FinishReason,
		"stopped_by":        res.StoppedBy,
		"pending_approvals": res.PendingApprovals,
		"model":             model,
	}
}

// streamPartFrame is the SSE form of an ai.StreamPart: every part type
// (text-delta, object-delta, tool-call, tool-result, tool-approval-request,
// step-finish, finish, error) with its error as a string.
type streamPartFrame struct {
	ai.StreamPart
	ErrorMessage string `json:"error,omitempty"`
}

func (s *Server) handleAIStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req aiGenerateAPIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if msg := req.validate(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	model, label, err := s.resolveModel(req.Model, req.routing())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	streamRes, err := ai.StreamText(r.Context(), s.textRequest(r, &req, model))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer streamRes.Close()

	sse := newSSEWriter(w)
	sawError := false
	for part := range streamRes.FullStream {
		frame := streamPartFrame{StreamPart: part}
		if part.Error != nil {
			frame.ErrorMessage = part.Error.Error()
			sawError = true
		}
		sse.send(frame)
	}
	final, err := streamRes.Wait()
	switch {
	case err != nil:
		if !sawError {
			sse.send(map[string]any{"type": "error", "error": err.Error()})
		}
	case final != nil:
		body := aiResultBody(final, label)
		body["type"] = "result"
		sse.send(body)
	}
	sse.done()
}

func (s *Server) handleAIEmbed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Model      string                 `json:"model,omitempty"`
		Dimensions int                    `json:"dimensions,omitempty"`
		Value      string                 `json:"value,omitempty"`
		Values     []string               `json:"values,omitempty"`
		Gateway    *gatewayRoutingRequest `json:"gateway,omitempty"`
		Routing    *gatewayRoutingRequest `json:"routing,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Dimensions < 0 {
		writeError(w, 400, "invalid dimensions")
		return
	}
	if len(req.Values) == 0 && req.Value == "" {
		writeError(w, http.StatusBadRequest, "value or values is required")
		return
	}
	routing := req.Gateway
	if routing == nil {
		routing = req.Routing
	}

	var embedder core.Embedder
	if s.gateway != nil {
		if em := s.gateway.EmbeddingModel(req.Model, routing.options()...); len(em.Candidates()) > 0 {
			embedder = em
		}
	}
	if embedder == nil {
		if e, ok := s.llm.(core.Embedder); ok && e != nil {
			embedder = e
		}
	}
	if embedder == nil {
		writeError(w, http.StatusNotImplemented, "no embedding model available: configure an AI Gateway provider with embeddings or an LLM that implements embeddings")
		return
	}

	if len(req.Values) > 0 {
		res, err := ai.EmbedMany(r.Context(), ai.EmbedManyRequest{Dimensions: req.Dimensions, Model: embedder, Values: req.Values})
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		charge(r, res.Usage)
		writeJSON(w, http.StatusOK, res)
		return
	}

	res, err := ai.Embed(r.Context(), ai.EmbedRequest{Dimensions: req.Dimensions, Model: embedder, Value: req.Value})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	charge(r, res.Usage)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGatewayStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.gateway == nil {
		writeJSON(w, http.StatusOK, map[string]gateway.ProviderStats{})
		return
	}
	writeJSON(w, http.StatusOK, s.gateway.Stats())
}

func (s *Server) handleGatewayProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.gateway == nil {
		writeJSON(w, http.StatusOK, []gateway.ProviderSummary{})
		return
	}
	writeJSON(w, http.StatusOK, s.gateway.Providers())
}

func (s *Server) handleGatewayGenerate(w http.ResponseWriter, r *http.Request) {
	if s.gateway == nil {
		writeError(w, http.StatusServiceUnavailable, "AI Gateway not configured")
		return
	}
	s.handleAIGenerate(w, r)
}

func (s *Server) handleWorkspaceRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.workspace == nil {
		writeError(w, http.StatusServiceUnavailable, "workspace agent runtime not configured")
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
		Principal string `json:"principal,omitempty"`
		Message   string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Message == "" {
		writeError(w, http.StatusBadRequest, "message is required")
		return
	}
	if req.SessionID == "" {
		req.SessionID = nextID("sess")
	}
	turn, err := s.workspace.RunTurn(r.Context(), req.SessionID, req.Principal, req.Message)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id": req.SessionID,
		"turn":       turn,
	})
}

func (s *Server) handleWorkspaceSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.workspace == nil {
		writeJSON(w, http.StatusOK, map[string]any{"sessions": []string{}})
		return
	}
	ids, err := s.workspace.ListSessions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if ids == nil {
		ids = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": ids})
}

func (s *Server) handleWorkspaceSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.workspace == nil {
		writeError(w, http.StatusServiceUnavailable, "workspace agent runtime not configured")
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/workspace/sessions/"), "/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session ID required")
		return
	}
	sess, err := s.workspace.LoadSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleWorkspaceSkills(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.workspace == nil {
		writeJSON(w, http.StatusOK, map[string]string{})
		return
	}
	writeJSON(w, http.StatusOK, s.workspace.Skills())
}

func (s *Server) handleWorkspaceMemory(w http.ResponseWriter, r *http.Request) {
	if s.workspace == nil {
		writeError(w, http.StatusServiceUnavailable, "workspace agent runtime not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		slot := r.URL.Query().Get("slot")
		if slot == "" {
			slot = "default"
		}
		principal := r.URL.Query().Get("principal")
		query := r.URL.Query().Get("q")
		if query == "" {
			query = r.URL.Query().Get("query") // alias used by the goflow MCP tools
		}
		entries, err := s.workspace.RecallMemory(r.Context(), slot, principal, query)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, entries)
	case http.MethodPost:
		var req struct {
			Slot      string `json:"slot"`
			Principal string `json:"principal,omitempty"`
			Key       string `json:"key"`
			Value     string `json:"value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Key == "" {
			writeError(w, http.StatusBadRequest, "key is required")
			return
		}
		if req.Slot == "" {
			req.Slot = "default"
		}
		if err := s.workspace.SaveMemory(r.Context(), req.Slot, req.Principal, req.Key, req.Value); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "saved", "key": req.Key})
	case http.MethodDelete:
		slot := r.URL.Query().Get("slot")
		if slot == "" {
			slot = "default"
		}
		principal := r.URL.Query().Get("principal")
		key := r.URL.Query().Get("key")
		if key == "" {
			writeError(w, http.StatusBadRequest, "key query parameter is required")
			return
		}
		if err := s.workspace.RemoveMemory(r.Context(), slot, principal, key); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "removed", "key": key})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
