// Command iam keeps the access keys and decides who may call the S3 endpoint.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"project/iam/internal/api"
	"project/iam/internal/config"
	"project/iam/internal/platform/health"
	"project/iam/internal/platform/httpx"
	"project/iam/internal/platform/stats"
	"project/iam/internal/repo"
	"project/iam/internal/secrets"
	"project/iam/internal/service"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run("IAM_LISTEN_ADDR"))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "iam:", err)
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

	// The recorder writes what is left after the servers and workers have stopped, before the pool closes.
	recorder := stats.NewRecorder(pool, cfg.Stats, logger, service.AuthDecisions)
	statsCtx, stopStats := context.WithCancel(context.Background())
	statsDone := make(chan struct{})
	go func() {
		defer close(statsDone)
		recorder.Run(statsCtx)
	}()
	defer func() {
		stopStats()
		<-statsDone
	}()

	box, err := secrets.NewBox(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	svc := service.New(repo.New(pool), box, service.Options{
		Region:              cfg.Region,
		BaseDomain:          cfg.BaseDomain,
		MaxClockSkew:        cfg.MaxClockSkew,
		MasterToken:         cfg.MasterToken,
		RootAccessKeyID:     cfg.RootAccessKeyID,
		RootSecretAccessKey: cfg.RootSecretAccessKey,
	})
	created, err := svc.EnsureRootKey(ctx)
	if err != nil {
		return fmt.Errorf("root access key: %w", err)
	}
	if created {
		logger.Info("root access key created", "access_key_id", cfg.RootAccessKeyID)
	}

	handler := httpx.Chain(api.New(svc, recorder),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	logger.Info("iam starting", "addr", cfg.ListenAddr)
	return httpx.Run(ctx, logger, srv)
}
