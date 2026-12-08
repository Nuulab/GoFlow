package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(dlqCmd)
	rootCmd.AddCommand(queueCmd)
	rootCmd.AddCommand(eventsCmd)

	// DLQ sub-commands
	dlqCmd.AddCommand(dlqListCmd)
	dlqCmd.AddCommand(dlqRetryCmd)
	dlqCmd.AddCommand(dlqRetryAllCmd)
	dlqCmd.AddCommand(dlqPurgeCmd)

	// Queue sub-commands
	queueCmd.AddCommand(queueStatsCmd)

	// Events flags
	eventsCmd.Flags().StringP("job-id", "j", "", "filter by job ID")
	eventsCmd.Flags().BoolP("follow", "f", false, "follow new events")
	eventsCmd.Flags().IntP("tail", "n", 20, "number of recent events")
}

// ============ DLQ Commands ============

var dlqCmd = &cobra.Command{
	Use:   "dlq",
	Short: "Manage dead letter queue",
	Long:  `View and manage jobs in the dead letter queue.`,
}

var dlqListCmd = &cobra.Command{
	Use:   "list",
	Short: "List DLQ entries",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println(bold("💀 Dead Letter Queue"))
		fmt.Println()

		client := NewAPIClient()
		var entries []struct {
			IDString string    `json:"id"`
			JobName  string    `json:"name"`
			Error    string    `json:"error"`
			FailedAt time.Time `json:"failed_at"`
		}

		if err := client.Get("/api/queue/dlq", &entries); err != nil {
			return fmt.Errorf("failed to fetch DLQ: %w", err)
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "JOB ID\tTYPE\tERROR\tFAILED AT")
		fmt.Fprintln(w, "------\t----\t-----\t---------")

		for _, e := range entries {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
				red(e.IDString),
				e.JobName,
				e.Error,
				e.FailedAt.Format("15:04:05"),
			)
		}
		w.Flush()

		fmt.Println()
		fmt.Printf("Total: %s entries\n", red(fmt.Sprintf("%d", len(entries))))
		return nil
	},
}

var dlqRetryCmd = &cobra.Command{
	Use:   "retry <job-id>",
	Short: "Retry a DLQ entry",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		jobID := args[0]
		client := NewAPIClient()

		if err := client.Post(fmt.Sprintf("/api/queue/jobs/%s/retry", jobID), nil); err != nil {
			return fmt.Errorf("failed to retry job: %w", err)
		}

		success(fmt.Sprintf("Job %s moved back to queue", cyan(jobID)))
		return nil
	},
}

var dlqRetryAllCmd = &cobra.Command{
	Use:   "retry-all",
	Short: "Retry all DLQ entries",
	RunE: func(cmd *cobra.Command, args []string) error {
		client := NewAPIClient()
		var res struct {
			Count int `json:"count"`
		}
		if err := client.PostWithResponse("/api/queue/dlq/retry-all", nil, &res); err != nil {
			return fmt.Errorf("failed to retry DLQ entries: %w", err)
		}
		success(fmt.Sprintf("Re-queued %d DLQ entries", res.Count))
		return nil
	},
}

var dlqPurgeCmd = &cobra.Command{
	Use:   "purge",
	Short: "Remove all DLQ entries",
	RunE: func(cmd *cobra.Command, args []string) error {
		warn("This will permanently delete all DLQ entries.")
		fmt.Print("Continue? [y/N]: ")
		var response string
		fmt.Scanln(&response)
		if response == "y" || response == "Y" {
			client := NewAPIClient()
			if err := client.Post("/api/queue/dlq/purge", nil); err != nil {
				return fmt.Errorf("failed to purge: %w", err)
			}
			success("DLQ purged")
		} else {
			info("Cancelled")
		}
		return nil
	},
}

// ============ Queue Commands ============

var queueCmd = &cobra.Command{
	Use:   "queue",
	Short: "Queue operations",
}

var queueStatsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show queue statistics",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println(bold("📊 Queue Statistics"))
		fmt.Println()

		client := NewAPIClient()
		var stats struct {
			Pending      int64 `json:"pending"`
			Processing   int64 `json:"processing"`
			Completed24h int64 `json:"completed_24h"`
			Failed24h    int64 `json:"failed_24h"`
			DLQSize      int64 `json:"dlq_size"`
		}

		if err := client.Get("/api/queue/stats", &stats); err != nil {
			return fmt.Errorf("failed to fetch stats: %w", err)
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintf(w, "Pending Jobs:\t%s\n", cyan(fmt.Sprintf("%d", stats.Pending)))
		fmt.Fprintf(w, "Processing:\t%s\n", yellow(fmt.Sprintf("%d", stats.Processing)))
		fmt.Fprintf(w, "Completed (24h):\t%s\n", green(fmt.Sprintf("%d", stats.Completed24h)))
		fmt.Fprintf(w, "Failed (24h):\t%s\n", red(fmt.Sprintf("%d", stats.Failed24h)))
		fmt.Fprintf(w, "DLQ Size:\t%s\n", red(fmt.Sprintf("%d", stats.DLQSize)))
		w.Flush()
		return nil
	},
}

// ============ Events Commands ============

var eventsCmd = &cobra.Command{
	Use:   "events",
	Short: "View event log",
	RunE: func(cmd *cobra.Command, args []string) error {
		jobID, _ := cmd.Flags().GetString("job-id")
		tail, _ := cmd.Flags().GetInt("tail")
		follow, _ := cmd.Flags().GetBool("follow")

		fmt.Println(bold("📜 Event Log"))
		if jobID != "" {
			fmt.Printf("   Job: %s\n", cyan(jobID))
		}
		fmt.Println()

		client := NewAPIClient()
		type apiEvent struct {
			ID        string    `json:"id"`
			Timestamp time.Time `json:"timestamp"`
			Type      string    `json:"type"`
			JobID     string    `json:"job_id"`
			JobType   string    `json:"job_type"`
			WorkerID  string    `json:"worker_id"`
			Error     string    `json:"error"`
		}

		fetchAndPrint := func(seen map[string]bool) error {
			path := fmt.Sprintf("/api/events?limit=%d", tail)
			if jobID != "" {
				path += "&job_id=" + jobID
			}
			var events []apiEvent
			if err := client.Get(path, &events); err != nil {
				return err
			}
			for i := len(events) - 1; i >= 0; i-- {
				e := events[i]
				if seen[e.ID] {
					continue
				}
				seen[e.ID] = true

				typeColor := cyan
				if e.Type == "job.failed" || e.Error != "" {
					typeColor = red
				} else if e.Type == "job.completed" {
					typeColor = green
				}

				details := e.JobType
				if e.WorkerID != "" {
					details += " worker=" + e.WorkerID
				}
				if e.Error != "" {
					details += " error=" + e.Error
				}

				fmt.Printf("%s  %s  %s  %s\n",
					e.Timestamp.Format("15:04:05"),
					typeColor(e.Type),
					e.JobID,
					details,
				)
			}
			return nil
		}

		seen := make(map[string]bool)
		if err := fetchAndPrint(seen); err != nil {
			return fmt.Errorf("failed to fetch events: %w", err)
		}

		if follow {
			info("Following events... (Ctrl+C to exit)")
			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			ticker := time.NewTicker(1 * time.Second)
			defer ticker.Stop()

			for {
				select {
				case <-sigCh:
					return nil
				case <-ticker.C:
					_ = fetchAndPrint(seen)
				}
			}
		}
		return nil
	},
}
