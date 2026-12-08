package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPIClient_PostSerializesBody(t *testing.T) {
	var received map[string]any
	var contentType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "job-123"})
	}))
	defer srv.Close()

	client := &APIClient{
		BaseURL: srv.URL,
		Client:  srv.Client(),
	}

	var out struct {
		ID string `json:"id"`
	}
	err := client.PostWithResponse("/api/queue/enqueue", map[string]any{
		"name":     "send_email",
		"priority": 3,
	}, &out)
	if err != nil {
		t.Fatalf("PostWithResponse failed: %v", err)
	}

	if contentType != "application/json" {
		t.Fatalf("expected application/json Content-Type, got %q", contentType)
	}
	if received["name"] != "send_email" {
		t.Fatalf("expected serialized body with name=send_email, got %+v", received)
	}
	if out.ID != "job-123" {
		t.Fatalf("expected decoded id job-123, got %q", out.ID)
	}
}
