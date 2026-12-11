package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nuulab/goflow/pkg/harness"
	"github.com/spf13/cobra"
)

var (
	codeModel        string
	codePrint        string
	codeRPC          bool
	codeSessionPath  string
	codeNoSession    bool
	codeWorkDir      string
	codeProfile      string
	codeExtDirs      []string
	codeNoExtensions bool
	codeMaxTurns     int
	codeSystemPrompt string
)

var codeCmd = &cobra.Command{
	Use:     "code [prompt]",
	Aliases: []string{"harness"},
	Short:   "Minimalist coding-agent harness (interactive TUI, -p print, or --rpc stdio)",
	Long: `Run GoFlow Harness — a minimalist, zero-bloat coding agent with four core tools
(read, write, edit, bash), tree-structured JSONL sessions, mid-session model
hot-swapping, and hot-reloadable .goflow/extensions/*.js extensions.

Modes:
  goflow code                       Interactive TUI (/tree, /branch, /model, /compact, /reload)
  goflow code -p "fix unit tests"   Single-prompt print mode for scripts and CI
  goflow code --rpc                 Headless JSON-RPC 2.0 over newline-delimited stdin/stdout`,
	RunE: runCode,
}

func init() {
	rootCmd.AddCommand(codeCmd)

	f := codeCmd.Flags()
	f.StringVarP(&codeModel, "model", "m", "", "model spec (e.g. anthropic/claude-opus-5-5, openai/gpt-6.2-sol, google/gemini-2.5-pro)")
	f.StringVarP(&codePrint, "print", "p", "", "single-prompt print mode (runs one turn and writes output to stdout)")
	f.BoolVar(&codeRPC, "rpc", false, "headless JSON-RPC 2.0 mode over stdin/stdout")
	f.StringVar(&codeSessionPath, "session", "", "JSONL session file path (default: .goflow/sessions/default.jsonl in TUI mode)")
	f.BoolVar(&codeNoSession, "no-session", false, "keep session in memory without writing JSONL to disk")
	f.StringVar(&codeWorkDir, "cwd", "", "workspace directory (default: current working directory)")
	f.StringVar(&codeProfile, "profile", "yolo", "safety profile: yolo (default) or safe (confines paths & blocks destructive commands)")
	f.StringSliceVar(&codeExtDirs, "ext-dir", nil, "additional extension directories containing *.js extensions")
	f.BoolVar(&codeNoExtensions, "no-extensions", false, "disable loading .goflow/extensions/*.js files")
	f.IntVar(&codeMaxTurns, "max-turns", 25, "maximum LLM/tool loop iterations per prompt")
	f.StringVar(&codeSystemPrompt, "system", "", "override the default minimalist system prompt")
}

func runCode(cmd *cobra.Command, args []string) error {
	wd := codeWorkDir
	if wd == "" {
		var err error
		wd, err = os.Getwd()
		if err != nil {
			return err
		}
	}

	profile := harness.Profile(strings.ToLower(strings.TrimSpace(codeProfile)))
	if profile != harness.ProfileYOLO && profile != harness.ProfileSafe {
		return fmt.Errorf("invalid --profile %q (valid: yolo, safe)", codeProfile)
	}

	promptText := strings.TrimSpace(codePrint)
	if promptText == "" && len(args) > 0 && !codeRPC {
		promptText = strings.TrimSpace(strings.Join(args, " "))
	}

	sessionPath := codeSessionPath
	if !codeNoSession && sessionPath == "" && promptText == "" && !codeRPC {
		sessionPath = filepath.Join(wd, ".goflow", "sessions", "default.jsonl")
	}

	s, err := harness.NewSession(harness.SessionConfig{
		WorkDir:           wd,
		SessionPath:       sessionPath,
		Model:             codeModel,
		SystemPrompt:      codeSystemPrompt,
		Profile:           profile,
		MaxTurns:          codeMaxTurns,
		ExtensionDirs:     codeExtDirs,
		DisableExtensions: codeNoExtensions,
	})
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	// 1. Headless JSON-RPC stdio mode.
	if codeRPC {
		return harness.ServeRPC(ctx, s, cmd.InOrStdin(), cmd.OutOrStdout())
	}

	// 2. Single-prompt print mode (-p or positional prompt).
	if promptText != "" {
		var wroteDelta bool
		unsub := s.Subscribe(func(ev harness.Event) {
			switch ev.Kind {
			case harness.EventTextDelta:
				wroteDelta = true
				fmt.Fprint(cmd.OutOrStdout(), ev.Text)
			case harness.EventToolStart:
				if verbose {
					fmt.Fprintf(cmd.ErrOrStderr(), "[tool] %s %s\n", ev.ToolName, ev.ToolArgs)
				}
			}
		})
		defer unsub()

		res, err := s.Prompt(ctx, promptText)
		if err != nil {
			return err
		}
		if !wroteDelta && res.Text != "" {
			fmt.Fprint(cmd.OutOrStdout(), res.Text)
		}
		fmt.Fprintln(cmd.OutOrStdout())
		return nil
	}

	// 3. Interactive TUI mode.
	return harness.RunTUI(ctx, s, harness.TUIOptions{
		In:      cmd.InOrStdin(),
		Out:     cmd.OutOrStdout(),
		Err:     cmd.ErrOrStderr(),
		NoColor: noColor,
	})
}
