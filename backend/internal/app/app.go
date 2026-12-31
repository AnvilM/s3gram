// Package app builds the application from the domains, serves its listeners and runs its workers.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	blobapi "s3gram/internal/blobstore/api"
	blobkeys "s3gram/internal/blobstore/keys"
	blobrepo "s3gram/internal/blobstore/repo"
	blobservice "s3gram/internal/blobstore/service"
	"s3gram/internal/config"
	iamapi "s3gram/internal/iam/api"
	iamrepo "s3gram/internal/iam/repo"
	"s3gram/internal/iam/secrets"
	iamservice "s3gram/internal/iam/service"
	"s3gram/internal/platform/db"
	"s3gram/internal/platform/httpx"
	"s3gram/internal/platform/listen"
	"s3gram/internal/platform/wake"
	s3api "s3gram/internal/s3/api"
	s3repo "s3gram/internal/s3/repo"
	s3service "s3gram/internal/s3/service"
	tgapi "s3gram/internal/tgpool/api"
	"s3gram/internal/tgpool/driver/telegram"
	tgkeys "s3gram/internal/tgpool/keys"
	"s3gram/internal/tgpool/linkcheck"
	"s3gram/internal/tgpool/pool"
	"s3gram/internal/tgpool/registry"
	tgrepo "s3gram/internal/tgpool/repo"
	tgservice "s3gram/internal/tgpool/service"
	"s3gram/internal/tgpool/sweep"
)

// pingTimeout bounds the database ping of the health endpoint.
const pingTimeout = 3 * time.Second

