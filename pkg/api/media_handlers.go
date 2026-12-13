package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/nuulab/goflow/pkg/core"
)

func (s *Server) handleAITranscribe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Audio       string   `json:"audio"` // base64-encoded audio bytes
		Filename    string   `json:"filename,omitempty"`
		Model       string   `json:"model,omitempty"`
		Language    string   `json:"language,omitempty"`
		Prompt      string   `json:"prompt,omitempty"`
		Temperature *float64 `json:"temperature,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Audio) == "" {
		writeError(w, http.StatusBadRequest, "audio (base64) is required")
		return
	}
	audioBytes, err := base64.StdEncoding.DecodeString(req.Audio)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid base64 audio: "+err.Error())
		return
	}
	transcriber, ok := s.llm.(core.Transcriber)
	if !ok {
		writeError(w, http.StatusNotImplemented, "configured LLM provider does not support transcription")
		return
	}
	resp, err := transcriber.Transcribe(r.Context(), core.TranscriptionRequest{
		Audio:       audioBytes,
		Filename:    req.Filename,
		Model:       req.Model,
		Language:    req.Language,
		Prompt:      req.Prompt,
		Temperature: req.Temperature,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAISpeech(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req core.SpeechRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	synth, ok := s.llm.(core.SpeechSynthesizer)
	if !ok {
		writeError(w, http.StatusNotImplemented, "configured LLM provider does not support speech synthesis")
		return
	}
	resp, err := synth.Synthesize(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"audio":    base64.StdEncoding.EncodeToString(resp.Audio),
		"mime":     resp.MIME,
		"format":   resp.Format,
		"model":    resp.Model,
		"provider": resp.Provider,
	})
}

func (s *Server) handleAIImages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req core.ImageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}
	gen, ok := s.llm.(core.ImageGenerator)
	if !ok {
		writeError(w, http.StatusNotImplemented, "configured LLM provider does not support image generation")
		return
	}
	resp, err := gen.GenerateImage(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
