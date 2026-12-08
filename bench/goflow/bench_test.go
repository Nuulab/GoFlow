package main

import (
	"context"
	"testing"
)

// Standard Go benchmarks for the same tasks main.go measures:
//
//	go test -bench . -benchmem
func BenchmarkAgentLoop(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if err := agentLoop(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFanout(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if err := fanout(ctx, fastTools); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWorkflowPipeline(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if err := pipeline(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkQueue10k(b *testing.B) {
	ctx := context.Background()
	for b.Loop() {
		if _, _, err := queueThroughput(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
