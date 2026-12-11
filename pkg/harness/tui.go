package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
)

// TUIOptions configures the interactive terminal UI.
type TUIOptions struct {
	In      io.Reader // defaults to os.Stdin
	Out     io.Writer // defaults to os.Stdout
	Err     io.Writer // defaults to os.Stderr
	NoColor bool
}

// RunTUI runs GoFlow Harness's minimalist interactive terminal interface over s.
// It renders streaming assistant text, compact tool execution cards with colored
// diffs, slash commands (/tree, /branch, /model, /compact, /reload, /ext, /tools,
// /status, /clear, /help, /quit), and Ctrl+C turn abort without losing the session.
func RunTUI(ctx context.Context, s *Session, opts TUIOptions) error {
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}
	useColor := !opts.NoColor && os.Getenv("NO_COLOR") == ""
	paint := func(code, text string) string {
		if !useColor {
			return text
		}
		return "\033[" + code + "m" + text + "\033[0m"
	}
	dim := func(t string) string { return paint("2", t) }
	bold := func(t string) string { return paint("1", t) }
	cyan := func(t string) string { return paint("36", t) }
	green := func(t string) string { return paint("32", t) }
	yellow := func(t string) string { return paint("33", t) }
	red := func(t string) string { return paint("31", t) }
	magenta := func(t string) string { return paint("35", t) }

	var outMu sync.Mutex
	var streamingText bool
	writef := func(format string, args ...any) {
		outMu.Lock()
		fmt.Fprintf(opts.Out, format, args...)
		outMu.Unlock()
	}

	printHeader := func() {
		st := s.Status()
		leaf := st.LeafID
		if leaf == "" {
			leaf = "root"
		}
		writef("%s %s\n", bold(cyan("GoFlow Harness")), dim("· minimalist coding runtime"))
		writef("%s %s  %s %s  %s %s  %s %d tools  %s %d ext\n",
			dim("model:"), bold(st.Model),
			dim("profile:"), string(st.Profile),
			dim("leaf:"), cyan(leaf),
			dim("·"), len(st.Tools),
			dim("·"), len(st.Extensions),
		)
		writef("%s %s\n", dim("cwd:"), st.WorkDir)
		writef("%s\n\n", dim("Type a prompt, /help for commands, or /quit to exit. End a line with \\ for multi-line."))
	}

	unsub := s.Subscribe(func(ev Event) {
		outMu.Lock()
		defer outMu.Unlock()
		switch ev.Kind {
		case EventTextDelta:
			if !streamingText {
				fmt.Fprintln(opts.Out)
				streamingText = true
			}
			fmt.Fprint(opts.Out, ev.Text)
		case EventToolStart:
			if streamingText {
				fmt.Fprintln(opts.Out)
				streamingText = false
			}
			fmt.Fprintf(opts.Out, "  %s %s %s\n", cyan("▶"), bold(ev.ToolName), dim(summarizeToolArgs(ev.ToolName, ev.ToolArgs)))
		case EventToolEnd:
			if ev.ToolError != "" {
				fmt.Fprintf(opts.Out, "  %s %s %s %s\n", red("✗"), ev.ToolName, dim(fmt.Sprintf("(%dms)", ev.DurationMs)), red(clipOneLine(ev.ToolError, 120)))
				return
			}
			fmt.Fprintf(opts.Out, "  %s %s %s\n", green("✓"), ev.ToolName, dim(fmt.Sprintf("(%dms)", ev.DurationMs)))
			if ev.ToolName == "edit" {
				for _, line := range strings.Split(ev.ToolOutput, "\n") {
					switch {
					case strings.HasPrefix(line, "- "):
						fmt.Fprintf(opts.Out, "    %s\n", red(line))
					case strings.HasPrefix(line, "+ "):
						fmt.Fprintf(opts.Out, "    %s\n", green(line))
					}
				}
			}
		case EventSteerInjected:
			fmt.Fprintf(opts.Out, "\n  %s %s\n", magenta("↳ steer:"), ev.Text)
		case EventModelSwitched:
			fmt.Fprintf(opts.Out, "  %s %s\n", yellow("⇄ model:"), bold(ev.Model))
		case EventTurnEnd:
			if streamingText {
				fmt.Fprintln(opts.Out)
				streamingText = false
			}
			if ev.Usage != nil && ev.Usage.TotalTokens > 0 {
				fmt.Fprintf(opts.Out, "%s\n\n", dim(fmt.Sprintf("  [%s · %d step(s) · %d in / %d out tokens · leaf %s]",
					ev.Model, ev.Step, ev.Usage.InputTokens, ev.Usage.OutputTokens, ev.LeafID)))
			} else {
				fmt.Fprintln(opts.Out)
			}
		case EventError:
			if streamingText {
				fmt.Fprintln(opts.Out)
				streamingText = false
			}
			fmt.Fprintf(opts.Err, "  %s %s\n", red("error:"), ev.Error)
		}
	})
	defer unsub()

	// Ctrl+C aborts an in-flight turn; when idle it cancels the TUI loop.
	tuiCtx, tuiCancel := context.WithCancel(ctx)
	defer tuiCancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		for {
			select {
			case <-tuiCtx.Done():
				return
			case <-sigCh:
				if s.Abort() {
					writef("\n%s\n", yellow("⚠ aborted current turn (session preserved)"))
				} else {
					writef("\n%s\n", dim("bye."))
					tuiCancel()
					return
				}
			}
		}
	}()

	printHeader()

	sc := bufio.NewScanner(opts.In)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var multiBuf []string
	for {
		if tuiCtx.Err() != nil {
			return nil
		}
		if len(multiBuf) == 0 {
			leaf := s.Tree().LeafID()
			if leaf == "" {
				leaf = "root"
			}
			writef("%s %s ", cyan("goflow"), dim("["+leaf+"] ›"))
		} else {
			writef("%s ", dim("…"))
		}

		if !sc.Scan() {
			if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		}
		line := sc.Text()
		if strings.HasSuffix(line, `\`) {
			multiBuf = append(multiBuf, strings.TrimSuffix(line, `\`))
			continue
		}
		if len(multiBuf) > 0 {
			multiBuf = append(multiBuf, line)
			line = strings.Join(multiBuf, "\n")
			multiBuf = nil
		}
		input := strings.TrimSpace(line)
		if input == "" {
			continue
		}

		if strings.HasPrefix(input, "/") {
			lower := strings.ToLower(strings.Fields(input)[0])
			switch lower {
			case "/quit", "/exit", "/q":
				writef("%s\n", dim("bye."))
				return nil
			case "/clear":
				if useColor {
					writef("\033[2J\033[H")
				}
				printHeader()
				continue
			}
			out, err := s.RunCommand(tuiCtx, input)
			if err != nil {
				writef("%s %s\n\n", red("✗"), err.Error())
				continue
			}
			if out != "" {
				writef("%s\n\n", out)
			}
			continue
		}

		if _, err := s.Prompt(tuiCtx, input); err != nil && !errors.Is(err, context.Canceled) {
			writef("%s %s\n\n", red("✗"), err.Error())
		}
	}
}

func summarizeToolArgs(name, raw string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return clipOneLine(raw, 80)
	}
	switch name {
	case "read", "write", "edit":
		if p, ok := m["path"].(string); ok {
			return p
		}
	case "bash":
		if c, ok := m["command"].(string); ok {
			return clipOneLine(c, 80)
		}
	}
	return clipOneLine(raw, 80)
}
