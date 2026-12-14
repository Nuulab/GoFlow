package main

import (
	"flag"
	"io"
	"testing"

	"github.com/nuulab/goflow/internal/app"
)

func TestServerFlagParsing(t *testing.T) {
	fs := flag.NewFlagSet("goflow-server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	cfg, err := app.ParseFlags(fs, []string{"-mode", "api", "-port", "9090"}, func(string) string { return "" }, "")
	if err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}
	if cfg.Mode != app.ModeAPI || cfg.Port != 9090 {
		t.Fatalf("unexpected config: mode=%q port=%d", cfg.Mode, cfg.Port)
	}
}
