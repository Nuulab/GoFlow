package cmd

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
	playbook "github.com/nuulab/goflow/playbooks/factory"
	"github.com/spf13/cobra"
)

// factoryAPI is the factory's REST prefix on a GoFlow server.
const factoryAPI = "/api/factory/v1"

func init() {
	rootCmd.AddCommand(factoryCmd)
	factoryCmd.PersistentFlags().Bool("json", false, "print raw JSON")

	factoryCmd.AddCommand(factoryInitCmd, factoryComponentsCmd, factoryVerifyCmd,
		factoryProjectCmd, factoryWorkOrderCmd, factoryMissionCmd,
		factoryApprovalsCmd, factoryApproveCmd, factoryRejectCmd,
		factoryTriggerCmd, factoryReleaseCmd, factoryOptimizeCmd)

	fl := factoryInitCmd.Flags()
	fl.StringSlice("with", nil, "components to wire, comma-separated, or \"all\" (default core,sandbox,console)")
	fl.String("module", "", "Go module path for the generated go.mod (default example.com/<dir>)")
	fl.Bool("simulated", false, "make the generated project simulated (scripted agents, no API key)")
	fl.String("goflow-version", "", "GoFlow version for the require line (default: this CLI's release, else a placeholder)")
	fl.String("replace", "", "add `replace github.com/nuulab/goflow => <path>` (a local GoFlow checkout)")
	fl.String("key", "", "project key in factory/project.json (default from the directory name)")
	fl.String("name", "", "project name in factory/project.json (default: the directory name)")
	fl.String("repo", "", "repository path in factory/project.json (default /tmp/goflow-factory-demo)")
	fl.String("execution-mode", "", "execution mode: pipeline (default), loop, swarm, or foreman")
	fl.String("delivery-mode", "", "delivery mode: tiered (default), pr, release, fleet, or dark")
	fl.StringSlice("features", nil, "factory features: harness, self-healing, self-improving, dark-ack, dark-t3, skip-review-stages")
	fl.String("db", "file", "database backend: file (default), memory, postgres, sqlite, mysql, or redis (dragonfly/valkey)")
	fl.Bool("force", false, "overwrite existing files")

	factoryVerifyCmd.Flags().String("key", "", "public key file: PEM, base64, or the JSON from GET "+factoryAPI+"/keys")
	factoryVerifyCmd.Flags().String("server", "", "verify with a factory server instead (default: --url)")
	factoryVerifyCmd.Flags().String("head", "", "the commit the receipt must be for")

	factoryProjectCmd.AddCommand(factoryProjectCreateCmd, factoryProjectListCmd)
	pf := factoryProjectCreateCmd.Flags()
	pf.StringP("file", "f", "", "project JSON (the body of POST "+factoryAPI+"/projects, e.g. factory/project.json)")
	pf.String("key", "", "project key, e.g. GF")
	pf.String("name", "", "project name")
	pf.String("description", "", "description")
	pf.String("repo", "", "repository: owner/name (GitHub) or a local path")
	pf.String("provider", "", "github or local (default: local for paths, else github)")
	pf.String("branch", "main", "default branch")
	pf.StringArray("check", nil, "required check as name=command (repeatable)")
	pf.StringSlice("shell-allow", nil, "executables agents may run, e.g. go,npm")
	pf.StringSlice("auto-merge-tiers", nil, "tiers that merge without a person (default t0,t1,t2)")
	pf.String("model", "", "model spec, e.g. anthropic/claude-opus-5-5")
	pf.Bool("simulated", false, "scripted agents, no API key")
	pf.String("execution-mode", "", "execution mode: pipeline (default), loop, swarm, or foreman")
	pf.String("delivery-mode", "", "delivery mode: tiered (default), pr, release, fleet, or dark")

	factoryWorkOrderCmd.AddCommand(factoryWOCreateCmd, factoryWOListCmd, factoryWOStartCmd)
	wf := factoryWOCreateCmd.Flags()
	wf.StringP("project", "p", "", "project id or key (required)")
	wf.StringP("title", "t", "", "title (required)")
	wf.StringP("description", "d", "", "description")
	wf.StringArrayP("criteria", "c", nil, "acceptance criterion (repeatable)")
	wf.String("tier", "", "risk tier t0..t3 (default t2)")
	wf.String("priority", "", "critical, high, normal or low")
	wf.StringArrayP("label", "l", nil, "label (repeatable)")
	wf.String("status", "", "initial status: new, approved (default) or ready")
	wf.String("execution-mode", "", "override project execution mode: pipeline, loop, swarm, or foreman")
	wf.String("created-by", "", "who asked for it (default $GOFLOW_USER or $USER)")
	_ = factoryWOCreateCmd.MarkFlagRequired("project")
	_ = factoryWOCreateCmd.MarkFlagRequired("title")
	factoryWOListCmd.Flags().StringP("project", "p", "", "project id or key (required)")
	factoryWOListCmd.Flags().StringP("status", "s", "", "status filter (comma-separated)")
	factoryWOListCmd.Flags().StringP("query", "q", "", "search key, title, description and labels")
	_ = factoryWOListCmd.MarkFlagRequired("project")
	factoryWOStartCmd.Flags().Bool("watch", false, "watch the mission until it needs a person or ends")

	factoryMissionCmd.AddCommand(factoryMissionListCmd, factoryMissionShowCmd, factoryMissionWatchCmd)
	mf := factoryMissionListCmd.Flags()
	mf.StringP("project", "p", "", "project id or key")
	mf.String("work-order", "", "work order id or key")
	mf.StringP("status", "s", "", "status filter (comma-separated)")
	wa := factoryMissionWatchCmd.Flags()
	wa.StringP("project", "p", "", "watch every event of a project (id or key)")
	wa.Bool("follow", false, "keep streaming after the mission ends or needs a person")

	factoryApprovalsCmd.Flags().StringP("status", "s", "pending", "pending, approved, rejected, cancelled or \"\" for all")
	for _, c := range []*cobra.Command{factoryApproveCmd, factoryRejectCmd} {
		c.Flags().String("by", "", "the person deciding (default $GOFLOW_USER or $USER)")
		c.Flags().StringP("comment", "m", "", "comment")
	}

	factoryTriggerCmd.AddCommand(factoryTriggerCreateCmd, factoryTriggerListCmd, factoryTriggerIngestCmd)
	tf := factoryTriggerCreateCmd.Flags()
	tf.StringP("project", "p", "", "project id or key (required)")
	tf.String("name", "", "trigger rule name")
	tf.String("kind", "ci_failure", "ci_failure, error_log, security_alert, sentinel_alert, or custom")
	tf.String("execution-mode", "loop", "execution mode for self-healing missions: loop, swarm, foreman, or pipeline")
	tf.String("tier", "t2", "risk tier for generated work orders")
	tf.String("branch", "", "optional branch prefix filter")
	_ = factoryTriggerCreateCmd.MarkFlagRequired("project")
	factoryTriggerListCmd.Flags().StringP("project", "p", "", "project id or key (required)")
	_ = factoryTriggerListCmd.MarkFlagRequired("project")
	ing := factoryTriggerIngestCmd.Flags()
	ing.StringP("project", "p", "", "project id or key (required)")
	ing.String("kind", "ci_failure", "event kind")
	ing.StringP("title", "t", "", "event title (required)")
	ing.String("logs", "", "failure logs or stack trace")
	ing.String("branch", "", "git branch")
	_ = factoryTriggerIngestCmd.MarkFlagRequired("project")
	_ = factoryTriggerIngestCmd.MarkFlagRequired("title")

	factoryReleaseCmd.AddCommand(factoryReleaseCreateCmd, factoryReleaseStartCmd, factoryReleaseAssembleCmd, factoryReleaseApproveCmd)
	rf := factoryReleaseCreateCmd.Flags()
	rf.StringP("project", "p", "", "project id or key (required)")
	rf.StringP("name", "n", "", "release name (required)")
	rf.StringSlice("wo", nil, "work order ids or keys (required)")
	rf.String("staging-url", "", "optional staging environment URL")
	_ = factoryReleaseCreateCmd.MarkFlagRequired("project")
	_ = factoryReleaseCreateCmd.MarkFlagRequired("name")
	_ = factoryReleaseCreateCmd.MarkFlagRequired("wo")
	factoryReleaseApproveCmd.Flags().String("by", "", "the person approving (default $GOFLOW_USER or $USER)")
	factoryReleaseApproveCmd.Flags().StringP("comment", "m", "", "approval comment")

	factoryOptimizeCmd.AddCommand(factoryOptimizeTelemetryCmd, factoryOptimizeProposeCmd, factoryOptimizeApplyCmd, factoryOptimizeRollbackCmd)
	factoryOptimizeTelemetryCmd.Flags().StringP("project", "p", "", "project id or key (required)")
	_ = factoryOptimizeTelemetryCmd.MarkFlagRequired("project")
	factoryOptimizeProposeCmd.Flags().StringP("project", "p", "", "project id or key (required)")
	_ = factoryOptimizeProposeCmd.MarkFlagRequired("project")
}

