package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/connect"
)

// connectError maps connect.Manager errors to HTTP statuses: unknown
// connector 404, ambiguous reference 409, anything else fallback.
func connectError(w http.ResponseWriter, err error, fallback int) {
	switch {
	case errors.Is(err, connect.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, connect.ErrAmbiguousRef):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, fallback, err.Error())
	}
}

// resolveOptionalConnector validates a ?connector= filter. Empty means all
// connectors. It writes the error response and returns false when the ref
// does not resolve.
func (s *Server) resolveOptionalConnector(w http.ResponseWriter, ref string) (string, bool) {
	if strings.TrimSpace(ref) == "" {
		return "", true
	}
	key, err := s.connect.ResolveRef(ref)
	if err != nil {
		connectError(w, err, http.StatusBadRequest)
		return "", false
	}
	return key, true
}

func (s *Server) handleConnectDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.connect.Discover(r.URL.Query().Get("q")))
}

func (s *Server) handleConnectConnectors(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.connect.ListConnectors())
	case http.MethodPost:
		var req struct {
			Provider string           `json:"provider"`
			Name     string           `json:"name"`
			AuthType connect.AuthType `json:"auth_type"`
			Scopes   []string         `json:"scopes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		conn, err := s.connect.CreateConnector(req.Provider, req.Name, req.AuthType, req.Scopes...)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "already exists") {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, conn)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleConnectConnector(w http.ResponseWriter, r *http.Request) {
	ref := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/connect/connectors/"), "/")
	if ref == "" {
		writeError(w, http.StatusBadRequest, "connector ref required")
		return
	}
	switch r.Method {
	case http.MethodGet:
		c, err := s.connect.Resolve(ref)
		if err != nil {
			connectError(w, err, http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, c)
	case http.MethodDelete:
		key, err := s.connect.ResolveRef(ref)
		if err != nil {
			connectError(w, err, http.StatusBadRequest)
			return
		}
		if err := s.connect.DeleteConnector(key); err != nil {
			connectError(w, err, http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": key})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleConnectTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Connector   string          `json:"connector"`
		Subject     connect.Subject `json:"subject"`
		ProjectID   string          `json:"project_id"`
		Environment string          `json:"environment"`
		Scopes      []string        `json:"scopes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Connector == "" {
		writeError(w, http.StatusBadRequest, "connector is required")
		return
	}
	tok, err := s.connect.GetToken(r.Context(), req.Connector, connect.TokenRequest{
		Subject:     req.Subject,
		ProjectID:   req.ProjectID,
		Environment: req.Environment,
		Scopes:      req.Scopes,
	})
	if err != nil {
		connectError(w, err, http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, tok)
}

