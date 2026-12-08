package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// stdin and stdout are swappable for tests.
var (
	stdin  io.Reader = os.Stdin
	stdout io.Writer = os.Stdout
)

func init() {
	rootCmd.AddCommand(toolsCmd)
	toolsCmd.PersistentFlags().Bool("json", false, "print raw JSON responses")

	toolsCmd.AddCommand(toolsSearchCmd, toolsDescribeCmd, toolsCallCmd, toolsBatchCmd, toolsRunCmd,
		toolsDefinitionsCmd, toolsCreateCmd, toolsUpdateCmd, toolsDeleteCmd, toolsTestCmd)

	toolsSearchCmd.Flags().IntP("limit", "n", 20, "maximum results")
	toolsCallCmd.Flags().String("args", "", "tool arguments as a JSON object")
	toolsCallCmd.Flags().String("args-file", "", "read tool arguments from a JSON file (- for stdin)")
	toolsRunCmd.Flags().Int("timeout", 0, "script timeout in milliseconds (server default 15000, max 60000)")
	toolsCreateCmd.Flags().StringP("file", "f", "", "tool definition JSON file (- for stdin)")
	_ = toolsCreateCmd.MarkFlagRequired("file")
	toolsUpdateCmd.Flags().StringP("file", "f", "", "tool definition JSON file (- for stdin)")
	_ = toolsUpdateCmd.MarkFlagRequired("file")
	toolsTestCmd.Flags().String("args", "", "test arguments as a JSON object")
}

var toolsCmd = &cobra.Command{
	Use:   "tools",
	Short: "Search, call and manage tools on a GoFlow server",
	Long: `Use a GoFlow server's tool hub (/api/tools): every GoFlow, custom and
upstream MCP tool behind one API. Tool names are "<source>.<tool>", for
example goflow.queue_stats or github.search_issues.

Custom tools (custom.<name>) are managed with definitions, create, update,
delete and test.`,
}

