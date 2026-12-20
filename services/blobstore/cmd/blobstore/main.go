// Command blobstore stores opaque blobs: it cuts a stream into chunks, seals
// them and keeps them as files in tgpool.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"project/blobstore/internal/api"
	"project/blobstore/internal/clients/recovery"
	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/config"
	"project/blobstore/internal/keys"
	"project/blobstore/internal/platform/health"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
	"project/blobstore/internal/service"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run("BLOBSTORE_LISTEN_ADDR"))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "blobstore:", err)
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

	wrapper, err := keys.New(cfg.MasterKey)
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
	store := repo.New(pool)
	poolHealth := service.NewPoolHealth(store, tg, cfg.RepairGrace, logger)
	svc := service.New(store, wrapper, tg, poolHealth, service.Options{
		ChunkSize:           cfg.ChunkSize,
		MaxConcurrentWrites: cfg.MaxConcurrentWrites,
		CopyPools:           cfg.CopyPools,
		PackMaxBlobBytes:    cfg.PackMaxBlobBytes,
		MaxStoredFileBytes:  cfg.MaxStoredFileBytes,
	}, logger)
	replicator := service.NewReplicator(store, tg, poolHealth, cfg.CopyPools, cfg.ReplicateInterval, cfg.ReplicateConcurrency, cfg.ReplicateBytesPerSecond, logger)
	purger := service.NewPurger(store, tg, recovery.New(cfg.RecoveryURL, cfg.UpstreamTimeout), cfg.PurgeBatch, logger)

	handler := httpx.Chain(api.New(svc),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	// The workers outlive the HTTP server: a write that is still running at shutdown may wait for the packer.
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	workers.Add(4)
	if cfg.ScrubBytesPerSecond > 0 {
		scrubber := service.NewScrubber(store, tg, poolHealth, cfg.ScrubBytesPerSecond, cfg.ScrubPassInterval, logger)
		workers.Add(1)
		go func() {
			defer workers.Done()
			scrubber.Run(workerCtx)
		}()
	}
	go func() {
		defer workers.Done()
		poolHealth.Run(workerCtx, cfg.PoolHealthInterval)
	}()
	go func() {
		defer workers.Done()
		replicator.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		purger.Run(workerCtx, cfg.PurgeInterval)
	}()
	go func() {
		defer workers.Done()
		svc.RunPacker(workerCtx)
	}()

	logger.Info("blobstore starting", "addr", cfg.ListenAddr, "chunk_size", cfg.ChunkSize)
	err = httpx.Run(ctx, logger, srv)
	stopWorkers()
	workers.Wait()
	return err
}