// Run starts the application and serves until ctx ends or a server fails.
func Run(ctx context.Context, cfg config.Config) error {
	logger := httpx.NewLogger(cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(logger)

	if err := sweep.Clean(cfg.Storage.TmpDir()); err != nil {
		return fmt.Errorf("clean temp directory: %w", err)
	}
	if cfg.RunMigrations {
		if err := db.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrations: %w", err)
		}
		logger.Info("migrations applied")
	}
	dbPool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer dbPool.Close()

	// iam
	box, err := secrets.NewBox(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	iamSvc := iamservice.New(iamrepo.New(dbPool), box, iamservice.Options{
		Region:              cfg.S3.Region,
		BaseDomain:          cfg.S3.BaseDomain,
		MaxClockSkew:        cfg.Auth.MaxClockSkew,
		MasterToken:         cfg.Auth.MasterToken,
		RootAccessKeyID:     cfg.Auth.RootAccessKeyID,
		RootSecretAccessKey: cfg.Auth.RootSecretAccessKey,
	})
	created, err := iamSvc.EnsureRootKey(ctx)
	if err != nil {
		return fmt.Errorf("root access key: %w", err)
	}
	if created {
		logger.Info("root access key created", "access_key_id", cfg.Auth.RootAccessKeyID)
	}

	// tgpool
	sealer, err := tgkeys.New(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("token keys: %w", err)
	}
	tgStore := tgrepo.New(dbPool)
	t := cfg.Telegram
	reg := registry.New(pool.New(pool.Limits{
		BotInterval:   time.Second / time.Duration(t.BotMessagesPerSecond),
		ChatInterval:  t.ChatMinInterval,
		PairPerMinute: t.PairMessagesPerMinute,
		PairInterval:  t.PairMinInterval,

		ForwardBotSharePercent: t.ForwardBotSharePercent,
	}))
	writer := tgservice.NewWriter(tgStore, reg, sealer, wake.New("registry-reload", logger))
	health := tgservice.NewHealth(writer, logger)
	drv, err := telegram.New(telegram.Config{
		APIBase:         t.APIBase,
		MaxAttempts:     t.MaxAttempts,
		RetryBaseDelay:  t.RetryBaseDelay,
		APITimeout:      t.APITimeout,
		TransferTimeout: t.TransferTimeout,
		CacheMaxBytes:   cfg.Storage.CacheMaxBytes,
		CacheDir:        cfg.Storage.CacheDir(),
		TmpDir:          cfg.Storage.TmpDir(),
	}, reg, health, logger)
	if err != nil {
		return fmt.Errorf("telegram driver: %w", err)
	}
	checker := linkcheck.New(reg, drv, health, logger)
	scheduler := linkcheck.NewScheduler(reg, checker, t.RecheckMinInterval, t.RecheckMaxInterval, logger)
	ctl := tgservice.NewControl(writer, drv, scheduler, logger)
	deleter := tgservice.NewDeleter(tgStore, drv, wake.New("delete", logger), logger)
	writer.OnRebuild(deleter.Unpark)
	tgSvc := tgservice.New(drv, deleter, cfg.Storage.TmpDir(), cfg.Storage.MaxStoredFileBytes, logger)
	if err := ctl.Reload(ctx); err != nil {
		return fmt.Errorf("load registry: %w", err)
	}
	tg := tgservice.NewLocal(tgSvc, ctl)

	// blobstore
	wrapper, err := blobkeys.New(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("blob keys: %w", err)
	}
	blobStore := blobrepo.New(dbPool)
	poolHealth := blobservice.NewPoolHealth(blobStore, tg, wake.New("pool-health", logger), logger)
	availability := blobservice.NewAvailability(blobStore, poolHealth, wake.New("availability", logger), logger)
	blobSvc := blobservice.New(blobStore, wrapper, tg, poolHealth, blobservice.Options{
		ChunkSize:           cfg.Storage.ChunkSize,
		MaxConcurrentWrites: cfg.Storage.MaxConcurrentWrites,
		PackMaxBlobBytes:    cfg.Storage.PackMaxBlobBytes,
		MaxStoredFileBytes:  cfg.Storage.MaxStoredFileBytes,
		MaxLimitWait:        cfg.Storage.MaxLimitWait,
	}, logger)
	replicate := wake.New("replicate", logger)
	purge := wake.New("purge", logger)
	replicator := blobservice.NewReplicator(blobStore, tg, poolHealth, replicate, cfg.Storage.ReplicateConcurrency, logger)
	purger := blobservice.NewPurger(blobStore, tg, cfg.Storage.PurgeBatch, purge, logger)
	blobStore.OnDirty(availability.Signal)
	blobStore.OnDue(replicate.Notify)
	blobStore.OnPurgeable(purge.Notify)
	poolHealth.OnRead(availability.Signal)
	writer.OnWrite(poolHealth.Signal)
	// The placement is known before anything is served; the registry writes from here on signal a new read.
	if err := poolHealth.Refresh(ctx); err != nil {
		return fmt.Errorf("read pool health: %w", err)
	}

	// s3
	catalog := s3repo.New(dbPool)
	s3Svc := s3service.New(catalog, blobSvc, s3service.Options{
		Region:           cfg.S3.Region,
		MaxObjectBytes:   cfg.S3.MaxObjectBytes,
		IntentTTL:        cfg.S3.IntentTTL,
		MultipartTTL:     cfg.S3.MultipartTTL,
		AdmissionMaxWait: cfg.S3.AdmissionMaxWait,
		ReadLimitWait:    cfg.Storage.MaxLimitWait,
	})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(healthz(dbPool)))
	iamapi.New(iamSvc).Register(mux)
	tgapi.New(ctl, drv).Register(mux)
	blobapi.New(blobSvc, poolHealth).Register(mux)
	s3api.NewCtl(s3service.NewCatalog(catalog)).Register(mux)
	mux.Handle("/", httpx.NotFoundHandler())

	wrap := func(h http.Handler) http.Handler {
		return httpx.Chain(h, httpx.RequestID, httpx.Logging(logger), httpx.Recover(logger))
	}
	httpServer := httpx.NewServer(listen.HTTPAddr, wrap(mux), cfg.ReadHeaderTimeout)
	s3Server := httpx.NewServer(listen.S3Addr, wrap(s3api.New(s3Svc, cfg.S3.BaseDomain)), cfg.ReadHeaderTimeout)

	view := reg.Load()
	logger.Info("s3gram starting", "bots", len(view.Bots()), "chats", len(view.Chats()), "links", len(view.Links()),
		"chunk_size", cfg.Storage.ChunkSize)

	// The workers outlive the HTTP servers: a write that is still running at shutdown may wait for the packer.
	// Their context is therefore not derived from ctx.
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	for _, run := range []func(context.Context){
		deleter.Run,
		scheduler.Run,
		writer.RunRetry,
		poolHealth.Run,
		availability.Run,
		replicator.Run,
		purger.Run,
		blobSvc.RunPacker,
		s3Svc.RunIntentCleaner,
		s3Svc.RunMultipartExpirer,
	} {
		workers.Go(func() { run(workerCtx) })
	}

	err = serve(ctx, logger, httpServer, s3Server)
	stopWorkers()
	workers.Wait()
	return err
}

// serve runs the servers until ctx ends. The failure of one stops the others.
func serve(ctx context.Context, logger *slog.Logger, servers ...*http.Server) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, len(servers))
	for _, srv := range servers {
		go func() {
			defer stop()
			done <- httpx.Run(ctx, logger, srv)
		}()
	}
	var errs []error
	for range servers {
		errs = append(errs, <-done)
	}
	return errors.Join(errs...)
}

// healthz answers whether the database answers.
func healthz(pool *pgxpool.Pool) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			slog.ErrorContext(r.Context(), "health check failed", "err", err)
			return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "database unavailable")
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return nil
	}
}