var factoryCmd = &cobra.Command{
	Use:   "factory",
	Short: "GoFlow Factory: scaffold, run and drive a software factory",
	Long: `GoFlow Factory turns approved work orders into merged, tested and reviewed
code: a mission of agents plans, builds, validates and reviews the change, the
QA gate signs a receipt for the exact head commit, and the merge decision
merges by risk tier (t0-t2 on the receipt, t3 after one person's review).
GoFlow Factory is made by Nuulab (nuulab.com).

  goflow factory components                    the catalogue and its status
  goflow factory init my-factory --simulated   scaffold a factory project
  goflow factory work-order create …           drive a running factory
                                               (--url, --api-key)`,
}

/* ───────────────────────── init, components ───────────────────────── */

var factoryInitCmd = &cobra.Command{
	Use:   "init <dir>",
	Short: "Scaffold a factory project wired with the components you pick",
	Long: `Scaffold a factory project in <dir>: the factory/ folder (policy, check
catalogue, model registry, skills, hooks, evals), a go.mod requiring GoFlow,
a main.go that wires exactly the selected components, a Dockerfile, a
docker-compose.yml and a README with next steps.

main.go wires the server-side components; side services (modelgw,
sentinel, runner, egress, laya) go into the compose file under the "planes"
profile, and libraries are listed in main.go for your own code to import.`,
	Example: `  goflow factory init my-factory --simulated
  goflow factory init my-factory --with core,sandbox,trace --module github.com/acme/factory
  goflow factory init my-factory --with all`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		fl := cmd.Flags()
		with, _ := fl.GetStringSlice("with")
		opts := playbook.Options{With: with}
		opts.Module, _ = fl.GetString("module")
		opts.Simulated, _ = fl.GetBool("simulated")
		opts.GoFlowVersion, _ = fl.GetString("goflow-version")
		opts.Replace, _ = fl.GetString("replace")
		opts.ProjectKey, _ = fl.GetString("key")
		opts.ProjectName, _ = fl.GetString("name")
		opts.RepoPath, _ = fl.GetString("repo")
		em, _ := fl.GetString("execution-mode")
		opts.ExecutionMode = factory.ExecutionMode(em)
		dm, _ := fl.GetString("delivery-mode")
		opts.DeliveryMode = factory.DeliveryMode(dm)
		opts.Features, _ = fl.GetStringSlice("features")
		opts.Database, _ = fl.GetString("db")
		opts.Force, _ = fl.GetBool("force")
		if opts.GoFlowVersion == "" {
			if v := buildVersion(); strings.HasPrefix(v, "v") {
				opts.GoFlowVersion = v
			}
		}
		res, err := playbook.Write(args[0], opts)
		if err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(res)
		}
		fmt.Fprintf(stdout, "%s Scaffolded %s (%d files, module %s)\n", green("✓"), res.Dir, len(res.Files), res.Module)
		for _, c := range res.Components {
			mark := green("built ")
			if !c.Built() {
				mark = yellow("coming")
			}
			fmt.Fprintf(stdout, "  %s  %-12s %s\n", mark, c.ID, c.Package)
		}
		fmt.Fprintln(stdout, "\nNext:")
		fmt.Fprintf(stdout, "  cd %s\n", args[0])
		if opts.Replace == "" {
			v := opts.GoFlowVersion
			if v == "" {
				v = "latest"
			}
			fmt.Fprintf(stdout, "  go get github.com/nuulab/goflow@%s && go mod tidy\n", v)
		} else {
			fmt.Fprintln(stdout, "  go mod tidy")
		}
		fmt.Fprintln(stdout, "  go run .                     # then follow README.md")
		return nil
	},
}

