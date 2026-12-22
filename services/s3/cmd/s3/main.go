// Command s3 terminates the S3 protocol and owns the catalog of buckets and objects.
package main

import (
	"context"
	"errors"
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
	"project/s3/internal/platform/events"
	"project/s3/internal/platform/health"
	"project/s3/internal/platform/httpx"
	"project/s3/internal/platform/wake"
	"project/s3/internal/repo"
	"project/s3/internal/service"
)

const (
	// blobEvents is the stream of blob states that blobstore publishes.
	blobEvents = "blob.events"
	// consumerName is the consumer group and the consumer of this service in a stream.
	consumerName = "s3"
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
	blobs := blobstore.New(cfg.BlobstoreURL, cfg.UpstreamTimeout, cfg.IdleTimeout)
	rdb, err := events.Open(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer rdb.Close()
	outboxWorker := outbox.New(catalog, blobs, wake.New(rdb, "s3:wake:outbox", logger), cfg.OutboxBatch)
	svc := service.New(catalog, blobs, outboxWorker, service.Options{
		Region:           cfg.Region,
		MaxObjectBytes:   cfg.MaxObjectBytes,
		IntentTTL:        cfg.IntentTTL,
		MultipartTTL:     cfg.MultipartTTL,
		DeliverTimeout:   cfg.UpstreamTimeout,
		AdmissionMaxWait: cfg.AdmissionMaxWait,
		ReadLimitWait:    cfg.IdleTimeout,
	})

	blobConsumer := events.NewConsumer(rdb, blobEvents, consumerName, consumerName, svc.ApplyBlobEvent, svc.ReconcileBlobStates, logger)

	// The workers stop with the server and are awaited before the pool closes.
	workerCtx, stopWorkers := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Add(4)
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
	go func() {
		defer workers.Done()
		blobConsumer.Run(workerCtx)
	}()

	handler := httpx.Chain(api.New(svc, cfg.BaseDomain),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	ctlHandler := httpx.Chain(api.NewCtl(service.NewCatalog(catalog)),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	ctlSrv := httpx.NewServer(cfg.CtlListenAddr, ctlHandler, cfg.ReadHeaderTimeout)

	logger.Info("s3 starting", "addr", cfg.ListenAddr, "ctl_addr", cfg.CtlListenAddr)
	// The two servers stop together: the failure of one stops the other.
	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	ctlDone := make(chan error, 1)
	go func() {
		defer stopServing()
		ctlDone <- httpx.Run(serveCtx, logger, ctlSrv)
	}()
	runErr := httpx.Run(serveCtx, logger, srv)
	stopServing()
	runErr = errors.Join(runErr, <-ctlDone)
	stopWorkers()
	// Closing the client ends a blocking read of the consumer, which the cancelled context does not.
	_ = rdb.Close()
	workers.Wait()
	return runErr
}
