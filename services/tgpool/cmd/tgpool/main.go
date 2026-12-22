// Command tgpool is the only service that talks to Telegram: it stores, reads
// and deletes files in Telegram chats, through the bots and chats of its registry.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"project/tgpool/internal/api"
	"project/tgpool/internal/config"
	"project/tgpool/internal/driver/telegram"
	"project/tgpool/internal/keys"
	"project/tgpool/internal/linkcheck"
	"project/tgpool/internal/platform/events"
	"project/tgpool/internal/platform/health"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/platform/wake"
	"project/tgpool/internal/pool"
	"project/tgpool/internal/registry"
	"project/tgpool/internal/repo"
	"project/tgpool/internal/service"
	"project/tgpool/internal/sweep"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run("TGPOOL_LISTEN_ADDR"))
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "tgpool:", err)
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

	if err := sweep.Clean(cfg.TmpDir()); err != nil {
		return fmt.Errorf("clean temp directory: %w", err)
	}
	sealer, err := keys.New(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("keys: %w", err)
	}

	if cfg.RunMigrations {
		if err := repo.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return fmt.Errorf("migrations: %w", err)
		}
		logger.Info("migrations applied")
	}
	dbPool, err := repo.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer dbPool.Close()

	store := repo.New(dbPool)

	t := cfg.Telegram
	reg := registry.New(pool.New(pool.Limits{
		BotInterval:   time.Second / time.Duration(t.BotMessagesPerSecond),
		ChatInterval:  t.ChatMinInterval,
		PairPerMinute: t.PairMessagesPerMinute,
		PairInterval:  t.PairMinInterval,

		ForwardBotSharePercent: t.ForwardBotSharePercent,
	}))
	writer := service.NewWriter(store, reg, sealer)
	health := service.NewHealth(writer, logger)
	drv, err := newDriver(cfg, reg, health, logger)
	if err != nil {
		return fmt.Errorf("telegram driver: %w", err)
	}

	checker := linkcheck.New(reg, drv, health, logger)
	scheduler := linkcheck.NewScheduler(reg, checker, cfg.RecheckMinInterval, cfg.RecheckMaxInterval, logger)
	ctl := service.NewControl(writer, drv, scheduler, logger)
	rdb, err := events.Open(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer rdb.Close()
	deleter := service.NewDeleter(store, drv, wake.New(rdb, "tgpool:wake:delete", logger), logger)
	writer.OnRebuild(deleter.Unpark)
	relay := events.NewRelay(rdb, store.EventSource(), writer.Gate, wake.New(rdb, "tgpool:wake:relay", logger), logger)
	writer.OnWrite(relay.Signal)
	if err := ctl.Reload(ctx); err != nil {
		return fmt.Errorf("load registry: %w", err)
	}

	svc := service.New(drv, store, deleter, cfg.TmpDir(), cfg.MaxFileBytes, logger)

	handler := httpx.Chain(api.New(svc, ctl, drv),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	view := reg.Load()
	logger.Info("tgpool starting", "addr", cfg.ListenAddr, "bots", len(view.Bots()), "chats", len(view.Chats()), "links", len(view.Links()))

	// The workers stop with the server and are awaited before the database pool closes.
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		deleter.Run(workerCtx)
	}()
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		relay.Run(workerCtx)
	}()
	recheckDone := make(chan struct{})
	go func() {
		defer close(recheckDone)
		scheduler.Run(workerCtx)
	}()
	err = httpx.Run(ctx, logger, srv)
	stopWorker()
	<-workerDone
	<-relayDone
	<-recheckDone
	return err
}

func newDriver(cfg config.Config, reg *registry.Registry, health telegram.HealthSink, logger *slog.Logger) (*telegram.Driver, error) {
	t := cfg.Telegram
	return telegram.New(telegram.Config{
		APIBase:         t.APIBase,
		MaxAttempts:     t.MaxAttempts,
		RetryBaseDelay:  t.RetryBaseDelay,
		APITimeout:      t.APITimeout,
		TransferTimeout: t.TransferTimeout,
		CacheMaxBytes:   cfg.CacheMaxBytes,
		CacheDir:        cfg.CacheDir(),
		TmpDir:          cfg.TmpDir(),
	}, reg, health, logger)
}
