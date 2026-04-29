package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"idempotency-gateway/internal/config"
	"idempotency-gateway/internal/infrastructure/repository/postgres"

	"github.com/spf13/cobra"
)

type migrator interface {
	Migrate(ctx context.Context, path string) error
	Reset(ctx context.Context, path string) error
}

func main() {
	var (
		configPaths   []string
		migrationsDir string
	)

	rootCmd := &cobra.Command{
		Use:   "migrator",
		Short: "Database migrator for idempotency-gateway",
	}

	rootCmd.PersistentFlags().StringArrayVarP(&configPaths, "config", "c", nil, "path to config file (can be specified multiple times)")
	rootCmd.PersistentFlags().StringVarP(&migrationsDir, "migrations-dir", "m", "internal/infrastructure/repository/postgres/migrations", "path to migrations directory")

	rootCmd.AddCommand(
		&cobra.Command{
			Use:   "up",
			Short: "Apply all pending migrations",
			RunE: func(cmd *cobra.Command, args []string) error {
				m, err := setupMigrator(cmd.Context(), configPaths)
				if err != nil {
					return err
				}
				return m.Migrate(cmd.Context(), migrationsDir)
			},
		},
		&cobra.Command{
			Use:   "down",
			Short: "Roll back all migrations",
			RunE: func(cmd *cobra.Command, args []string) error {
				m, err := setupMigrator(cmd.Context(), configPaths)
				if err != nil {
					return err
				}
				return m.Reset(cmd.Context(), migrationsDir)
			},
		},
	)

	if err := rootCmd.ExecuteContext(context.Background()); err != nil {
		slog.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func setupMigrator(ctx context.Context, configPaths []string) (migrator, error) {
	var cfgs [][]byte
	for _, path := range configPaths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config file %s: %w", path, err)
		}
		cfgs = append(cfgs, data)
	}

	cfg, err := config.LoadConfig(cfgs...)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	pool, err := postgres.NewPool(ctx, cfg.Postgres)
	if err != nil {
		return nil, fmt.Errorf("setup postgres: %w", err)
	}

	return postgres.NewMigrator(pool, slog.Default()), nil
}
