package goflow_test

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/nuulab/goflow/pkg/api"
	goflow "github.com/nuulab/goflow/sdk/go"
)

func TestClient(t *testing.T) {
	s := httptest.NewServer(api.NewServer(api.Config{APIKey: "access"}).Handler())
	defer s.Close()
	c, err := goflow.New(s.URL, "access")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if a, err := c.CreateAgent(ctx, "test"); err != nil || a.ID != "test" {
		t.Fatal(a, err)
	}
	if list, err := c.Agents(ctx); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	_, err = c.CreateAgent(ctx, "test")
	var e *goflow.Error
	if !errors.As(err, &e) || e.Status != 409 {
		t.Fatal(err)
	}
}
