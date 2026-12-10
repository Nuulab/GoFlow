package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Handler serves the factory's REST API. Mount it at /api/factory, with or
// without http.StripPrefix: both "/api/factory/v1/..." and "/v1/..." paths
// are served. Every body is JSON; errors are {"error": "...", "code": "..."};
// times are RFC 3339; ids are strings.
//
//	GET    /v1/projects                       POST /v1/projects
//	GET    /v1/projects/{id}                  PATCH /v1/projects/{id}   DELETE /v1/projects/{id}
//	GET    /v1/projects/{id}/work-orders?status=&q=
//	POST   /v1/projects/{id}/work-orders
//	GET    /v1/work-orders/{id}               PATCH /v1/work-orders/{id}
//	POST   /v1/work-orders/{id}/start         → 201 {"mission": {...}}
//	GET    /v1/missions?project_id=&status=&work_order_id=
//	GET    /v1/missions/{id}
//	POST   /v1/missions/{id}/cancel           {"reason"?}
//	POST   /v1/missions/{id}/retry
//	GET    /v1/receipts/{id}
//	POST   /v1/receipts/verify                {"receipt": {...}, "head_sha"?} → {"valid", "reason"}
//	GET    /v1/keys                           → {"public_key", "key_id", ...}
//	GET    /v1/approvals?status=pending       GET /v1/approvals/{id}
//	POST   /v1/approvals/{id}/approve         {"comment", "decided_by"}
//	POST   /v1/approvals/{id}/reject          {"comment", "decided_by"}
//	GET    /v1/stats
//	GET    /v1/events?project_id=&mission_id= (server-sent events)
func Handler(f *Factory) http.Handler {
	mux := http.NewServeMux()
	h := &api{f: f}

	mux.HandleFunc("GET /v1/projects", h.listProjects)
	mux.HandleFunc("POST /v1/projects", h.createProject)
	mux.HandleFunc("GET /v1/projects/{id}", h.getProject)
	mux.HandleFunc("PATCH /v1/projects/{id}", h.updateProject)
	mux.HandleFunc("DELETE /v1/projects/{id}", h.deleteProject)
	mux.HandleFunc("GET /v1/projects/{id}/work-orders", h.listWorkOrders)
	mux.HandleFunc("POST /v1/projects/{id}/work-orders", h.createWorkOrder)

	mux.HandleFunc("GET /v1/work-orders/{id}", h.getWorkOrder)
	mux.HandleFunc("PATCH /v1/work-orders/{id}", h.updateWorkOrder)
	mux.HandleFunc("POST /v1/work-orders/{id}/start", h.startWorkOrder)

	mux.HandleFunc("GET /v1/missions", h.listMissions)
	mux.HandleFunc("GET /v1/missions/{id}", h.getMission)
	mux.HandleFunc("POST /v1/missions/{id}/cancel", h.cancelMission)
	mux.HandleFunc("POST /v1/missions/{id}/retry", h.retryMission)

	mux.HandleFunc("GET /v1/receipts/{id}", h.getReceipt)
	mux.HandleFunc("POST /v1/receipts/verify", h.verifyReceipt)
	mux.HandleFunc("GET /v1/keys", h.keys)

	mux.HandleFunc("GET /v1/approvals", h.listApprovals)
	mux.HandleFunc("GET /v1/approvals/{id}", h.getApproval)
	mux.HandleFunc("POST /v1/approvals/{id}/approve", h.approve)
	mux.HandleFunc("POST /v1/approvals/{id}/reject", h.reject)

	// Event-driven / Self-healing CI triggers
	mux.HandleFunc("GET /v1/projects/{id}/triggers", h.listTriggers)
	mux.HandleFunc("POST /v1/projects/{id}/triggers", h.createTrigger)
	mux.HandleFunc("DELETE /v1/triggers/{id}", h.deleteTrigger)
	mux.HandleFunc("POST /v1/projects/{id}/events/ingest", h.ingestEvent)

	// Release Factory
	mux.HandleFunc("GET /v1/projects/{id}/releases", h.listReleases)
	mux.HandleFunc("POST /v1/projects/{id}/releases", h.createRelease)
	mux.HandleFunc("GET /v1/releases/{id}", h.getRelease)
	mux.HandleFunc("POST /v1/releases/{id}/start", h.startRelease)
	mux.HandleFunc("POST /v1/releases/{id}/assemble", h.assembleRelease)
	mux.HandleFunc("POST /v1/releases/{id}/approve", h.approveRelease)
	mux.HandleFunc("POST /v1/releases/{id}/reject", h.rejectRelease)

	// Telemetry, Self-Improving Factory & Dark Comprehension Debt
	mux.HandleFunc("GET /v1/projects/{id}/telemetry", h.projectTelemetry)
	mux.HandleFunc("GET /v1/projects/{id}/optimizations", h.listOptimizations)
	mux.HandleFunc("POST /v1/projects/{id}/optimizations", h.proposeOptimizations)
	mux.HandleFunc("POST /v1/optimizations/{id}/apply", h.applyOptimization)
	mux.HandleFunc("POST /v1/optimizations/{id}/rollback", h.rollbackOptimization)
	mux.HandleFunc("GET /v1/projects/{id}/comprehension-debt", h.getComprehensionDebt)
	mux.HandleFunc("POST /v1/projects/{id}/comprehension-debt/acknowledge", h.ackComprehensionDebt)

	mux.HandleFunc("GET /v1/stats", h.stats)
	mux.HandleFunc("GET /v1/events", h.events)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not_found", "no route for "+r.Method+" "+r.URL.Path)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/factory"); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			r2 := r.Clone(r.Context())
			r2.URL.Path = rest
			r2.URL.RawPath = ""
			r = r2
		}
		mux.ServeHTTP(w, r)
	})
}

