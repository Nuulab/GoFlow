package laya

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// maxBody bounds a request body.
const maxBody = 1 << 20

// Handler serves the Laya REST API:
//
//	POST /v1/decide        one state, every question of one batch group
//	POST /v1/decide/batch  many states of one group, one backend call
//	GET  /v1/catalogue     areas, questions, versions, thresholds, enabled flags
//	GET  /v1/version       model_version, runtime, question_set_version
//	GET  /healthz          model and catalogue loaded, runtime, parity
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/decide", func(w http.ResponseWriter, r *http.Request) {
		var req DecideRequest
		if !decode(w, r, &req) {
			return
		}
		res, err := s.Decide(r.Context(), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("POST /v1/decide/batch", func(w http.ResponseWriter, r *http.Request) {
		var req BatchRequest
		if !decode(w, r, &req) {
			return
		}
		res, err := s.DecideBatch(r.Context(), req)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("GET /v1/catalogue", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.cfg.Catalogue.View())
	})
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"model_version":        s.cfg.Backend.ModelVersion(),
			"runtime":              s.cfg.Backend.Runtime(),
			"question_set_version": s.cfg.Catalogue.Version(),
		})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		parity := "passed"
		if s.cfg.ParityFailed {
			parity = "failed"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"model_loaded":     s.cfg.Backend != nil,
			"catalogue_loaded": len(s.cfg.Catalogue.Areas) > 0,
			"runtime":          s.cfg.Backend.Runtime(),
			"parity":           parity,
		})
	})
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody+1))
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody("invalid_request", "body is not valid JSON: "+err.Error()))
		return false
	}
	return true
}

func writeErr(w http.ResponseWriter, err error) {
	var re *RequestError
	if errors.As(err, &re) {
		writeJSON(w, http.StatusBadRequest, errBody("invalid_request", re.Msg))
		return
	}
	writeJSON(w, http.StatusInternalServerError, errBody("engine_error", "internal error"))
}

func errBody(code, msg string) map[string]any {
	return map[string]any{"error": map[string]string{"code": code, "message": msg}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