var toolsSearchCmd = &cobra.Command{
	Use:   "search [query]",
	Short: "Search tools (no query lists all)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		limit, _ := cmd.Flags().GetInt("limit")
		q := url.Values{}
		if len(args) > 0 {
			q.Set("q", args[0])
		}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		path := "/api/tools"
		if enc := q.Encode(); enc != "" {
			path += "?" + enc
		}
		var raw json.RawMessage
		if err := NewAPIClient().Get(path, &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		var res struct {
			Tools []struct {
				Name        string   `json:"name"`
				Description string   `json:"description"`
				Args        []string `json:"args"`
				ReadOnly    bool     `json:"read_only"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return fmt.Errorf("unexpected response: %w", err)
		}
		if len(res.Tools) == 0 {
			fmt.Fprintln(stdout, "No tools found.")
			return nil
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "TOOL\tARGS\tDESCRIPTION")
		for _, t := range res.Tools {
			name := t.Name
			if t.ReadOnly {
				name += " (ro)"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", name, strings.Join(t.Args, ","), oneLine(t.Description, 80))
		}
		return w.Flush()
	},
}

var toolsDescribeCmd = &cobra.Command{
	Use:   "describe <name...>",
	Short: "Show tools' full input schemas",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client := NewAPIClient()
		out := make([]json.RawMessage, 0, len(args))
		var errs []error
		for _, name := range args {
			var raw json.RawMessage
			if err := client.Get("/api/tools/"+url.PathEscape(name), &raw); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			out = append(out, raw)
		}
		if len(out) == 1 {
			if err := printJSON(out[0], !jsonOutput(cmd)); err != nil {
				return err
			}
		} else if len(out) > 1 {
			all, _ := json.Marshal(out)
			if err := printJSON(all, !jsonOutput(cmd)); err != nil {
				return err
			}
		}
		return errors.Join(errs...)
	},
}

var toolsCallCmd = &cobra.Command{
	Use:   "call <name>",
	Short: "Call one tool",
	Args:  cobra.ExactArgs(1),
	Example: `  goflow tools call goflow.queue_stats
  goflow tools call goflow.workflow_start --args '{"name":"refund","input":{"order_id":42}}'
  echo '{"q":"Acme"}' | goflow tools call crm.search_customers --args-file -`,
	RunE: func(cmd *cobra.Command, args []string) error {
		argsJSON, _ := cmd.Flags().GetString("args")
		argsFile, _ := cmd.Flags().GetString("args-file")
		body, err := toolArgs(argsJSON, argsFile)
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := NewAPIClient().PostWithResponse("/api/tools/"+url.PathEscape(args[0])+"/call", body, &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		var res struct {
			Output json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(raw, &res); err != nil || res.Output == nil {
			return printJSON(raw, true)
		}
		return printJSON(res.Output, true)
	},
}

var toolsBatchCmd = &cobra.Command{
	Use:   "batch <file.json|->",
	Short: "Run a batch of tool calls in one request",
	Long: `Run a batch request (see the Tool Hub guide): independent calls run in
parallel, {"$ref": "id.path"} chains outputs into inputs, "select" trims
outputs and "return" picks which results come back.`,
	Example: `  goflow tools batch calls.json
  cat calls.json | goflow tools batch -`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		data, err := readInput(args[0])
		if err != nil {
			return err
		}
		if err := requireJSONObject(data, "batch request"); err != nil {
			return err
		}
		var raw json.RawMessage
		if err := NewAPIClient().PostWithResponse("/api/tools/batch", json.RawMessage(data), &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		var res struct {
			Results []struct {
				ID         string          `json:"id"`
				Tool       string          `json:"tool"`
				OK         bool            `json:"ok"`
				Output     json.RawMessage `json:"output"`
				Error      string          `json:"error"`
				Skipped    bool            `json:"skipped"`
				Truncated  bool            `json:"truncated"`
				DurationMs int64           `json:"duration_ms"`
			} `json:"results"`
			DurationMs int64 `json:"duration_ms"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return printJSON(raw, true)
		}
		failed := 0
		for _, r := range res.Results {
			state := green("ok")
			switch {
			case r.Skipped:
				state, failed = yellow("skipped"), failed+1
			case !r.OK:
				state, failed = red("failed"), failed+1
			}
			extra := ""
			if r.Truncated {
				extra = " (truncated)"
			}
			fmt.Fprintf(stdout, "%s %s %s %dms%s\n", bold(r.ID), r.Tool, state, r.DurationMs, extra)
			if r.Error != "" {
				fmt.Fprintf(stdout, "  %s\n", red(r.Error))
			}
			if len(r.Output) > 0 {
				fmt.Fprintln(stdout, indent(prettyJSON(r.Output), "  "))
			}
		}
		fmt.Fprintf(stdout, "%d call(s) in %dms\n", len(res.Results), res.DurationMs)
		if failed > 0 {
			return fmt.Errorf("%d call(s) failed or were skipped", failed)
		}
		return nil
	},
}

var toolsRunCmd = &cobra.Command{
	Use:   "run <file.js|->",
	Short: "Run a code-mode JavaScript script against the tool API",
	Long: `Run JavaScript in the server's code-mode sandbox. Scripts call tools with
tools.<source>.<tool>(args), parallel([...]) and search(query), may use
await, and return a value. Only the returned value comes back.`,
	Example: `  echo 'return await tools.goflow.queue_stats({})' | goflow tools run -
  goflow tools run report.js --timeout 30000`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		code, err := readInput(args[0])
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(code)) == "" {
			return errors.New("script is empty")
		}
		timeout, _ := cmd.Flags().GetInt("timeout")
		body := map[string]any{"code": string(code)}
		client := NewAPIClient()
		if timeout > 0 {
			body["timeout_ms"] = timeout
			if need := time.Duration(timeout)*time.Millisecond + 15*time.Second; client.Client.Timeout < need {
				client.Client.Timeout = need
			}
		}
		var raw json.RawMessage
		if err := client.PostWithResponse("/api/tools/run", body, &raw); err != nil {
			return err
		}
		var res struct {
			Result     json.RawMessage `json:"result"`
			Logs       []string        `json:"logs"`
			Calls      int             `json:"calls"`
			Truncated  bool            `json:"truncated"`
			Error      string          `json:"error"`
			DurationMs int64           `json:"duration_ms"`
		}
		_ = json.Unmarshal(raw, &res)
		if jsonOutput(cmd) {
			if err := printJSON(raw, false); err != nil {
				return err
			}
		} else {
			for _, l := range res.Logs {
				fmt.Fprintln(os.Stderr, "log:", l)
			}
			if len(res.Result) > 0 {
				fmt.Fprintln(stdout, prettyJSON(res.Result))
			}
			note := ""
			if res.Truncated {
				note = " (truncated)"
			}
			fmt.Fprintf(os.Stderr, "%d tool call(s) in %dms%s\n", res.Calls, res.DurationMs, note)
		}
		if res.Error != "" {
			return fmt.Errorf("script error: %s", res.Error)
		}
		return nil
	},
}