var factoryComponentsCmd = &cobra.Command{
	Use:   "components",
	Short: "List every factory component, what it does, and its status",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		comps := playbook.Components()
		if factoryJSONOut(cmd) {
			return factoryJSON(comps)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tSTATUS\tSTAGE\tPACKAGE\tBINARY\tSUMMARY")
		plane := playbook.Plane("")
		for _, c := range comps {
			if c.Plane != plane {
				plane = c.Plane
				fmt.Fprintf(w, "\t\t\t%s\t\t\n", bold("— "+string(plane)+" plane —"))
			}
			status := green(string(c.Status))
			if !c.Built() {
				status = yellow(string(c.Status))
			}
			bins := strings.Join(c.Binaries, ",")
			if bins == "" {
				bins = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\n", c.ID, status, c.Stage,
				strings.TrimPrefix(c.Package, "github.com/nuulab/goflow/"), bins, c.Summary)
		}
		return w.Flush()
	},
}

/* ───────────────────────── verify-receipt ───────────────────────── */

var factoryVerifyCmd = &cobra.Command{
	Use:   "verify-receipt <file>",
	Short: "Verify a QA receipt offline with a public key, or with a factory server",
	Long: `Verify a signed QA receipt (the JSON of GET /api/factory/v1/receipts/{id}).

With --key, it is verified offline: the key id is recomputed from the public
key, then the Ed25519 signature over the canonical statement is checked, then
(with --head) that the receipt is for exactly that commit. Without --key, the
receipt is sent to a factory server's /receipts/verify (--server, else --url).

Exits non-zero when the receipt is not valid. Use "-" to read stdin.`,
	Example: `  curl -s localhost:8080/api/factory/v1/keys > key.json
  goflow factory verify-receipt receipt.json --key key.json --head $(git rev-parse HEAD)
  goflow factory verify-receipt receipt.json --server https://factory.example.com`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		data, err := readInput(args[0])
		if err != nil {
			return err
		}
		var rec factory.Receipt
		if err := json.Unmarshal(data, &rec); err != nil {
			return fmt.Errorf("%s is not a receipt: %w", args[0], err)
		}
		head, _ := cmd.Flags().GetString("head")
		keyFile, _ := cmd.Flags().GetString("key")
		var res factory.VerifyResult
		if keyFile != "" {
			kdata, err := os.ReadFile(keyFile)
			if err != nil {
				return err
			}
			pub, err := parsePublicKey(kdata)
			if err != nil {
				return fmt.Errorf("%s: %w", keyFile, err)
			}
			res = verifyOffline(&rec, pub, head)
		} else {
			client := NewAPIClient()
			if server, _ := cmd.Flags().GetString("server"); server != "" {
				client.BaseURL = strings.TrimRight(server, "/")
			}
			body := map[string]any{"receipt": json.RawMessage(data), "head_sha": head}
			if err := client.PostWithResponse(factoryAPI+"/receipts/verify", body, &res); err != nil {
				return err
			}
		}
		if factoryJSONOut(cmd) {
			if err := factoryJSON(res); err != nil {
				return err
			}
		} else if res.Valid {
			fmt.Fprintf(stdout, "%s valid: %s\n", green("✓"), res.Reason)
			fmt.Fprintf(stdout, "  receipt %s  verdict %s  head %s  checks %d\n", rec.ID, rec.Verdict, rec.HeadSHA, len(rec.Checks))
		}
		if !res.Valid {
			return fmt.Errorf("receipt is not valid: %s", res.Reason)
		}
		return nil
	},
}

func verifyOffline(r *factory.Receipt, pub ed25519.PublicKey, head string) factory.VerifyResult {
	if err := factory.VerifyReceipt(r, pub); err != nil {
		return factory.VerifyResult{Reason: err.Error()}
	}
	if head != "" {
		if !strings.EqualFold(r.HeadSHA, head) {
			return factory.VerifyResult{Reason: fmt.Sprintf("%v: receipt is for %s, the head is %s", factory.ErrReceiptStale, r.HeadSHA, head)}
		}
		return factory.VerifyResult{Valid: true, Reason: fmt.Sprintf("signature verified with %s; the receipt is for head %s", r.KeyID, head)}
	}
	return factory.VerifyResult{Valid: true, Reason: fmt.Sprintf("signature verified with %s; valid only for head %s", r.KeyID, r.HeadSHA)}
}

// parsePublicKey accepts the JSON of GET /keys, a PKIX PEM block, or the raw
// 32-byte key in base64.
func parsePublicKey(data []byte) (ed25519.PublicKey, error) {
	text := strings.TrimSpace(string(data))
	if strings.HasPrefix(text, "{") {
		var info factory.KeyInfo
		if err := json.Unmarshal(data, &info); err != nil {
			return nil, err
		}
		if info.PublicKey != "" {
			text = info.PublicKey
		} else {
			text = info.PEM
		}
	}
	if block, _ := pem.Decode([]byte(text)); block != nil {
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		pub, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("the PEM key is not Ed25519")
		}
		return pub, nil
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("want the /keys JSON, a PEM public key, or a base64 Ed25519 key")
	}
	return ed25519.PublicKey(raw), nil
}

/* ───────────────────────── projects ───────────────────────── */

var factoryProjectCmd = &cobra.Command{Use: "project", Short: "Create and list factory projects"}

var factoryProjectCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a project from a JSON file or flags",
	Example: `  goflow factory project create --file factory/project.json
  goflow factory project create --key GF --name Demo --repo /tmp/demo --simulated --check readme="test -f README.md"
  goflow factory project create --key APP --name App --repo acme/app --check test="go test ./..." --shell-allow go`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		fl := cmd.Flags()
		var body any
		if file, _ := fl.GetString("file"); file != "" {
			data, err := readInput(file)
			if err != nil {
				return err
			}
			if !json.Valid(data) {
				return fmt.Errorf("%s is not valid JSON", file)
			}
			body = json.RawMessage(data)
		} else {
			in, err := projectFromFlags(cmd)
			if err != nil {
				return err
			}
			body = in
		}
		var p factory.Project
		if err := NewAPIClient().PostWithResponse(factoryAPI+"/projects", body, &p); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(p)
		}
		fmt.Fprintf(stdout, "%s Created project %s (%s) on %s\n", green("✓"), bold(p.Key), p.ID, p.Repo.FullName())
		return nil
	},
}