type api struct{ f *Factory }

const maxBody = 1 << 20

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

func writeFactoryErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrValidation):
		writeErr(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrForbidden):
		writeErr(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, ErrInvalidTransition):
		writeErr(w, http.StatusConflict, "invalid_transition", err.Error())
	case errors.Is(err, ErrConflict):
		code := "conflict"
		if i := strings.Index(err.Error(), ": "); i > 0 {
			// "conflict: receipt_stale: ..." → receipt_stale
			rest := err.Error()[i+2:]
			if j := strings.Index(rest, ":"); j > 0 && !strings.Contains(rest[:j], " ") {
				code = rest[:j]
			}
		}
		writeErr(w, http.StatusConflict, code, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// decode reads a JSON body into v. An empty body leaves v as is when
// optional is true.
func decode(w http.ResponseWriter, r *http.Request, v any, optional bool) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "reading the body: "+err.Error())
		return false
	}
	if len(body) > maxBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "invalid_request", "the body is larger than 1 MiB")
		return false
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		if optional {
			return true
		}
		writeErr(w, http.StatusBadRequest, "invalid_request", "a JSON body is required")
		return false
	}
	if err := json.Unmarshal(body, v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (h *api) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := h.f.ListProjects(r.Context())
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	if ps == nil {
		ps = []*Project{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": ps})
}

func (h *api) createProject(w http.ResponseWriter, r *http.Request) {
	var in ProjectInput
	if !decode(w, r, &in, false) {
		return
	}
	p, err := h.f.CreateProject(r.Context(), in)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (h *api) getProject(w http.ResponseWriter, r *http.Request) {
	p, err := h.f.GetProject(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *api) updateProject(w http.ResponseWriter, r *http.Request) {
	var patch ProjectPatch
	if !decode(w, r, &patch, false) {
		return
	}
	p, err := h.f.UpdateProject(r.Context(), r.PathValue("id"), patch)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *api) deleteProject(w http.ResponseWriter, r *http.Request) {
	if err := h.f.DeleteProject(r.Context(), r.PathValue("id")); err != nil {
		writeFactoryErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *api) listWorkOrders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	wos, err := h.f.ListWorkOrders(r.Context(), r.PathValue("id"), WorkOrderFilter{Status: q.Get("status"), Q: q.Get("q")})
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"work_orders": wos})
}

func (h *api) createWorkOrder(w http.ResponseWriter, r *http.Request) {
	var in WorkOrderInput
	if !decode(w, r, &in, false) {
		return
	}
	wo, err := h.f.CreateWorkOrder(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wo)
}

func (h *api) getWorkOrder(w http.ResponseWriter, r *http.Request) {
	wo, err := h.f.GetWorkOrder(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (h *api) updateWorkOrder(w http.ResponseWriter, r *http.Request) {
	var patch WorkOrderPatch
	if !decode(w, r, &patch, false) {
		return
	}
	wo, err := h.f.UpdateWorkOrder(r.Context(), r.PathValue("id"), patch)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wo)
}

func (h *api) startWorkOrder(w http.ResponseWriter, r *http.Request) {
	m, err := h.f.StartWorkOrder(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"mission": m})
}

func (h *api) listMissions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ms, err := h.f.ListMissions(r.Context(), MissionFilter{ProjectID: q.Get("project_id"), WorkOrderID: q.Get("work_order_id"), Status: q.Get("status")})
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"missions": ms})
}

