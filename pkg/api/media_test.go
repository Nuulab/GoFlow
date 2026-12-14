package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nuulab/goflow/pkg/core"
)

type stubMediaBaseLLM struct{}

func (stubMediaBaseLLM) Generate(context.Context, string, ...core.Option) (string, error) {
	return "ok", nil
}
func (stubMediaBaseLLM) GenerateChat(context.Context, []core.Message, ...core.Option) (string, error) {
	return "ok", nil
}
func (stubMediaBaseLLM) Stream(context.Context, string, ...core.Option) (<-chan string, error) {
	ch := make(chan string)
	close(ch)
	return ch, nil
}
func (stubMediaBaseLLM) StreamChat(context.Context, []core.Message, ...core.Option) (<-chan string, error) {
	ch := make(chan string)
	close(ch)
	return ch, nil
}

type fakeMediaLLM struct {
	stubMediaBaseLLM
}

func (fakeMediaLLM) Transcribe(_ context.Context, req core.TranscriptionRequest) (*core.TranscriptionResponse, error) {
	return &core.TranscriptionResponse{Text: "heard:" + string(req.Audio), Language: req.Language, Model: "whisper-1", Provider: "fake"}, nil
}

func (fakeMediaLLM) Synthesize(_ context.Context, req core.SpeechRequest) (*core.SpeechResponse, error) {
	return &core.SpeechResponse{Audio: []byte("audio:" + req.Text), MIME: "audio/mpeg", Format: "mp3", Model: "tts-1", Provider: "fake"}, nil
}

func (fakeMediaLLM) GenerateImage(_ context.Context, req core.ImageRequest) (*core.ImageResponse, error) {
	return &core.ImageResponse{
		Images:   []core.GeneratedImage{{Data: base64.StdEncoding.EncodeToString([]byte(req.Prompt)), MIME: "image/png"}},
		Model:    "gpt-image-1",
		Provider: "fake",
	}, nil
}

func TestAIMediaEndpoints(t *testing.T) {
	srv := NewServer(Config{LLM: fakeMediaLLM{}})
	h := srv.Handler()

	// Transcribe
	trBody, _ := json.Marshal(map[string]any{
		"audio":    base64.StdEncoding.EncodeToString([]byte("ping")),
		"language": "en",
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ai/transcribe", bytes.NewReader(trBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("transcribe status=%d body=%s", rec.Code, rec.Body.String())
	}
	var tr core.TranscriptionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil || tr.Text != "heard:ping" {
		t.Fatalf("unexpected transcript: %+v err=%v", tr, err)
	}

	// Speech
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ai/speech", bytes.NewBufferString(`{"text":"hello"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("speech status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sp struct {
		Audio string `json:"audio"`
		MIME  string `json:"mime"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sp); err != nil || sp.MIME != "audio/mpeg" {
		t.Fatalf("unexpected speech: %+v err=%v", sp, err)
	}
	if dec, _ := base64.StdEncoding.DecodeString(sp.Audio); string(dec) != "audio:hello" {
		t.Fatalf("decoded speech = %q", string(dec))
	}

	// Images
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ai/images", bytes.NewBufferString(`{"prompt":"gopher"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("images status=%d body=%s", rec.Code, rec.Body.String())
	}
	var img core.ImageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &img); err != nil || len(img.Images) != 1 {
		t.Fatalf("unexpected images: %+v err=%v", img, err)
	}

	// Unsupported provider returns 501.
	plain := NewServer(Config{LLM: stubMediaBaseLLM{}}).Handler()
	rec = httptest.NewRecorder()
	plain.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ai/images", bytes.NewBufferString(`{"prompt":"gopher"}`)))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("expected 501 for unsupported provider, got %d", rec.Code)
	}
}