func projectFromFlags(cmd *cobra.Command) (*factory.ProjectInput, error) {
	fl := cmd.Flags()
	str := func(name string) string { v, _ := fl.GetString(name); return strings.TrimSpace(v) }
	in := &factory.ProjectInput{Key: str("key"), Name: str("name"), Description: str("description")}
	repo := str("repo")
	if in.Key == "" || in.Name == "" || repo == "" {
		return nil, errors.New("--key, --name and --repo are required (or use --file)")
	}
	provider := factory.RepoProvider(str("provider"))
	if provider == "" {
		provider = factory.ProviderGitHub
		if strings.HasPrefix(repo, "/") || strings.HasPrefix(repo, ".") || strings.HasPrefix(repo, "~") || strings.Count(repo, "/") != 1 {
			provider = factory.ProviderLocal
		}
	}
	in.Repo = factory.Repo{Provider: provider, DefaultBranch: str("branch")}
	if provider == factory.ProviderGitHub {
		owner, name, ok := strings.Cut(repo, "/")
		if !ok {
			return nil, fmt.Errorf("--repo %q: want owner/name for GitHub", repo)
		}
		in.Repo.Owner, in.Repo.Name = owner, name
	} else {
		in.Repo.Path = repo
	}
	s := &factory.ProjectSettings{ShellAllow: []string{}}
	checks, _ := fl.GetStringArray("check")
	for _, c := range checks {
		name, command, ok := strings.Cut(c, "=")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(command) == "" {
			return nil, fmt.Errorf("--check %q: want name=command", c)
		}
		s.Checks = append(s.Checks, factory.Check{Name: strings.TrimSpace(name), Command: strings.TrimSpace(command)})
	}
	if v, _ := fl.GetStringSlice("shell-allow"); len(v) > 0 {
		s.ShellAllow = v
	}
	tiers, _ := fl.GetStringSlice("auto-merge-tiers")
	for _, t := range tiers {
		s.AutoMergeTiers = append(s.AutoMergeTiers, factory.RiskTier(strings.TrimSpace(t)))
	}
	s.Model = str("model")
	s.Simulated, _ = fl.GetBool("simulated")
	s.ExecutionMode = factory.ExecutionMode(str("execution-mode"))
	s.DeliveryMode = factory.DeliveryMode(str("delivery-mode"))
	in.Settings = s
	return in, nil
}

var factoryProjectListCmd = &cobra.Command{
	Use:   "list",
	Short: "List projects",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ps, err := listProjects(NewAPIClient())
		if err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(ps)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tNAME\tREPO\tCHECKS\tSIMULATED\tID")
		for _, p := range ps {
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%v\t%s\n", p.Key, p.Name, p.Repo.FullName(), len(p.Settings.Checks), p.Settings.Simulated, p.ID)
		}
		return w.Flush()
	},
}

func listProjects(c *APIClient) ([]factory.Project, error) {
	var out struct {
		Projects []factory.Project `json:"projects"`
	}
	if err := c.Get(factoryAPI+"/projects", &out); err != nil {
		return nil, err
	}
	return out.Projects, nil
}

var (
	reProjectKey   = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	reWorkOrderKey = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[0-9]+$`)
	reMissionKey   = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-M[0-9]+$`)
)

// resolveProject turns a project key into its id; anything else is an id.
func resolveProject(c *APIClient, ref string) (string, error) {
	if !reProjectKey.MatchString(ref) {
		return ref, nil
	}
	ps, err := listProjects(c)
	if err != nil {
		return "", err
	}
	for _, p := range ps {
		if p.Key == ref {
			return p.ID, nil
		}
	}
	return "", fmt.Errorf("no project with key %s", ref)
}

// resolveWorkOrder turns a work order key (GF-12) into its id.
func resolveWorkOrder(c *APIClient, ref string) (string, error) {
	if !reWorkOrderKey.MatchString(ref) {
		return ref, nil
	}
	pid, err := resolveProject(c, ref[:strings.LastIndex(ref, "-")])
	if err != nil {
		return "", err
	}
	wos, err := listWorkOrders(c, pid, "", ref)
	if err != nil {
		return "", err
	}
	for _, wo := range wos {
		if wo.Key == ref {
			return wo.ID, nil
		}
	}
	return "", fmt.Errorf("no work order with key %s", ref)
}

// resolveMission turns a mission key (GF-M3) into its id.
func resolveMission(c *APIClient, ref string) (string, error) {
	if !reMissionKey.MatchString(ref) {
		return ref, nil
	}
	ms, err := listMissions(c, url.Values{})
	if err != nil {
		return "", err
	}
	for _, m := range ms {
		if m.Key == ref {
			return m.ID, nil
		}
	}
	return "", fmt.Errorf("no mission with key %s", ref)
}

/* ───────────────────────── work orders ───────────────────────── */

var factoryWorkOrderCmd = &cobra.Command{Use: "work-order", Aliases: []string{"wo"}, Short: "Create, list and start work orders"}

var factoryWOCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a work order",
	Example: `  goflow factory work-order create -p GF -t "Add a status page" \
    -c "The page shows the build status" -c "The page links to the README" --tier t1`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		fl := cmd.Flags()
		c := NewAPIClient()
		project, _ := fl.GetString("project")
		pid, err := resolveProject(c, project)
		if err != nil {
			return err
		}
		in := factory.WorkOrderInput{}
		in.Title, _ = fl.GetString("title")
		in.Description, _ = fl.GetString("description")
		in.AcceptanceCriteria, _ = fl.GetStringArray("criteria")
		in.Labels, _ = fl.GetStringArray("label")
		tier, _ := fl.GetString("tier")
		in.RiskTier = factory.RiskTier(tier)
		prio, _ := fl.GetString("priority")
		in.Priority = factory.Priority(prio)
		status, _ := fl.GetString("status")
		in.Status = factory.WorkOrderStatus(status)
		execMode, _ := fl.GetString("execution-mode")
		in.ExecutionMode = factory.ExecutionMode(execMode)
		in.CreatedBy, _ = fl.GetString("created-by")
		if in.CreatedBy == "" {
			in.CreatedBy = currentUser()
		}
		var wo factory.WorkOrder
		if err := c.PostWithResponse(factoryAPI+"/projects/"+url.PathEscape(pid)+"/work-orders", in, &wo); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(wo)
		}
		fmt.Fprintf(stdout, "%s Created work order %s (%s) tier %s, %s\n", green("✓"), bold(wo.Key), wo.ID, wo.RiskTier, wo.Status)
		fmt.Fprintf(stdout, "  start it: goflow factory work-order start %s\n", wo.Key)
		return nil
	},
}

func listWorkOrders(c *APIClient, projectID, status, q string) ([]factory.WorkOrder, error) {
	v := url.Values{}
	if status != "" {
		v.Set("status", status)
	}
	if q != "" {
		v.Set("q", q)
	}
	path := factoryAPI + "/projects/" + url.PathEscape(projectID) + "/work-orders"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out struct {
		WorkOrders []factory.WorkOrder `json:"work_orders"`
	}
	if err := c.Get(path, &out); err != nil {
		return nil, err
	}
	return out.WorkOrders, nil
}

var factoryWOListCmd = &cobra.Command{
	Use:   "list",
	Short: "List a project's work orders",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		c := NewAPIClient()
		project, _ := cmd.Flags().GetString("project")
		pid, err := resolveProject(c, project)
		if err != nil {
			return err
		}
		status, _ := cmd.Flags().GetString("status")
		q, _ := cmd.Flags().GetString("query")
		wos, err := listWorkOrders(c, pid, status, q)
		if err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(wos)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tSTATUS\tTIER\tTITLE\tMISSIONS\tID")
		for _, wo := range wos {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", wo.Key, wo.Status, wo.RiskTier, wo.Title, len(wo.MissionIDs), wo.ID)
		}
		return w.Flush()
	},
}

var factoryWOStartCmd = &cobra.Command{
	Use:   "start <work-order>",
	Short: "Start a mission for a work order (id or key)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := NewAPIClient()
		id, err := resolveWorkOrder(c, args[0])
		if err != nil {
			return err
		}
		var out struct {
			Mission factory.Mission `json:"mission"`
		}
		if err := c.PostWithResponse(factoryAPI+"/work-orders/"+url.PathEscape(id)+"/start", nil, &out); err != nil {
			return err
		}
		m := out.Mission
		if factoryJSONOut(cmd) {
			if err := factoryJSON(m); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(stdout, "%s Started mission %s (%s) on %s\n", green("✓"), bold(m.Key), m.ID, m.Branch)
		}
		if w, _ := cmd.Flags().GetBool("watch"); w {
			return watchEvents(cmd.Context(), c, url.Values{"mission_id": {m.ID}}, m.ID, false, factoryJSONOut(cmd))
		}
		if !factoryJSONOut(cmd) {
			fmt.Fprintf(stdout, "  watch it: goflow factory mission watch %s\n", m.Key)
		}
		return nil
	},
}

/* ───────────────────────── missions ───────────────────────── */

var factoryMissionCmd = &cobra.Command{Use: "mission", Short: "List, show and watch missions"}

func listMissions(c *APIClient, v url.Values) ([]factory.Mission, error) {
	path := factoryAPI + "/missions"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out struct {
		Missions []factory.Mission `json:"missions"`
	}
	if err := c.Get(path, &out); err != nil {
		return nil, err
	}
	return out.Missions, nil
}

var factoryMissionListCmd = &cobra.Command{
	Use:   "list",
	Short: "List missions, newest first",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		c := NewAPIClient()
		v := url.Values{}
		if p, _ := cmd.Flags().GetString("project"); p != "" {
			id, err := resolveProject(c, p)
			if err != nil {
				return err
			}
			v.Set("project_id", id)
		}
		if wo, _ := cmd.Flags().GetString("work-order"); wo != "" {
			id, err := resolveWorkOrder(c, wo)
			if err != nil {
				return err
			}
			v.Set("work_order_id", id)
		}
		if s, _ := cmd.Flags().GetString("status"); s != "" {
			v.Set("status", s)
		}
		ms, err := listMissions(c, v)
		if err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(ms)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tSTATUS\tTIER\tSTAGE\tBRANCH\tHEAD\tID")
		for _, m := range ms {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", m.Key, colorStatus(string(m.Status)), m.RiskTier, currentStage(&m), m.Branch, shortSHA(m.HeadSHA), m.ID)
		}
		return w.Flush()
	},
}

var factoryMissionShowCmd = &cobra.Command{
	Use:   "show <mission>",
	Short: "Show a mission (id or key): stages, receipt and merge decision",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := NewAPIClient()
		id, err := resolveMission(c, args[0])
		if err != nil {
			return err
		}
		var m factory.Mission
		if err := c.Get(factoryAPI+"/missions/"+url.PathEscape(id), &m); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(m)
		}
		printMission(&m)
		return nil
	},
}