func (h *api) getMission(w http.ResponseWriter, r *http.Request) {
	m, err := h.f.GetMission(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *api) cancelMission(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &body, true) {
		return
	}
	m, err := h.f.CancelMission(r.Context(), r.PathValue("id"), body.Reason)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *api) retryMission(w http.ResponseWriter, r *http.Request) {
	m, err := h.f.RetryMission(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *api) getReceipt(w http.ResponseWriter, r *http.Request) {
	rec, err := h.f.GetReceipt(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (h *api) verifyReceipt(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Receipt *Receipt `json:"receipt"`
		HeadSHA string   `json:"head_sha"`
	}
	if !decode(w, r, &body, false) {
		return
	}
	if body.Receipt == nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "receipt is required")
		return
	}
	writeJSON(w, http.StatusOK, h.f.VerifyReceipt(r.Context(), body.Receipt, body.HeadSHA))
}

func (h *api) keys(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.f.PublicKey())
}

func (h *api) listApprovals(w http.ResponseWriter, r *http.Request) {
	as, err := h.f.ListApprovals(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": as})
}

func (h *api) getApproval(w http.ResponseWriter, r *http.Request) {
	a, err := h.f.GetApproval(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (h *api) approve(w http.ResponseWriter, r *http.Request) { h.decideApproval(w, r, true) }
func (h *api) reject(w http.ResponseWriter, r *http.Request)  { h.decideApproval(w, r, false) }

func (h *api) decideApproval(w http.ResponseWriter, r *http.Request, approve bool) {
	var d ApprovalDecision
	if !decode(w, r, &d, false) {
		return
	}
	var a *Approval
	var err error
	if approve {
		a, err = h.f.ApproveApproval(r.Context(), r.PathValue("id"), d)
	} else {
		a, err = h.f.RejectApproval(r.Context(), r.PathValue("id"), d)
	}
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (h *api) stats(w http.ResponseWriter, r *http.Request) {
	st, err := h.f.Stats(r.Context())
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// events streams events as server-sent events. Each message is unnamed (so
// EventSource.onmessage receives every one), carries the event's sequence as
// its id, and its data is the event JSON {type, at, project_id,
// work_order_id, mission_id, data}. A comment line is sent every 15 seconds
// to keep the connection open.
func (h *api) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "internal", "streaming is not supported by this server")
		return
	}
	q := r.URL.Query()
	ch, cancel := h.f.Subscribe(EventFilter{ProjectID: q.Get("project_id"), MissionID: q.Get("mission_id"), WorkOrderID: q.Get("work_order_id")})
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\nretry: 3000\n\n")
	flusher.Flush()

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case e, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(e)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, data)
			flusher.Flush()
		}
	}
}

