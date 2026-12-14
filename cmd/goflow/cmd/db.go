package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nuulab/goflow/pkg/postgres"
	"github.com/nuulab/goflow/pkg/queue/pgqueue"
	"github.com/spf13/cobra"
)

func init() {
	db := &cobra.Command{Use: "db", Short: "Manage PostgreSQL queue and state schemas"}
	for _, op := range []string{"status", "migrate", "rollback"} {
		db.AddCommand(&cobra.Command{Use: op, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			dsn := os.Getenv("GOFLOW_DATABASE_URL")
			if dsn == "" {
				return errors.New("set GOFLOW_DATABASE_URL")
			}
			pool, err := pgxpool.New(ctx, dsn)
			if err != nil {
				return err
			}
			defer pool.Close()
			db := postgres.Store{Pool: pool}
			switch op {
			case "migrate":
				if err := db.Migrate(ctx); err != nil {
					return err
				}
				q, err := pgqueue.New(ctx, pool, pgqueue.Config{})
				if err != nil {
					return err
				}
				return q.Close()
			case "rollback":
				return db.Rollback(ctx)
			default:
				v, err := db.Version(ctx)
				if err == nil {
					fmt.Fprintf(cmd.OutOrStdout(), "State schema version %d\n", v)
				}
				return err
			}
		}})
	}
	rootCmd.AddCommand(db)
}
