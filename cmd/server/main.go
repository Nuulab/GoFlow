// Command server is the standalone GoFlow server: REST, WebSocket and MCP API,
// queue workers and cron scheduler in one process (or one role per process
// with -mode). Configuration comes from flags, falling back to environment
// variables. `goflow server` runs the same wiring (see internal/app).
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
	cfg, err := app.ParseFlags(flag.CommandLine, os.Args[1:], os.Getenv, "")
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
