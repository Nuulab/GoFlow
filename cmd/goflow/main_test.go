package main

import (
	"os"
	"testing"

	"github.com/nuulab/goflow/cmd/goflow/cmd"
)

func TestCLIHelpExecutes(t *testing.T) {
	origArgs := os.Args
	defer func() { os.Args = origArgs }()
	os.Args = []string{"goflow", "--help"}
	if err := cmd.Execute(); err != nil {
		t.Fatalf("cmd.Execute(--help): %v", err)
	}
}
