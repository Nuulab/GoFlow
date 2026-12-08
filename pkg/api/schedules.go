package api

import (
	"net/http"
	"sort"
	"time"
)

type scheduleView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Spec     string     `json:"spec"`
	Target   string     `json:"target"`
	Enabled  bool       `json:"enabled"`
	NextRun  *time.Time `json:"next_run,omitempty"`
	LastRun  *time.Time `json:"last_run,omitempty"`
	Workflow string     `json:"workflow"`
}

// handleSchedules lists cron schedules: GET /api/schedules.
func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cron == nil {
		writeError(w, http.StatusNotFound, "no cron scheduler runs in this process")
		return
	}
	list := s.cron.List()
	out := make([]scheduleView, 0, len(list))
	for _, sc := range list {
		v := scheduleView{
			ID: sc.ID, Name: sc.ID, Spec: sc.Expression, Enabled: sc.Enabled,
			Target: "workflow " + sc.WorkflowName, Workflow: sc.WorkflowName,
		}
		if !sc.NextRun.IsZero() && sc.Enabled {
			t := sc.NextRun
			v.NextRun = &t
		}
		if !sc.LastRun.IsZero() {
			t := sc.LastRun
			v.LastRun = &t
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	writeJSON(w, http.StatusOK, map[string]any{"schedules": out})
}
