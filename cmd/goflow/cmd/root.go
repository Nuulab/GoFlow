// Package cmd provides the CLI commands for GoFlow.
package cmd

import (
	"fmt"
	"github.com/nuulab/goflow/pkg/version"
	"os"

	"github.com/nuulab/goflow/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	cfgFile   string
	verbose   bool
	configErr error

	// Version is set at build time with -ldflags "-X .../cmd.Version=v1.2.3";
	// otherwise it comes from the module version (go install ...@vX).
	Version = ""
)

// rootCmd is the base command.
var rootCmd = &cobra.Command{
	Use:   "goflow",
	Short: "GoFlow - AI Orchestration Framework",
	Long: `
   ____       _____ _
  / ___| ___ |  ___| | _____      __
 | |  _ / _ \| |_  | |/ _ \ \ /\ / /
 | |_| | (_) |  _| | | (_) \ V  V /
  \____|\___/|_|   |_|\___/ \_/\_/

GoFlow is an AI orchestration framework for building
intelligent agents, workflows, and pipelines.

Configuration: --config, ./goflow.yaml or ~/.goflow/goflow.yaml. Any key can
be set with a GOFLOW_ environment variable (api.url -> GOFLOW_API_URL).

Run 'goflow help <command>' for details on any command.
`,
	Version:       buildVersion(),
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		return configErr
	},
}

// Execute runs the CLI and prints the error, if any, to stderr.
func Execute() error {
	err := rootCmd.Execute()
	if err != nil {
		fail(err.Error())
	}
	return err
}

func init() {
	cobra.OnInitialize(initConfig)

	pf := rootCmd.PersistentFlags()
	pf.StringVar(&cfgFile, "config", "", "config file (default: ./goflow.yaml, then ~/.goflow/goflow.yaml)")
	pf.BoolVarP(&verbose, "verbose", "v", false, "verbose output")
	pf.String("url", "", "GoFlow server URL (env GOFLOW_API_URL or GOFLOW_URL; default http://localhost:8080)")
	pf.String("api-key", "", "GoFlow API key (env GOFLOW_API_KEY); servers require it, clients send it")
	pf.String("redis", "", "Redis/DragonflyDB address for server/worker/scheduler (queue.redis, env GOFLOW_REDIS); empty = in-memory queue")

	setupViper()
}

// setupViper applies env handling and defaults to the global viper and binds
// the global flags.
func setupViper() {
	config.Setup(viper.GetViper())
	pf := rootCmd.PersistentFlags()
	_ = viper.BindPFlag("api.url", pf.Lookup("url"))
	_ = viper.BindPFlag("api.key", pf.Lookup("api-key"))
	_ = viper.BindPFlag("queue.redis", pf.Lookup("redis"))
}

func initConfig() {
	configErr = nil
	used, err := config.Load(viper.GetViper(), cfgFile)
	if err != nil {
		configErr = err
		return
	}
	if used != "" && verbose {
		fmt.Fprintln(os.Stderr, "Using config:", used)
	}
}

func buildVersion() string {
	if Version != "" {
		return Version
	}
	return version.String()
}

// Color helpers (disabled when NO_COLOR is set).
var noColor = os.Getenv("NO_COLOR") != ""

func color(code, s string) string {
	if noColor {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func green(s string) string  { return color("32", s) }
func red(s string) string    { return color("31", s) }
func yellow(s string) string { return color("33", s) }
func cyan(s string) string   { return color("36", s) }
func bold(s string) string   { return color("1", s) }

func success(msg string) { fmt.Println(green("✓ ") + msg) }
func fail(msg string)    { fmt.Fprintln(os.Stderr, red("✗ ")+msg) }
func info(msg string)    { fmt.Println(cyan("ℹ ") + msg) }
func warn(msg string)    { fmt.Fprintln(os.Stderr, yellow("⚠ ")+msg) }
