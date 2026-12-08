// Command worker runs GoFlow queue workers only (same as `server -mode worker`).
// It needs Redis/DragonflyDB: -redis or GOFLOW_REDIS.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/nuulab/goflow/internal/app"
)

func main() {
	cfg, err := app.ParseFlags(flag.CommandLine, os.Args[1:], os.Getenv, app.ModeWorker)
	if err != nil {
		os.Exit(2)
	}
	fmt.Fprint(os.Stderr, app.Banner)

	a, err := app.New(cfg)
	if err != nil {
		log.Fatalf("goflow: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := a.Run(ctx); err != nil {
		log.Fatalf("goflow: %v", err)
	}
}
