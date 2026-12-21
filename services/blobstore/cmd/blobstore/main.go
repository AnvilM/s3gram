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
	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/config"
	"project/blobstore/internal/keys"
	"project/blobstore/internal/platform/events"
	"project/blobstore/internal/platform/health"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/platform/snapshot"
	"project/blobstore/internal/platform/stats"
	"project/blobstore/internal/platform/wake"
	"project/blobstore/internal/repo"
	"project/blobstore/internal/service"
)

const (
	// poolEvents is the stream of changes of the pool that tgpool publishes.
	poolEvents = "pool.events"
	// consumerName is the consumer group and the consumer of this service in a stream.
	consumerName = "blobstore"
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

	// The recorder writes what is left after the servers and workers have stopped, before the pool closes.
	recorder := stats.NewRecorder(pool, cfg.Stats, logger, service.BlobStats, service.BlobEventStats)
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

	tg := tgpool.New(cfg.TgpoolURL, cfg.UpstreamTimeout, cfg.IdleTimeout)
	store := repo.New(pool)
	poolHealth := service.NewPoolHealth(store, tg, logger)
	rdb, err := events.Open(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer rdb.Close()
	relay := events.NewRelay(rdb, store.EventSource(), nil, wake.New(rdb, "blobstore:wake:relay", logger), logger)
	availability := service.NewAvailability(store, poolHealth, relay.Signal, wake.New(rdb, "blobstore:wake:availability", logger), logger)
	store.OnDirty(availability.Signal)
	poolHealth.OnRead(availability.Signal)
	poolHealth.OnErase(relay.Signal)
	traffic := service.NewTraffic(recorder)
	svc := service.New(store, wrapper, tg, poolHealth, traffic, service.Options{
		ChunkSize:           cfg.ChunkSize,
		MaxConcurrentWrites: cfg.MaxConcurrentWrites,
		PackMaxBlobBytes:    cfg.PackMaxBlobBytes,
		MaxStoredFileBytes:  cfg.MaxStoredFileBytes,
		MaxLimitWait:        cfg.MaxLimitWait,
	}, logger)
	replicate := wake.New(rdb, "blobstore:wake:replicate", logger)
	store.OnDue(replicate.Notify)
	purge := wake.New(rdb, "blobstore:wake:purge", logger)
	store.OnPurgeable(purge.Notify)
	replicator := service.NewReplicator(store, tg, poolHealth, replicate, traffic, cfg.ReplicateConcurrency, logger)
	purger := service.NewPurger(store, tg, cfg.PurgeBatch, purge, traffic, logger)

	poolConsumer := events.NewConsumer(rdb, poolEvents, consumerName, consumerName, poolHealth.Apply, poolHealth.Refresh, logger)

	statistics := service.NewStats(store, poolHealth, cfg.MaxStoredFileBytes, recorder)
	snapshots := snapshot.NewWorker(pool, cfg.Stats, logger, service.SnapshotMetrics, statistics.Sample)
	handler := httpx.Chain(api.New(svc, poolHealth, statistics),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	// The workers outlive the HTTP server: a write that is still running at shutdown may wait for the packer.
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	workers.Add(8)
	go func() {
		defer workers.Done()
		poolHealth.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		poolConsumer.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		availability.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		relay.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		replicator.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		purger.Run(workerCtx)
	}()
	go func() {
		defer workers.Done()
		svc.RunPacker(workerCtx)
	}()
	go func() {
		defer workers.Done()
		snapshots.Run(workerCtx)
	}()

	logger.Info("blobstore starting", "addr", cfg.ListenAddr, "chunk_size", cfg.ChunkSize)
	err = httpx.Run(ctx, logger, srv)
	stopWorkers()
	// Closing the client ends a blocking read of the consumer, which the cancelled context does not.
	_ = rdb.Close()
	workers.Wait()
	return err
}
