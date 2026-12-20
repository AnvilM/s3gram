// Command recovery takes snapshots of the service databases into Telegram and restores them.
// Started as `recovery restore` it loads the pinned snapshot into empty databases and exits.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"project/recovery/internal/api"
	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/config"
	"project/recovery/internal/dump"
	"project/recovery/internal/keys"
	"project/recovery/internal/platform/health"
	"project/recovery/internal/platform/httpx"
	"project/recovery/internal/repo"
	"project/recovery/internal/restore"
	"project/recovery/internal/service"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run("RECOVERY_LISTEN_ADDR"))
	}
	if isRestoreCommand(os.Args) {
		if err := runRestore(); err != nil {
			fmt.Fprintln(os.Stderr, "recovery restore:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "recovery:", err)
		os.Exit(1)
	}
}

// isRestoreCommand reports whether the process was started as `recovery restore`.
func isRestoreCommand(args []string) bool {
	return len(args) > 1 && args[1] == "restore"
}

// runRestore loads the pinned snapshot into the empty databases. It starts no HTTP server and applies no migrations.
func runRestore() error {
	cfg, err := config.LoadRestore()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	logger := httpx.NewLogger(cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return restore.Run(ctx, cfg, logger)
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

	snapshotKey, err := keys.SnapshotKey(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("keys: %w", err)
	}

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

	tg := tgpool.New(cfg.TgpoolURL, cfg.UpstreamTimeout, cfg.TransferTimeout)
	dumper := dump.New(cfg.DumpHost, cfg.DumpPort, cfg.DumpUser, cfg.DumpPassword)
	svc := service.New(repo.New(pool), tg, dumper, snapshotKey, service.Settings{
		Interval:  cfg.SnapshotInterval,
		Keep:      cfg.KeepSnapshots,
		PartBytes: cfg.PartPlaintextBytes,
		WorkDir:   cfg.WorkDir,
		Databases: cfg.DumpDatabases,
	}, logger)
	if err := svc.Start(ctx); err != nil {
		return fmt.Errorf("start: %w", err)
	}

	handler := httpx.Chain(api.New(svc),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	logger.Info("recovery starting", "addr", cfg.ListenAddr)
	serveErr := httpx.Run(ctx, logger, srv)

	// The scheduler and the running snapshot stop first; then, after a stop signal, one last snapshot is taken.
	signalled := ctx.Err() != nil
	stop()
	svc.Wait()
	if signalled {
		svc.ShutdownSnapshot(cfg.ShutdownSnapshotTimeout)
	}
	return serveErr
}
