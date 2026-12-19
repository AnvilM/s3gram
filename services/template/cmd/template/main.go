// Command template is the skeleton of a service: copy it to create a new one.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"project/template/internal/api"
	"project/template/internal/config"
	"project/template/internal/platform/health"
	"project/template/internal/platform/httpx"
	"project/template/internal/repo"
	"project/template/internal/service"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run("TEMPLATE_LISTEN_ADDR"))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "template:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	logger := httpx.NewLogger(cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	if cfg.RunMigrations {
		if err := repo.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrations: %w", err)
		}
		logger.Info("migrations applied")
	}

	pool, err := repo.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()

	svc := service.New(repo.New(pool))

	handler := httpx.Chain(api.New(svc),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	logger.Info("template starting", "addr", cfg.ListenAddr, "env", cfg.AppEnv)
	return httpx.Run(ctx, logger, srv)
}
