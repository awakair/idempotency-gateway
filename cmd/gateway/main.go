package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"idempotency-gateway/internal/app"

	"github.com/jonboulle/clockwork"
	"github.com/spf13/cobra"
)

func main() {
	var configPaths []string

	cmd := &cobra.Command{
		Use:   "gateway",
		Short: "Idempotency gateway",
		RunE: func(cmd *cobra.Command, args []string) error {
			var cfgs [][]byte
			for _, path := range configPaths {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				cfgs = append(cfgs, data)
			}

			quit := make(chan os.Signal, 1)
			signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

			a := app.NewApp(quit, clockwork.NewRealClock(), cfgs...)
			return a.Run(context.Background())
		},
	}

	cmd.Flags().StringArrayVarP(&configPaths, "config", "c", nil, "path to config file (can be specified multiple times)")

	if err := cmd.Execute(); err != nil {
		slog.Error("fatal error", "error", err)
		os.Exit(1)
	}
}