/* ───────────────────────── triggers, releases, telemetry, self-improvement ───────────────────────── */

func (h *api) listTriggers(w http.ResponseWriter, r *http.Request) {
	rules, err := h.f.ListTriggerRules(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	if rules == nil {
		rules = []*TriggerRule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"triggers": rules})
}

func (h *api) createTrigger(w http.ResponseWriter, r *http.Request) {
	var in TriggerRuleInput
	if !decode(w, r, &in, false) {
		return
	}
	rule, err := h.f.CreateTriggerRule(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

func (h *api) deleteTrigger(w http.ResponseWriter, r *http.Request) {
	if err := h.f.DeleteTriggerRule(r.Context(), r.PathValue("id")); err != nil {
		writeFactoryErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *api) ingestEvent(w http.ResponseWriter, r *http.Request) {
	var ev SystemEvent
	if !decode(w, r, &ev, false) {
		return
	}
	res, err := h.f.IngestEvent(r.Context(), r.PathValue("id"), ev)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	status := http.StatusOK
	if res.Matched && !res.Deduplicated && !res.Throttled {
		status = http.StatusAccepted
	}
	writeJSON(w, status, res)
}

func (h *api) listReleases(w http.ResponseWriter, r *http.Request) {
	rels, err := h.f.ListReleases(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	if rels == nil {
		rels = []*Release{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"releases": rels})
}

func (h *api) createRelease(w http.ResponseWriter, r *http.Request) {
	var in ReleaseInput
	if !decode(w, r, &in, false) {
		return
	}
	rel, err := h.f.CreateRelease(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rel)
}

func (h *api) getRelease(w http.ResponseWriter, r *http.Request) {
	rel, err := h.f.GetRelease(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (h *api) startRelease(w http.ResponseWriter, r *http.Request) {
	rel, err := h.f.StartRelease(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (h *api) assembleRelease(w http.ResponseWriter, r *http.Request) {
	rel, err := h.f.AssembleRelease(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (h *api) approveRelease(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DecidedBy string `json:"decided_by"`
		Comment   string `json:"comment"`
	}
	if !decode(w, r, &body, false) {
		return
	}
	rel, err := h.f.ApproveRelease(r.Context(), r.PathValue("id"), body.DecidedBy, body.Comment)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (h *api) rejectRelease(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DecidedBy string `json:"decided_by"`
		Comment   string `json:"comment"`
	}
	if !decode(w, r, &body, false) {
		return
	}
	rel, err := h.f.RejectRelease(r.Context(), r.PathValue("id"), body.DecidedBy, body.Comment)
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (h *api) projectTelemetry(w http.ResponseWriter, r *http.Request) {
	rep, err := h.f.AnalyzeTelemetry(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (h *api) listOptimizations(w http.ResponseWriter, r *http.Request) {
	opts, err := h.f.ListOptimizations(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	if opts == nil {
		opts = []*OptimizationProposal{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"optimizations": opts})
}

func (h *api) proposeOptimizations(w http.ResponseWriter, r *http.Request) {
	opts, rep, err := h.f.ProposeImprovements(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	if opts == nil {
		opts = []*OptimizationProposal{}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"optimizations": opts, "telemetry": rep})
}

func (h *api) applyOptimization(w http.ResponseWriter, r *http.Request) {
	prop, err := h.f.ApplyOptimization(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prop)
}

func (h *api) rollbackOptimization(w http.ResponseWriter, r *http.Request) {
	prop, err := h.f.RollbackOptimization(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prop)
}

func (h *api) getComprehensionDebt(w http.ResponseWriter, r *http.Request) {
	debt, err := h.f.GetComprehensionDebt(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, debt)
}

func (h *api) ackComprehensionDebt(w http.ResponseWriter, r *http.Request) {
	debt, err := h.f.AcknowledgeComprehensionDebt(r.Context(), r.PathValue("id"))
	if err != nil {
		writeFactoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, debt)
}
