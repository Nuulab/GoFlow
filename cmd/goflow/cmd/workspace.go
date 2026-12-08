package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nuulab/goflow/pkg/connect"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/llm/openai"
	"github.com/nuulab/goflow/pkg/workspace"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(devCmd)

	devCmd.Flags().String("session", "default", "durable session ID")
	devCmd.Flags().String("model", "openai/"+openai.DefaultModel, "gateway model ID (e.g. openai/"+openai.DefaultModel+", anthropic/<model>, google/<model>)")
	devCmd.Flags().String("principal", "local-dev", "caller principal ID for memory scoping")
}

var initCmd = &cobra.Command{
	Use:   "init [dir]",
	Short: "Scaffold a filesystem-first GoFlow agent workspace",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}

		if err := scaffoldWorkspace(dir); err != nil {
			return fmt.Errorf("failed to scaffold workspace: %w", err)
		}

		success(fmt.Sprintf("Initialized GoFlow workspace in %s", cyan(dir)))
		info("Next steps: run 'goflow dev' inside the directory")
		return nil
	},
}

var devCmd = &cobra.Command{
	Use:   "dev [dir]",
	Short: "Start a local interactive durable workspace agent session",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}
		sessionID, _ := cmd.Flags().GetString("session")
		modelSpec, _ := cmd.Flags().GetString("model")
		principal, _ := cmd.Flags().GetString("principal")

		gw := gateway.NewFromEnv()
		model := gw.Model(modelSpec)

		ag, err := workspace.NewAgent(workspace.AgentConfig{
			WorkspaceDir:   dir,
			Model:          model,
			ConnectManager: connect.NewManager(filepath.Join(dir, ".goflow", "connect.json")),
			MemorySlots: []workspace.MemorySlot{{
				Name:        "user_memory",
				Description: "Remember stable preferences and facts about the user.",
				Provider:    workspace.NewFileMemoryProvider(dir),
				Scope:       workspace.ByPrincipal,
			}},
		})
		if err != nil {
			return fmt.Errorf("failed to initialize workspace agent: %w", err)
		}

		fmt.Println(bold("✨ GoFlow Dev (Durable Workspace Agent)"))
		fmt.Printf("   Workspace: %s\n", cyan(dir))
		fmt.Printf("   Session:   %s\n", cyan(sessionID))
		fmt.Printf("   Model:     %s\n", cyan(modelSpec))
		fmt.Println("   Type 'exit' to quit.")
		fmt.Println()

		reader := bufio.NewReader(os.Stdin)
		for {
			fmt.Print(cyan("You: "))
			line, err := reader.ReadString('\n')
			if err != nil {
				break
			}
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if line == "exit" || line == "quit" {
				info("Session persisted. Goodbye!")
				break
			}

			turn, err := ag.RunTurn(context.Background(), sessionID, principal, line)
			if err != nil {
				fail(fmt.Sprintf("Turn error: %v", err))
				continue
			}
			fmt.Println()
			fmt.Print(green("Agent: ") + turn.Assistant)
			fmt.Println()
			fmt.Println()
		}
		return nil
	},
}

func scaffoldWorkspace(dir string) error {
	dirs := []string{
		dir,
		filepath.Join(dir, "agent"),
		filepath.Join(dir, "agent", "skills"),
		filepath.Join(dir, "agent", "memory"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}

	files := map[string]string{
		filepath.Join(dir, "AGENTS.md"):                      "# GoFlow Agent Workspace\n\nDurable filesystem-first agent built with GoFlow (`pkg/workspace`, `pkg/ai`, `pkg/gateway`, `pkg/workflow`, `pkg/connect`).\n",
		filepath.Join(dir, "agent", "instructions.md"):       "You are a helpful, durable GoFlow agent.\nUse your tools and memory slots thoughtfully.\n",
		filepath.Join(dir, "agent", "skills", "research.md"): "# Research Skill\n\n1. Break questions into verifiable sub-queries.\n2. Cite sources and tool outputs accurately.\n",
	}

	for path, content := range files {
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	return nil
}
