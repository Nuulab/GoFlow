package main

import (
	"encoding/json"
	"testing"

	"github.com/nuulab/goflow/pkg/api"
)

func TestOpenAPIGeneration(t *testing.T) {
	doc, err := api.OpenAPI()
	if err != nil {
		t.Fatalf("api.OpenAPI(): %v", err)
	}
	var spec struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(doc, &spec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if spec.OpenAPI == "" || len(spec.Paths) == 0 {
		t.Fatalf("incomplete OpenAPI spec: version=%q paths=%d", spec.OpenAPI, len(spec.Paths))
	}
}