var toolsDefinitionsCmd = &cobra.Command{
	Use:     "definitions",
	Aliases: []string{"defs"},
	Short:   "List custom tool definitions",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var raw json.RawMessage
		if err := NewAPIClient().Get("/api/tools/definitions", &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		var res struct {
			Tools []struct {
				Name        string    `json:"name"`
				Kind        string    `json:"kind"`
				Description string    `json:"description"`
				UpdatedAt   time.Time `json:"updated_at"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return printJSON(raw, true)
		}
		if len(res.Tools) == 0 {
			fmt.Fprintln(stdout, "No custom tools. Create one with: goflow tools create -f def.json")
			return nil
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tKIND\tUPDATED\tDESCRIPTION")
		for _, t := range res.Tools {
			fmt.Fprintf(w, "custom.%s\t%s\t%s\t%s\n", t.Name, t.Kind, t.UpdatedAt.Local().Format("2006-01-02 15:04"), oneLine(t.Description, 70))
		}
		return w.Flush()
	},
}

var toolsCreateCmd = &cobra.Command{
	Use:   "create -f def.json",
	Short: "Create a custom tool (HTTP or script)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		file, _ := cmd.Flags().GetString("file")
		def, err := readDefinition(file)
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := NewAPIClient().PostWithResponse("/api/tools/definitions", def, &raw); err != nil {
			return err
		}
		return reportDefinition(cmd, raw, "Created")
	},
}

var toolsUpdateCmd = &cobra.Command{
	Use:   "update <name> -f def.json",
	Short: "Replace a custom tool's definition",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		file, _ := cmd.Flags().GetString("file")
		def, err := readDefinition(file)
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := NewAPIClient().Put("/api/tools/definitions/"+url.PathEscape(customName(args[0])), def, &raw); err != nil {
			return err
		}
		return reportDefinition(cmd, raw, "Updated")
	},
}

var toolsDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a custom tool",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := customName(args[0])
		var raw json.RawMessage
		if err := NewAPIClient().Delete("/api/tools/definitions/"+url.PathEscape(name), &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		success("Deleted custom." + name)
		return nil
	},
}

var toolsTestCmd = &cobra.Command{
	Use:   "test <name>",
	Short: "Call a custom tool with test arguments",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		argsJSON, _ := cmd.Flags().GetString("args")
		body, err := toolArgs(argsJSON, "")
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if err := NewAPIClient().PostWithResponse("/api/tools/definitions/"+url.PathEscape(customName(args[0]))+"/test", body, &raw); err != nil {
			return err
		}
		if jsonOutput(cmd) {
			return printJSON(raw, false)
		}
		var res struct {
			Output json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(raw, &res); err != nil || res.Output == nil {
			return printJSON(raw, true)
		}
		return printJSON(res.Output, true)
	},
}

/* ───────────────────────── helpers ───────────────────────── */

func jsonOutput(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")
	return v
}

// printJSON writes data to stdout, indented when pretty is set.
func printJSON(data []byte, pretty bool) error {
	data = bytes.TrimSpace(data)
	if pretty {
		fmt.Fprintln(stdout, prettyJSON(data))
		return nil
	}
	_, err := fmt.Fprintln(stdout, string(data))
	return err
}

func prettyJSON(data []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, bytes.TrimSpace(data), "", "  "); err != nil {
		return string(data)
	}
	return buf.String()
}

func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// readInput reads a file, or stdin for "-".
func readInput(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(io.LimitReader(stdin, 8<<20))
	}
	return os.ReadFile(path)
}

func requireJSONObject(data []byte, what string) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("invalid %s JSON (must be an object): %w", what, err)
	}
	return nil
}

// toolArgs returns the arguments object from --args or --args-file ({} when neither).
func toolArgs(argsJSON, argsFile string) (json.RawMessage, error) {
	if argsJSON != "" && argsFile != "" {
		return nil, errors.New("use --args or --args-file, not both")
	}
	data := []byte(argsJSON)
	if argsFile != "" {
		var err error
		if data, err = readInput(argsFile); err != nil {
			return nil, err
		}
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return json.RawMessage(`{}`), nil
	}
	if err := requireJSONObject(data, "arguments"); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimSpace(data)), nil
}

func readDefinition(file string) (json.RawMessage, error) {
	data, err := readInput(file)
	if err != nil {
		return nil, err
	}
	if err := requireJSONObject(data, "tool definition"); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimSpace(data)), nil
}

// customName accepts "name" or "custom.name".
func customName(name string) string {
	return strings.TrimPrefix(name, "custom.")
}

func reportDefinition(cmd *cobra.Command, raw json.RawMessage, verb string) error {
	if jsonOutput(cmd) {
		return printJSON(raw, false)
	}
	var d struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(raw, &d)
	success(fmt.Sprintf("%s custom.%s (%s)", verb, d.Name, d.Kind))
	return nil
}
