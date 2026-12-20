// Command s3 terminates the S3 protocol and owns the catalog of buckets and objects.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"project/s3/internal/api"
	"project/s3/internal/clients/blobstore"
	"project/s3/internal/config"
	"project/s3/internal/outbox"
	"project/s3/internal/platform/health"
	"project/s3/internal/platform/httpx"
	"project/s3/internal/repo"
	"project/s3/internal/service"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run("S3_LISTEN_ADDR"))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "s3:", err)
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

	catalog := repo.New(pool)
	blobs := blobstore.New(cfg.BlobstoreURL, cfg.UpstreamTimeout, cfg.TransferTimeout)
	outboxWorker := outbox.New(catalog, blobs, cfg.OutboxInterval, cfg.OutboxBatch)
	svc := service.New(catalog, blobs, outboxWorker, service.Options{
		Region:              cfg.Region,
		MaxObjectBytes:      cfg.MaxObjectBytes,
		IntentTTL:           cfg.IntentTTL,
		IntentSweepInterval: cfg.IntentSweepInterval,
		MultipartTTL:        cfg.MultipartTTL,
		DeliverTimeout:      cfg.UpstreamTimeout,
	})

	// The workers stop with the server and are awaited before the pool closes.
	workerCtx, stopWorkers := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Add(3)
	go func() {
		defer workers.Done()
		outboxWorker.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		svc.RunIntentCleaner(workerCtx)
	}()
	go func() {
		defer workers.Done()
		svc.RunMultipartExpirer(workerCtx)
	}()

	handler := httpx.Chain(api.New(svc, cfg.BaseDomain),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	logger.Info("s3 starting", "addr", cfg.ListenAddr)
	runErr := httpx.Run(ctx, logger, srv)
	stopWorkers()
	workers.Wait()
	return runErr
}
