package main

import (
	"bytes"
	"context"
	"testing"
)

func TestFlagErrors(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{
		{"-backend", "onnx"},
		{"-backend", "model"},
		{"-catalogue", "/nonexistent/dir"},
	} {
		if err := run(context.Background(), args, &out); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
}
