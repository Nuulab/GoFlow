// Command goflow-agent-host runs one agent session inside a sandbox. It
// reads the run context the
// runner wrote, builds the session (role prompt and skills from the bundle,
// tools confined to the worktree, the gatekeeper's MCP tools and the model
// gateway through local token relays, the hooks), runs it, writes the JSONL
// event stream and the handoff, and exits with the handoff's code:
// 0 done, 10 budget, 11 wall clock, 12 blocked, 1 error.
//
// SIGTERM stops the session as a wall-clock stop and SIGINT as a fire; the
// handoff is still written.
//
//	goflow-agent-host -context /run/factory/context.json -bundle /opt/factory
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/nuulab/goflow/pkg/factory/agenthost"
	"github.com/nuulab/goflow/pkg/factory/hooks"
)

func main() {
	ctxFile := flag.String("context", agenthost.DefaultContextFile, "run context file")
	bundle := flag.String("bundle", agenthost.DefaultBundleDir, "role bundle (agents/<role>.md, skills/<name>/SKILL.md)")
	check := flag.Bool("check", false, "validate the run context and the bundle, then exit")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	rc, err := agenthost.LoadRunContext(*ctxFile)
	if err != nil {
		log.Error("goflow-agent-host: refusing to start", "error", err.Error())
		os.Exit(hooks.ExitError)
	}
	if *check {
		fmt.Println("ok")
		return
	}
	ctx := context.Background()
	host, err := agenthost.NewWithContext(ctx, rc, agenthost.Config{BundleDir: *bundle, Logger: log})
	if err != nil {
		log.Error("goflow-agent-host: refusing to start", "error", err.Error())
		os.Exit(hooks.ExitError)
	}
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		for s := range sigs {
			if s == syscall.SIGINT {
				host.Signal(hooks.EndFired)
			} else {
				host.Signal(hooks.EndWallClock)
			}
		}
	}()
	out := host.Run(ctx)
	host.Close()
	if out.Err != nil {
		log.Error("session ended with an error", "end_reason", out.EndReason, "error", out.Err.Error())
	}
	os.Exit(out.ExitCode)
}
