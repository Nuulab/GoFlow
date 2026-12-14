package api

import (
	"context"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func page[T any](r *http.Request, rows []T, fields func(T) (string, string)) []T {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	out := rows[:0]
	for _, row := range rows {
		name, status := fields(row)
		if q.Get("status") != "" && q.Get("status") != status || !strings.Contains(strings.ToLower(name), strings.ToLower(q.Get("q"))) {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		out = append(out, row)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Server) mountOperations(m *http.ServeMux) {
	doc, docErr := OpenAPI()
	start := time.Now()
	m.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) {
		if docErr != nil {
			writeError(w, 500, docErr.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(doc)
	})
	m.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if n, err := s.queue.Len(ctx); err == nil {
			s.metrics.QueueDepth.Set(float64(n))
		}
		stats, _ := s.workerStats()
		s.metrics.WorkersActive.Set(float64(stats.Workers))
		s.metrics.WorkersBusy.Set(float64(stats.Active))
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		s.metrics.MemoryUsage.Set(float64(mem.Alloc))
		s.metrics.Uptime.Set(time.Since(start).Seconds())
		s.metrics.GoroutineCount.Set(float64(runtime.NumGoroutine()))
		s.metrics.Handler().ServeHTTP(w, r)
	})
	m.HandleFunc("/api/webhooks", s.corsMiddleware(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writeError(w, 405, "method not allowed")
			return
		}
		rows := []map[string]any{}
		for _, hook := range s.hooks.List() {
			target := hook.JobType
			if target == "" {
				target = hook.WorkflowID
			}
			rows = append(rows, map[string]any{"id": hook.ID, "path": "/webhooks" + hook.Path, "name": hook.Name, "action": hook.Action, "enabled": hook.Enabled, "target": target})
		}
		writeJSON(w, 200, map[string]any{"webhooks": rows})
	}))
	m.Handle("/webhooks/", s.hooks.Handler())
}
