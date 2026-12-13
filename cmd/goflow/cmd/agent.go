package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/nuulab/goflow/internal/app"
	"github.com/nuulab/goflow/internal/config"
	"github.com/nuulab/goflow/pkg/agent"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func init() {
	rootCmd.AddCommand(agentCmd)

	f := agentCmd.Flags()
	f.StringSliceP("tools", "t", nil, "toolkits or tool names to enable: web, data, math, file, shell, git, or a single tool such as calculator or http_get (repeat or comma-separate)")
	f.Bool("list-tools", false, "list available toolkits and their tools, then exit")
	f.IntP("max-iterations", "m", 0, "maximum think/act iterations (agent.max_iterations, default 10)")
	f.BoolP("interactive", "i", false, "interactive mode")
	f.String("model", "", "LLM model (llm.model)")
	f.String("provider", "", "LLM provider (llm.provider): "+strings.Join(config.ValidProviders, ", "))
	f.String("system", "", "system prompt")
	f.Duration("timeout", 0, "per-task timeout (agent.default_timeout, default 5m)")
}

var agentCmd = &cobra.Command{
	Use:   "agent [task]",
	Short: "Run an AI agent",
	Long: `Run a GoFlow AI agent locally with the specified task.

The agent always has final_answer and think. Add toolkits with --tools:
  web    http_get, http_post, json_api, url_encode
  data   json_parse, json_format, text_transform, template
  math   calculator, statistics, convert
  file   read/write/list/search files under the current directory
  shell  run_command (rm, sudo, ... blocked), which, env
  git    git_status, git_log, git_diff, git_branch in the current directory

The command exits non-zero when no task is given or the run fails.`,
	Example: `  goflow agent "What is 17% of 2340?" --tools calculator
  goflow agent "Summarize https://example.com" --tools web
  goflow agent -i --tools web,data,file`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if list, _ := cmd.Flags().GetBool("list-tools"); list {
			printToolCatalog()
			return nil
		}
		toolNames, _ := cmd.Flags().GetStringSlice("tools")
		maxIter, _ := cmd.Flags().GetInt("max-iterations")
		interactive, _ := cmd.Flags().GetBool("interactive")
		model, _ := cmd.Flags().GetString("model")
		provider, _ := cmd.Flags().GetString("provider")
		system, _ := cmd.Flags().GetString("system")
		timeout, _ := cmd.Flags().GetDuration("timeout")

		if !interactive && len(args) == 0 {
			return errors.New("task required (or use -i for interactive mode)")
		}
		if maxIter <= 0 {
			maxIter = viper.GetInt("agent.max_iterations")
		}
		if timeout <= 0 {
			timeout = viper.GetDuration("agent.default_timeout")
		}

		llm, err := createLLM(provider, model)
		if err != nil {
			return err
		}
		registry, err := app.ResolveTools(toolNames, "", nil)
		if err != nil {
			return err
		}
		opts := []agent.Option{agent.WithMaxIterations(maxIter)}
		if system != "" {
			opts = append(opts, agent.WithSystemPrompt(system))
		}
		a := agent.New(llm, registry, opts...)

		if interactive {
			return runInteractiveAgent(a, timeout)
		}
		return runAgentTask(a, strings.Join(args, " "), timeout)
	},
}

// createLLM builds the model from flags, goflow.yaml (llm.*) and the environment.
func createLLM(provider, model string) (core.LLM, error) {
	if provider == "" {
		provider = viper.GetString("llm.provider")
	}
	if model == "" {
		model = viper.GetString("llm.model")
	}
	llm, _, err := app.NewLLM(app.LLMConfig{
		Provider: provider,
		Model:    model,
		APIKey:   viper.GetString("llm.api_key"),
		BaseURL:  viper.GetString("llm.base_url"),
	})
	return llm, err
}

func printToolCatalog() {
	cat := app.ToolCatalog("")
	kits := make([]string, 0, len(cat))
	for k := range cat {
		kits = append(kits, k)
	}
	sort.Strings(kits)
	fmt.Println(bold("Always available:") + " final_answer, think")
	for _, k := range kits {
		fmt.Printf("%s %s\n", bold(cyan(k)+":"), strings.Join(cat[k], ", "))
	}
}

func agentContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	if timeout <= 0 {
		return ctx, stop
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	return tctx, func() { cancel(); stop() }
}

func runAgentTask(a *agent.Agent, task string, timeout time.Duration) error {
	fmt.Println(bold("🤖 Running Agent"))
	fmt.Printf("   Task: %s\n", cyan(task))
	fmt.Println()
	fmt.Println(yellow("Thinking..."))
	start := time.Now()

	ctx, cancel := agentContext(timeout)
	defer cancel()
	result, err := a.Run(ctx, task)
	if err != nil {
		return fmt.Errorf("agent failed: %w", err)
	}

	fmt.Println()
	fmt.Printf("%s Completed in %s\n", green("✓"), time.Since(start).Round(time.Millisecond))
	fmt.Println()
	fmt.Println(bold("Result:"))
	fmt.Println(result.Output)
	fmt.Println()

	if len(result.ToolCalls) > 0 {
		fmt.Println(bold("Tools Used:"))
		for i, tc := range result.ToolCalls {
			fmt.Printf("  %d. %s(%s) -> %s\n", i+1, cyan(tc.Name), tc.Input, tc.Output)
		}
	}
	return nil
}

func runInteractiveAgent(a *agent.Agent, timeout time.Duration) error {
	fmt.Println(bold("🤖 GoFlow Agent - Interactive Mode"))
	fmt.Println("Type your task and press Enter. Type 'exit' to quit.")
	fmt.Println()

	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Print(cyan("You: "))
		input, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		input = strings.TrimSpace(input)
		if input == "" {
			continue
		}
		if input == "exit" || input == "quit" {
			info("Goodbye!")
			break
		}

		fmt.Println()
		fmt.Println(yellow("Thinking..."))
		ctx, cancel := agentContext(timeout)
		result, err := a.Run(ctx, input)
		cancel()
		if err != nil {
			fail(fmt.Sprintf("Error: %v", err))
			continue
		}
		fmt.Println()
		fmt.Print(green("Agent: ") + result.Output)
		fmt.Println()
		fmt.Println()
	}
	return nil
}
