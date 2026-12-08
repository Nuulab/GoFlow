package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(workflowCmd)

	workflowCmd.AddCommand(workflowListCmd)
	workflowCmd.AddCommand(workflowStartCmd)
	workflowCmd.AddCommand(workflowStatusCmd)
	workflowCmd.AddCommand(workflowSignalCmd)
	workflowCmd.AddCommand(workflowPauseCmd)
	workflowCmd.AddCommand(workflowResumeCmd)

	workflowStartCmd.Flags().StringP("input", "i", "{}", "initial input JSON")
	workflowSignalCmd.Flags().StringP("data", "d", "{}", "signal data JSON")
	workflowStatusCmd.Flags().Bool("json", false, "print the raw JSON response")
}

var workflowCmd = &cobra.Command{
	Use:   "workflow",
	Short: "Manage workflows",
	Long: `Start and manage workflow runs on a GoFlow server.

Built-in workflows: agent_task (input: task, tools, max_iterations,
system_prompt, model) and ai_generate (input: prompt, system, model,
temperature, max_tokens). Cron jobs in goflow.yaml can schedule them.`,
}

// workflowRun mirrors the server's workflow record (GET /api/workflows/{id}).
type workflowRun struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Status       string         `json:"status"`
	CurrentState string         `json:"current_state"`
	CurrentStep  int            `json:"current_step"`
	States       []string       `json:"states"`
	StartedAt    time.Time      `json:"started_at"`
	CreatedAt    time.Time      `json:"created_at"`
	CompletedAt  *time.Time     `json:"completed_at,omitempty"`
	Input        map[string]any `json:"input"`
	Result       any            `json:"result,omitempty"`
	Error        string         `json:"error,omitempty"`
}

func statusColor(status string) func(string) string {
	switch status {
	case "failed", "compensated", "cancelled":
		return red
	case "completed":
		return green
	case "pending", "paused", "waiting", "scheduled":
		return yellow
	}
	return cyan
}

var workflowListCmd = &cobra.Command{
	Use:   "list",
	Short: "List workflow runs",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var runs []workflowRun
		if err := NewAPIClient().Get("/api/workflows", &runs); err != nil {
			return fmt.Errorf("failed to list workflows: %w", err)
		}

		fmt.Println(bold("🔄 Workflow Runs"))
		fmt.Println()
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tWORKFLOW\tSTATUS\tSTEP\tSTARTED")
		for _, wf := range runs {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				wf.ID, wf.Name, statusColor(wf.Status)(wf.Status), wf.CurrentState,
				wf.StartedAt.Local().Format("2006-01-02 15:04:05"))
		}
		return w.Flush()
	},
}

var workflowStartCmd = &cobra.Command{
	Use:   "start <workflow-name>",
	Short: "Start a new workflow run",
	Args:  cobra.ExactArgs(1),
	Example: `  goflow workflow start agent_task -i '{"task":"Summarize today''s failed jobs","tools":["web"]}'
  goflow workflow start refund -i '{"order_id":42}'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		inputStr, _ := cmd.Flags().GetString("input")

		var input map[string]any
		if err := json.Unmarshal([]byte(inputStr), &input); err != nil {
			return fmt.Errorf("invalid --input JSON (must be an object): %w", err)
		}

		var started workflowRun
		if err := NewAPIClient().PostWithResponse("/api/workflows/"+url.PathEscape(name)+"/start", map[string]any{"input": input}, &started); err != nil {
			return fmt.Errorf("failed to start workflow: %w", err)
		}
		if started.ID != "" {
			success(fmt.Sprintf("Workflow started: %s (%s)", cyan(name), started.ID))
		} else {
			success(fmt.Sprintf("Workflow started: %s", cyan(name)))
		}
		return nil
	},
}

var workflowStatusCmd = &cobra.Command{
	Use:   "status <run-id>",
	Short: "Get a workflow run's status",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client := NewAPIClient()
		path := "/api/workflows/" + url.PathEscape(args[0])
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			var raw json.RawMessage
			if err := client.Get(path, &raw); err != nil {
				return fmt.Errorf("failed to get status: %w", err)
			}
			return printJSON(raw, false)
		}

		var wf workflowRun
		if err := client.Get(path, &wf); err != nil {
			return fmt.Errorf("failed to get status: %w", err)
		}

		fmt.Println(bold("Workflow run: " + cyan(wf.ID)))
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintf(w, "Workflow:\t%s\n", wf.Name)
		fmt.Fprintf(w, "Status:\t%s\n", statusColor(wf.Status)(wf.Status))
		if wf.CurrentState != "" {
			fmt.Fprintf(w, "Step:\t%s (%d)\n", wf.CurrentState, wf.CurrentStep)
		}
		if !wf.StartedAt.IsZero() {
			fmt.Fprintf(w, "Started:\t%s\n", wf.StartedAt.Local().Format(time.RFC3339))
		}
		if wf.CompletedAt != nil {
			fmt.Fprintf(w, "Completed:\t%s (%s)\n", wf.CompletedAt.Local().Format(time.RFC3339), wf.CompletedAt.Sub(wf.StartedAt).Round(time.Millisecond))
		}
		if wf.Error != "" {
			fmt.Fprintf(w, "Error:\t%s\n", red(wf.Error))
		}
		_ = w.Flush()
		if len(wf.Input) > 0 {
			in, _ := json.MarshalIndent(wf.Input, "", "  ")
			fmt.Printf("%s\n%s\n", bold("Input:"), in)
		}
		if wf.Result != nil {
			res, _ := json.MarshalIndent(wf.Result, "", "  ")
			fmt.Printf("%s\n%s\n", bold("Result:"), res)
		}
		return nil
	},
}

var workflowSignalCmd = &cobra.Command{
	Use:   "signal <run-id> <signal-name>",
	Short: "Send a signal to a workflow run",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, signalName := args[0], args[1]
		dataStr, _ := cmd.Flags().GetString("data")

		var data any
		if err := json.Unmarshal([]byte(dataStr), &data); err != nil {
			return fmt.Errorf("invalid --data JSON: %w", err)
		}
		payload := map[string]any{"signal": signalName, "data": data}
		if err := NewAPIClient().Post("/api/workflows/"+url.PathEscape(id)+"/signal", payload); err != nil {
			return fmt.Errorf("failed to send signal: %w", err)
		}
		success(fmt.Sprintf("Signal %s sent to %s", cyan(signalName), cyan(id)))
		return nil
	},
}

var workflowPauseCmd = &cobra.Command{
	Use:   "pause <run-id>",
	Short: "Pause a workflow run",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := NewAPIClient().Post("/api/workflows/"+url.PathEscape(args[0])+"/pause", nil); err != nil {
			return fmt.Errorf("failed to pause: %w", err)
		}
		success(fmt.Sprintf("Workflow %s paused", cyan(args[0])))
		return nil
	},
}

var workflowResumeCmd = &cobra.Command{
	Use:   "resume <run-id>",
	Short: "Resume a paused workflow run",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := NewAPIClient().Post("/api/workflows/"+url.PathEscape(args[0])+"/resume", nil); err != nil {
			return fmt.Errorf("failed to resume: %w", err)
		}
		success(fmt.Sprintf("Workflow %s resumed", cyan(args[0])))
		return nil
	},
}
