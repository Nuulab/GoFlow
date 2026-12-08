// Command goflow-sentinel is the factory's outside watchdog. Run it outside
// the failure
// domain it watches (another account, region or host) with its own
// read-only status credential, its own notification credentials and its own
// state file. It writes nothing to the factory.
//
//	goflow-sentinel -config /etc/goflow-sentinel/sentinel.yaml
//	goflow-sentinel -config sentinel.yaml -once          # one tick (cron, a scheduled job)
//	goflow-sentinel -config sentinel.yaml -once -dry-run # print what would be paged
//
// The config file is described by sentinel.FileConfig. With -once the exit
// status is 0 when nothing was found, 2 when alerts were found (whether or
// not they were confirmed and paged yet), and 1 on an error.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/nuulab/goflow/pkg/factory/sentinel"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("goflow-sentinel", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "config file (YAML or JSON); required")
	once := fs.Bool("once", false, "run one tick and exit (for a scheduler)")
	interval := fs.Duration("interval", 0, "tick interval; overrides the config")
	shadow := fs.Bool("shadow", false, "log what would be paged and page nothing")
	dryRun := fs.Bool("dry-run", false, "print pages to stdout instead of sending them")
	statePath := fs.String("state", "", "state file; overrides the config")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	if *configPath == "" {
		fmt.Fprintln(stderr, "goflow-sentinel: -config is required")
		fs.Usage()
		return 1
	}
	fc, err := sentinel.LoadConfig(*configPath)
	if err != nil {
		logger.Error("config", "err", err)
		return 1
	}
	if *dryRun {
		// The notifiers' credentials are not needed for a dry run.
		fc.Notify.Webhooks, fc.Notify.Slack = nil, nil
	}
	cfg, every, err := fc.Build(getenv)
	if err != nil {
		logger.Error("config", "err", err)
		return 1
	}
	if *interval > 0 {
		every = *interval
	}
	if *shadow {
		cfg.Rules.Shadow = true
	}
	if *statePath != "" {
		cfg.StatePath = *statePath
	}
	if *dryRun {
		cfg.Notifier = sentinel.Writer{W: stdout}
	}
	if cfg.Notifier == nil && !cfg.Rules.Shadow {
		logger.Error("config", "err", "no notifier is configured (notify.slack or notify.webhooks); use -shadow or -dry-run to run without one")
		return 1
	}
	cfg.Logger = logger
	s, err := sentinel.New(cfg)
	if err != nil {
		logger.Error("start", "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *once {
		alerts, err := s.Tick(ctx)
		enc := json.NewEncoder(stdout)
		for _, a := range alerts {
			_ = enc.Encode(a)
		}
		if err != nil {
			logger.Error("tick", "err", err)
			return 1
		}
		if len(alerts) > 0 {
			return 2
		}
		return 0
	}
	logger.Info("goflow-sentinel watching", "interval", every.String(), "shadow", cfg.Rules.Shadow)
	s.Run(ctx, every)
	return 0
}