func printMission(m *factory.Mission) {
	fmt.Fprintf(stdout, "%s  %s  tier %s  attempt %d  qa failures %d\n", bold(m.Key), colorStatus(string(m.Status)), m.RiskTier, m.Attempt, m.QAFailures)
	if m.BlockedReason != "" {
		fmt.Fprintf(stdout, "  blocked: %s\n", red(m.BlockedReason))
	}
	fmt.Fprintf(stdout, "  branch %s  base %s  head %s\n", m.Branch, shortSHA(m.BaseSHA), shortSHA(m.HeadSHA))
	if m.PR != nil {
		fmt.Fprintf(stdout, "  pull request #%d %s\n", m.PR.Number, m.PR.URL)
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  STAGE\tSTATUS\tROLE\tATTEMPTS\tSUMMARY")
	for _, s := range m.Stages {
		summary := s.Summary
		if s.Error != "" {
			summary = s.Error
		}
		if len(summary) > 80 {
			summary = summary[:77] + "..."
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%d\t%s\n", s.Name, colorStatus(string(s.Status)), s.Role, s.Attempts, summary)
	}
	_ = w.Flush()
	if m.ReceiptID != "" {
		fmt.Fprintf(stdout, "  receipt %s\n", m.ReceiptID)
	}
	if d := m.MergeDecision; d != nil {
		fmt.Fprintf(stdout, "  merge decision %s: %s\n", colorStatus(string(d.Decision)), d.Reason)
	}
	if m.MergeSHA != "" {
		fmt.Fprintf(stdout, "  merged as %s\n", shortSHA(m.MergeSHA))
	}
	if m.TraceID != "" {
		fmt.Fprintf(stdout, "  trace %s\n", m.TraceID)
	}
	fmt.Fprintf(stdout, "  tokens in %d out %d\n", m.Usage.TokensIn, m.Usage.TokensOut)
}

var factoryMissionWatchCmd = &cobra.Command{
	Use:   "watch [mission]",
	Short: "Stream a mission's events (SSE) until it ends or needs a person",
	Long: `Stream factory events from GET /api/factory/v1/events. With a mission (id or
key), it prints the mission's current state, then each change, and exits when
the mission is merged, cancelled, blocked or awaiting a person's review
(--follow keeps streaming). With --project, it streams every event of the
project until interrupted.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c := NewAPIClient()
		v := url.Values{}
		missionID := ""
		if len(args) == 1 {
			id, err := resolveMission(c, args[0])
			if err != nil {
				return err
			}
			missionID = id
			v.Set("mission_id", id)
		}
		if p, _ := cmd.Flags().GetString("project"); p != "" {
			id, err := resolveProject(c, p)
			if err != nil {
				return err
			}
			v.Set("project_id", id)
		}
		if len(v) == 0 {
			return errors.New("name a mission or --project")
		}
		follow, _ := cmd.Flags().GetBool("follow")
		return watchEvents(cmd.Context(), c, v, missionID, follow, factoryJSONOut(cmd))
	},
}

// needsPerson reports whether the watch of one mission is over: the mission
// ended, or nothing happens until a person acts.
func needsPerson(s factory.MissionStatus) bool {
	switch s {
	case factory.MissionMerged, factory.MissionCancelled, factory.MissionBlocked,
		factory.MissionAwaitingReview, factory.MissionChangesRequested:
		return true
	}
	return false
}

func watchEvents(ctx context.Context, c *APIClient, v url.Values, missionID string, follow, raw bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+factoryAPI+"/events?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	// The stream has no deadline; the client's timeout is for requests.
	resp, err := (&http.Client{Transport: c.Client.Transport}).Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach GoFlow at %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return parseAPIError(resp)
	}

	// Subscribed: now read the current state, so no change is missed.
	if missionID != "" {
		var m factory.Mission
		if err := c.Get(factoryAPI+"/missions/"+url.PathEscape(missionID), &m); err != nil {
			return err
		}
		if !raw {
			printMissionLine(time.Now(), "mission.current", &m)
		}
		if !follow && needsPerson(m.Status) {
			return watchDone(&m, raw)
		}
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if rest, ok := strings.CutPrefix(line, "data:"); ok {
			data.WriteString(strings.TrimPrefix(rest, " "))
			continue
		}
		if line != "" || data.Len() == 0 {
			continue
		}
		payload := data.String()
		data.Reset()
		var e factory.Event
		if err := json.Unmarshal([]byte(payload), &e); err != nil {
			continue
		}
		if raw {
			fmt.Fprintln(stdout, payload)
		}
		var m *factory.Mission
		if e.Type == factory.EventMissionCreated || e.Type == factory.EventMissionUpdated {
			body, _ := json.Marshal(e.Data)
			m = &factory.Mission{}
			if json.Unmarshal(body, m) != nil {
				m = nil
			}
		}
		if !raw {
			if m != nil {
				printMissionLine(e.At, e.Type, m)
			} else {
				printEventLine(e)
			}
		}
		if m != nil && missionID != "" && m.ID == missionID && !follow && needsPerson(m.Status) {
			return watchDone(m, raw)
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func watchDone(m *factory.Mission, raw bool) error {
	if raw {
		return nil
	}
	switch m.Status {
	case factory.MissionMerged:
		fmt.Fprintf(stdout, "%s %s merged as %s\n", green("✓"), m.Key, shortSHA(m.MergeSHA))
	case factory.MissionAwaitingReview:
		fmt.Fprintf(stdout, "%s %s waits for one person's review: goflow factory approvals, then goflow factory approve <id>\n", yellow("⏸"), m.Key)
	case factory.MissionBlocked:
		fmt.Fprintf(stdout, "%s %s is blocked: %s\n", red("✗"), m.Key, m.BlockedReason)
	default:
		fmt.Fprintf(stdout, "%s %s is %s\n", yellow("•"), m.Key, m.Status)
	}
	return nil
}

func printMissionLine(at time.Time, typ string, m *factory.Mission) {
	fmt.Fprintf(stdout, "%s  %-18s %s  %s  stage %s\n", at.Local().Format("15:04:05"), typ, m.Key, colorStatus(string(m.Status)), currentStage(m))
}

func printEventLine(e factory.Event) {
	detail := ""
	if mm, ok := e.Data.(map[string]any); ok {
		for _, k := range []string{"key", "decision", "verdict", "status"} {
			if s, ok := mm[k].(string); ok && s != "" {
				detail += " " + k + "=" + s
			}
		}
	}
	fmt.Fprintf(stdout, "%s  %-18s%s\n", e.At.Local().Format("15:04:05"), e.Type, detail)
}

func currentStage(m *factory.Mission) string {
	last := "-"
	for _, s := range m.Stages {
		switch s.Status {
		case factory.StagePending:
			continue
		}
		last = s.Name + ":" + string(s.Status)
	}
	return last
}

/* ───────────────────────── approvals ───────────────────────── */

var factoryApprovalsCmd = &cobra.Command{
	Use:   "approvals",
	Short: "List approvals (t3 reviews); pending by default",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		status, _ := cmd.Flags().GetString("status")
		path := factoryAPI + "/approvals"
		if status != "" {
			path += "?status=" + url.QueryEscape(status)
		}
		var out struct {
			Approvals []factory.Approval `json:"approvals"`
		}
		if err := NewAPIClient().Get(path, &out); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(out.Approvals)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tKIND\tSTATUS\tMISSION\tHEAD\tRECEIPT\tDECIDED BY")
		for _, a := range out.Approvals {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.ID, a.Kind, colorStatus(string(a.Status)), a.MissionID, shortSHA(a.HeadSHA), a.ReceiptID, a.DecidedBy)
		}
		return w.Flush()
	},
}

var factoryApproveCmd = &cobra.Command{
	Use:   "approve <approval-id>",
	Short: "Approve a t3 review as a person (after reading the receipt and the diff)",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return decideApproval(cmd, args[0], "approve") },
}

var factoryRejectCmd = &cobra.Command{
	Use:   "reject <approval-id>",
	Short: "Reject a t3 review; the mission goes to changes_requested",
	Args:  cobra.ExactArgs(1),
	RunE:  func(cmd *cobra.Command, args []string) error { return decideApproval(cmd, args[0], "reject") },
}

func decideApproval(cmd *cobra.Command, id, verb string) error {
	by, _ := cmd.Flags().GetString("by")
	if by == "" {
		by = currentUser()
	}
	if by == "" {
		return errors.New("--by is required: only a person decides a review")
	}
	comment, _ := cmd.Flags().GetString("comment")
	var a factory.Approval
	body := factory.ApprovalDecision{DecidedBy: by, Comment: comment}
	if err := NewAPIClient().PostWithResponse(factoryAPI+"/approvals/"+url.PathEscape(id)+"/"+verb, body, &a); err != nil {
		return err
	}
	if factoryJSONOut(cmd) {
		return factoryJSON(a)
	}
	fmt.Fprintf(stdout, "%s Approval %s %s by %s (mission %s, head %s)\n", green("✓"), a.ID, a.Status, a.DecidedBy, a.MissionID, shortSHA(a.HeadSHA))
	return nil
}

/* ───────────────────────── triggers, releases, self-improvement ───────────────────────── */

var factoryTriggerCmd = &cobra.Command{Use: "trigger", Short: "Manage event-driven self-healing CI triggers"}

var factoryTriggerCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a self-healing event trigger rule",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		fl := cmd.Flags()
		c := NewAPIClient()
		proj, _ := fl.GetString("project")
		pid, err := resolveProject(c, proj)
		if err != nil {
			return err
		}
		name, _ := fl.GetString("name")
		kind, _ := fl.GetString("kind")
		mode, _ := fl.GetString("execution-mode")
		tier, _ := fl.GetString("tier")
		branch, _ := fl.GetString("branch")
		var rule factory.TriggerRule
		if err := c.PostWithResponse(factoryAPI+"/projects/"+url.PathEscape(pid)+"/triggers", factory.TriggerRuleInput{
			Name:          name,
			Kind:          factory.TriggerKind(kind),
			ExecutionMode: factory.ExecutionMode(mode),
			RiskTier:      factory.RiskTier(tier),
			BranchFilter:  branch,
		}, &rule); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(rule)
		}
		fmt.Fprintf(stdout, "%s Created trigger %s (%s) kind=%s mode=%s\n", green("✓"), bold(rule.Name), rule.ID, rule.Kind, rule.ExecutionMode)
		return nil
	},
}

var factoryTriggerListCmd = &cobra.Command{
	Use:   "list",
	Short: "List trigger rules on a project",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c := NewAPIClient()
		proj, _ := cmd.Flags().GetString("project")
		pid, err := resolveProject(c, proj)
		if err != nil {
			return err
		}
		var out struct {
			Triggers []factory.TriggerRule `json:"triggers"`
		}
		if err := c.Get(factoryAPI+"/projects/"+url.PathEscape(pid)+"/triggers", &out); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(out.Triggers)
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tKIND\tMODE\tTIER\tENABLED\tID")
		for _, r := range out.Triggers {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%v\t%s\n", r.Name, r.Kind, r.ExecutionMode, r.RiskTier, r.Enabled, r.ID)
		}
		return w.Flush()
	},
}

var factoryTriggerIngestCmd = &cobra.Command{
	Use:   "ingest",
	Short: "Ingest a CI failure, error log, or security alert event",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		fl := cmd.Flags()
		c := NewAPIClient()
		proj, _ := fl.GetString("project")
		pid, err := resolveProject(c, proj)
		if err != nil {
			return err
		}
		kind, _ := fl.GetString("kind")
		title, _ := fl.GetString("title")
		logs, _ := fl.GetString("logs")
		branch, _ := fl.GetString("branch")
		var res factory.TriggerResult
		if err := c.PostWithResponse(factoryAPI+"/projects/"+url.PathEscape(pid)+"/events/ingest", factory.SystemEvent{
			Kind:   factory.TriggerKind(kind),
			Title:  title,
			Logs:   logs,
			Branch: branch,
		}, &res); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(res)
		}
		fmt.Fprintf(stdout, "%s Event ingested (matched=%v, dedup=%v)\n", green("✓"), res.Matched, res.Deduplicated)
		if res.Mission != nil {
			fmt.Fprintf(stdout, "  started self-healing mission %s (%s)\n", bold(res.Mission.Key), res.Mission.ID)
		}
		return nil
	},
}

var factoryReleaseCmd = &cobra.Command{Use: "release", Short: "Manage Release Factory staging batches"}

var factoryReleaseCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a release batch from scoped work orders",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		fl := cmd.Flags()
		c := NewAPIClient()
		proj, _ := fl.GetString("project")
		pid, err := resolveProject(c, proj)
		if err != nil {
			return err
		}
		name, _ := fl.GetString("name")
		stagingURL, _ := fl.GetString("staging-url")
		rawWOs, _ := fl.GetStringSlice("wo")
		woIDs := make([]string, 0, len(rawWOs))
		for _, ref := range rawWOs {
			id, err := resolveWorkOrder(c, ref)
			if err != nil {
				return err
			}
			woIDs = append(woIDs, id)
		}
		var rel factory.Release
		if err := c.PostWithResponse(factoryAPI+"/projects/"+url.PathEscape(pid)+"/releases", factory.ReleaseInput{
			Name:         name,
			StagingURL:   stagingURL,
			WorkOrderIDs: woIDs,
			CreatedBy:    currentUser(),
		}, &rel); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(rel)
		}
		fmt.Fprintf(stdout, "%s Created release %s (%s) on branch %s (%d work orders)\n", green("✓"), bold(rel.Key), rel.ID, rel.Branch, len(rel.WorkOrderIDs))
		return nil
	},
}

var factoryReleaseStartCmd = &cobra.Command{
	Use:   "start <release-id>",
	Short: "Start all missions in a release batch",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var rel factory.Release
		if err := NewAPIClient().PostWithResponse(factoryAPI+"/releases/"+url.PathEscape(args[0])+"/start", map[string]any{}, &rel); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(rel)
		}
		fmt.Fprintf(stdout, "%s Release %s building (%d missions)\n", green("✓"), bold(rel.Key), len(rel.MissionIDs))
		return nil
	},
}

var factoryReleaseAssembleCmd = &cobra.Command{
	Use:   "assemble <release-id>",
	Short: "Run batch checks on the staging branch and request batch approval",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var rel factory.Release
		if err := NewAPIClient().PostWithResponse(factoryAPI+"/releases/"+url.PathEscape(args[0])+"/assemble", map[string]any{}, &rel); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(rel)
		}
		fmt.Fprintf(stdout, "%s Release %s assembled: status=%s receipt=%s\n", green("✓"), bold(rel.Key), rel.Status, rel.ReceiptID)
		return nil
	},
}

var factoryReleaseApproveCmd = &cobra.Command{
	Use:   "approve <release-id>",
	Short: "Approve and promote a verified release batch to main",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		by, _ := cmd.Flags().GetString("by")
		if by == "" {
			by = currentUser()
		}
		comment, _ := cmd.Flags().GetString("comment")
		var rel factory.Release
		if err := NewAPIClient().PostWithResponse(factoryAPI+"/releases/"+url.PathEscape(args[0])+"/approve", map[string]string{
			"decided_by": by,
			"comment":    comment,
		}, &rel); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(rel)
		}
		fmt.Fprintf(stdout, "%s Release %s promoted by %s (merge %s)\n", green("✓"), bold(rel.Key), rel.ApprovedBy, shortSHA(rel.MergeSHA))
		return nil
	},
}

var factoryOptimizeCmd = &cobra.Command{Use: "optimize", Short: "Self-Improving Factory telemetry and meta-agent optimizations"}

var factoryOptimizeTelemetryCmd = &cobra.Command{
	Use:   "telemetry",
	Short: "Inspect project factory telemetry and bottlenecks",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c := NewAPIClient()
		proj, _ := cmd.Flags().GetString("project")
		pid, err := resolveProject(c, proj)
		if err != nil {
			return err
		}
		var rep factory.TelemetryReport
		if err := c.Get(factoryAPI+"/projects/"+url.PathEscape(pid)+"/telemetry", &rep); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(rep)
		}
		fmt.Fprintf(stdout, "Missions: %d (merged=%d blocked=%d merge_rate=%.0f%% avg_qa_failures=%.2f bottleneck=%s)\n",
			rep.TotalMissions, rep.MergedMissions, rep.BlockedMissions, rep.MergeRate*100, rep.AvgQAFailures, firstNonEmptyStr(rep.BottleneckStage, "none"))
		return nil
	},
}

var factoryOptimizeProposeCmd = &cobra.Command{
	Use:   "propose",
	Short: "Run the meta-agent to propose prompt, mode, or harness improvements",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		c := NewAPIClient()
		proj, _ := cmd.Flags().GetString("project")
		pid, err := resolveProject(c, proj)
		if err != nil {
			return err
		}
		var out struct {
			Optimizations []factory.OptimizationProposal `json:"optimizations"`
		}
		if err := c.PostWithResponse(factoryAPI+"/projects/"+url.PathEscape(pid)+"/optimizations", map[string]any{}, &out); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(out.Optimizations)
		}
		for _, opt := range out.Optimizations {
			fmt.Fprintf(stdout, "- [%s] %s (%s): %s\n", opt.Status, bold(opt.Title), opt.ID, opt.Rationale)
		}
		return nil
	},
}

var factoryOptimizeApplyCmd = &cobra.Command{
	Use:   "apply <optimization-id>",
	Short: "Apply a pending optimization proposal",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var prop factory.OptimizationProposal
		if err := NewAPIClient().PostWithResponse(factoryAPI+"/optimizations/"+url.PathEscape(args[0])+"/apply", map[string]any{}, &prop); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(prop)
		}
		fmt.Fprintf(stdout, "%s Applied optimization %s (%s)\n", green("✓"), bold(prop.Title), prop.ID)
		return nil
	},
}

var factoryOptimizeRollbackCmd = &cobra.Command{
	Use:   "rollback <optimization-id>",
	Short: "Roll back an applied optimization proposal",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var prop factory.OptimizationProposal
		if err := NewAPIClient().PostWithResponse(factoryAPI+"/optimizations/"+url.PathEscape(args[0])+"/rollback", map[string]any{}, &prop); err != nil {
			return err
		}
		if factoryJSONOut(cmd) {
			return factoryJSON(prop)
		}
		fmt.Fprintf(stdout, "%s Rolled back optimization %s (%s)\n", green("✓"), bold(prop.Title), prop.ID)
		return nil
	},
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

/* ───────────────────────── helpers ───────────────────────── */

func factoryJSONOut(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")
	return v
}

func factoryJSON(v any) error {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// currentUser names the person running the CLI: $GOFLOW_USER, else $USER.
func currentUser() string {
	for _, k := range []string{"GOFLOW_USER", "USER", "USERNAME"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	if s == "" {
		return "-"
	}
	return s
}

func colorStatus(s string) string {
	switch {
	case slices.Contains([]string{"merged", "passed", "pass", "approved", "auto_merge", "done"}, s):
		return green(s)
	case slices.Contains([]string{"blocked", "failed", "fail", "error", "rejected", "cancelled"}, s):
		return red(s)
	case slices.Contains([]string{"awaiting_review", "needs_approval", "waiting", "pending", "changes_requested"}, s):
		return yellow(s)
	}
	return s
}