func (s *Server) handleConnectInstallations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		key, ok := s.resolveOptionalConnector(w, r.URL.Query().Get("connector"))
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, s.connect.ListInstallations(key))
	case http.MethodPost:
		var req struct {
			Connector    string          `json:"connector"`
			Subject      connect.Subject `json:"subject"`
			AccessToken  string          `json:"access_token"`
			RefreshToken string          `json:"refresh_token"`
			TokenType    string          `json:"token_type"`
			Scopes       []string        `json:"scopes"`
			// ExpiresAt is an RFC 3339 time; omit for tokens that do not expire.
			ExpiresAt *time.Time `json:"expires_at"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
		if req.Connector == "" {
			writeError(w, http.StatusBadRequest, "connector is required")
			return
		}
		if req.AccessToken == "" {
			writeError(w, http.StatusBadRequest, "access_token is required")
			return
		}
		inst := connect.Installation{
			Subject:      req.Subject,
			AccessToken:  req.AccessToken,
			RefreshToken: req.RefreshToken,
			TokenType:    req.TokenType,
			Scopes:       req.Scopes,
		}
		if req.ExpiresAt != nil {
			inst.ExpiresAt = *req.ExpiresAt
		}
		if err := s.connect.Install(req.Connector, inst); err != nil {
			connectError(w, err, http.StatusBadRequest)
			return
		}
		key, _ := s.connect.ResolveRef(req.Connector)
		resp := map[string]any{"status": "installed", "connector": key}
		for _, in := range s.connect.ListInstallations(key) {
			if in.Subject.Type == req.Subject.Type && in.Subject.ID == req.Subject.ID {
				resp["installation"] = in
				break
			}
		}
		writeJSON(w, http.StatusCreated, resp)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleConnectLinks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		key, ok := s.resolveOptionalConnector(w, r.URL.Query().Get("connector"))
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, s.connect.ListLinks(key))
	case http.MethodPost:
		var req struct {
			Connector   string `json:"connector"`
			ProjectID   string `json:"project_id"`
			Environment string `json:"environment"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Connector == "" || req.ProjectID == "" {
			writeError(w, http.StatusBadRequest, "connector and project_id are required")
			return
		}
		if err := s.connect.Attach(req.Connector, req.ProjectID, req.Environment); err != nil {
			connectError(w, err, http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"status": "attached"})
	case http.MethodDelete:
		q := r.URL.Query()
		ref, proj := q.Get("connector"), q.Get("project_id")
		if ref == "" || proj == "" {
			writeError(w, http.StatusBadRequest, "connector and project_id are required")
			return
		}
		if err := s.connect.Detach(ref, proj, q.Get("environment")); err != nil {
			connectError(w, err, http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "detached"})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleConnectTriggers lists (GET, optional ?connector=) or registers
// (POST) triggers. Signing secrets are never returned; has_signing_secret
// reports whether one is set.
func (s *Server) handleConnectTriggers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		key, ok := s.resolveOptionalConnector(w, r.URL.Query().Get("connector"))
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, s.connect.ListTriggersRedacted(key))
	case http.MethodPost:
		var req struct {
			Connector     string `json:"connector"`
			Event         string `json:"event"`
			Environment   string `json:"environment,omitempty"`
			Path          string `json:"path,omitempty"`
			SigningSecret string `json:"signing_secret,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Connector == "" {
			writeError(w, http.StatusBadRequest, "connector is required")
			return
		}
		trig, err := s.connect.RegisterTrigger(req.Connector, connect.Trigger{
			Event:         req.Event,
			Environment:   req.Environment,
			Path:          req.Path,
			SigningSecret: req.SigningSecret,
		})
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "maximum of") {
				status = http.StatusConflict
			}
			connectError(w, err, status)
			return
		}
		writeJSON(w, http.StatusCreated, trig.Redacted())
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleConnectTrigger dispatches an inbound event to a connector's triggers
// (POST /api/connect/triggers/:connectorRef, headers X-Connect-Event,
// X-Connect-Signature and optional X-Connect-Environment) or deletes a
// trigger (DELETE /api/connect/triggers/:triggerID).
func (s *Server) handleConnectTrigger(w http.ResponseWriter, r *http.Request) {
	ref := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/connect/triggers/"), "/")
	if ref == "" {
		writeError(w, http.StatusBadRequest, "connector ref required")
		return
	}
	switch r.Method {
	case http.MethodPost:
	case http.MethodDelete:
		if err := s.connect.DeleteTrigger(ref); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"deleted": ref})
		return
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	body, err := readBody(w, r)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	env := r.Header.Get("X-Connect-Environment")
	if env == "" {
		env = r.URL.Query().Get("environment")
	}
	count, err := s.connect.DispatchTrigger(r.Context(), connect.TriggerEvent{
		ConnectorRef: ref,
		Event:        r.Header.Get("X-Connect-Event"),
		Environment:  env,
		Signature:    r.Header.Get("X-Connect-Signature"),
		Body:         body,
	})
	if err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, connect.ErrNotFound), errors.Is(err, connect.ErrAmbiguousRef):
			connectError(w, err, http.StatusBadRequest)
		case strings.Contains(msg, "no triggers registered"):
			writeError(w, http.StatusNotFound, msg)
		case strings.Contains(msg, "invalid trigger signature"):
			writeError(w, http.StatusUnauthorized, msg)
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": msg, "dispatched": count})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dispatched": count})
}
