package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/nuulab/goflow/pkg/connect"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(connectCmd)

	connectCmd.AddCommand(connectDiscoverCmd)
	connectCmd.AddCommand(connectCreateCmd)
	connectCmd.AddCommand(connectListCmd)
	connectCmd.AddCommand(connectTokenCmd)
	connectCmd.AddCommand(connectAttachCmd)
	connectCmd.AddCommand(connectDetachCmd)
	connectCmd.AddCommand(connectDeleteCmd)

	connectCreateCmd.Flags().String("name", "", "connector name (required)")
	connectCreateCmd.Flags().String("auth", "oauth2", "auth type (oauth2, api_key, mcp)")
	connectCreateCmd.Flags().String("token", "", "optional initial access token/API key")
	_ = connectCreateCmd.MarkFlagRequired("name")

	connectTokenCmd.Flags().String("subject-type", "app", "subject type (app, user, org)")
	connectTokenCmd.Flags().String("subject-id", "", "subject ID")
	connectTokenCmd.Flags().String("project", "", "project ID for link enforcement")
	connectTokenCmd.Flags().String("env", "production", "environment (production, preview, development)")

	connectAttachCmd.Flags().String("project", "", "project ID (required)")
	connectAttachCmd.Flags().String("env", "production", "environment")
	_ = connectAttachCmd.MarkFlagRequired("project")

	connectDetachCmd.Flags().String("project", "", "project ID (required)")
	connectDetachCmd.Flags().String("env", "", "environment (optional)")
	_ = connectDetachCmd.MarkFlagRequired("project")
}

func localConnectManager() *connect.Manager {
	return connect.NewManager(filepath.Join(".goflow", "connect.json"))
}

var connectCmd = &cobra.Command{
	Use:   "connect",
	Short: "Manage third-party OAuth/API/MCP connectors (Vercel Connect equivalent)",
}

var connectDiscoverCmd = &cobra.Command{
	Use:   "discover [query]",
	Short: "Search available connector providers",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		query := ""
		if len(args) > 0 {
			query = args[0]
		}
		entries := localConnectManager().Discover(query)
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "PROVIDER\tNAME\tCATEGORY\tAUTH")
		for _, e := range entries {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", cyan(e.Provider), e.DisplayName, e.Category, e.AuthType)
		}
		w.Flush()
		return nil
	},
}

var connectCreateCmd = &cobra.Command{
	Use:   "create <provider>",
	Short: "Create a new connector",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name, _ := cmd.Flags().GetString("name")
		authStr, _ := cmd.Flags().GetString("auth")
		tok, _ := cmd.Flags().GetString("token")

		mgr := localConnectManager()
		conn, err := mgr.CreateConnector(args[0], name, connect.AuthType(authStr))
		if err != nil {
			return err
		}
		if tok != "" {
			_ = mgr.Install(conn.Ref(), connect.Installation{
				Subject:     connect.Subject{Type: "app"},
				AccessToken: tok,
			})
		}
		success(fmt.Sprintf("Created connector %s (%s)", cyan(conn.Ref()), conn.ID))
		return nil
	},
}

var connectListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured connectors",
	RunE: func(cmd *cobra.Command, args []string) error {
		conns := localConnectManager().ListConnectors()
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "REF\tID\tPROVIDER\tAUTH")
		for _, c := range conns {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", cyan(c.Ref()), c.ID, c.Provider, c.AuthType)
		}
		w.Flush()
		return nil
	},
}

var connectTokenCmd = &cobra.Command{
	Use:   "token <connector-ref>",
	Short: "Fetch a runtime token for a connector",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		subType, _ := cmd.Flags().GetString("subject-type")
		subID, _ := cmd.Flags().GetString("subject-id")
		proj, _ := cmd.Flags().GetString("project")
		env, _ := cmd.Flags().GetString("env")

		resp, err := localConnectManager().GetToken(context.Background(), args[0], connect.TokenRequest{
			Subject:     connect.Subject{Type: subType, ID: subID},
			ProjectID:   proj,
			Environment: env,
		})
		if err != nil {
			return err
		}
		out, _ := json.MarshalIndent(resp, "", "  ")
		fmt.Println(string(out))
		return nil
	},
}

var connectAttachCmd = &cobra.Command{
	Use:   "attach <connector-ref>",
	Short: "Attach a connector to a project and environment",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		proj, _ := cmd.Flags().GetString("project")
		env, _ := cmd.Flags().GetString("env")
		if err := localConnectManager().Attach(args[0], proj, env); err != nil {
			return err
		}
		success(fmt.Sprintf("Attached %s to %s (%s)", cyan(args[0]), proj, env))
		return nil
	},
}

var connectDetachCmd = &cobra.Command{
	Use:   "detach <connector-ref>",
	Short: "Detach a connector from a project",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		proj, _ := cmd.Flags().GetString("project")
		env, _ := cmd.Flags().GetString("env")
		if err := localConnectManager().Detach(args[0], proj, env); err != nil {
			return err
		}
		success(fmt.Sprintf("Detached %s from %s", cyan(args[0]), proj))
		return nil
	},
}

var connectDeleteCmd = &cobra.Command{
	Use:   "delete <connector-ref>",
	Short: "Delete a connector",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := localConnectManager().DeleteConnector(args[0]); err != nil {
			return err
		}
		success(fmt.Sprintf("Deleted connector %s", cyan(args[0])))
		return nil
	},
}
