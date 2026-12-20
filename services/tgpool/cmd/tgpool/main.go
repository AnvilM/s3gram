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
	"project/tgpool/internal/platform/health"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/pool"
	"project/tgpool/internal/prober"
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
	}))
	writer := service.NewWriter(store, reg, sealer)
	health := service.NewHealth(writer, logger)
	drv, err := newDriver(cfg, reg, health, logger)
	if err != nil {
		return fmt.Errorf("telegram driver: %w", err)
	}
	go sweep.Run(ctx, logger, cfg.TmpDir(), cfg.TmpMaxAge, cfg.SweepInterval)

	probe := prober.New(reg, drv, health, cfg.ProbeInterval, logger)
	admin := service.NewAdmin(writer, drv, probe, logger)
	if _, err := admin.Seed(ctx, seedBots(cfg.Bootstrap), seedChats(cfg.Bootstrap)); err != nil {
		return fmt.Errorf("seed registry: %w", err)
	}
	if err := admin.Reload(ctx); err != nil {
		return fmt.Errorf("load registry: %w", err)
	}

	// The first round probes what the seed has just stored.
	go probe.Run(ctx)

	svc := service.New(drv, store, cfg.TmpDir(), cfg.MaxFileBytes, logger)

	handler := httpx.Chain(api.New(svc, admin),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	snap := reg.Load()
	logger.Info("tgpool starting", "addr", cfg.ListenAddr, "bots", len(snap.Bots()), "chats", len(snap.Chats()), "links", len(snap.Links()))
	return httpx.Run(ctx, logger, srv)
}

func newDriver(cfg config.Config, reg *registry.Registry, health telegram.HealthSink, logger *slog.Logger) (*telegram.Driver, error) {
	t := cfg.Telegram
	return telegram.New(telegram.Config{
		APIBase:         t.APIBase,
		MaxAttempts:     t.MaxAttempts,
		RetryBaseDelay:  t.RetryBaseDelay,
		RetryAfterMax:   t.RetryAfterMax,
		APITimeout:      t.APITimeout,
		TransferTimeout: t.TransferTimeout,
		CacheMaxBytes:   cfg.CacheMaxBytes,
		CacheDir:        cfg.CacheDir(),
		TmpDir:          cfg.TmpDir(),
	}, reg, health, logger)
}

func seedBots(b config.Bootstrap) []service.SeedBot {
	out := make([]service.SeedBot, len(b.Bots))
	for i, bot := range b.Bots {
		out[i] = service.SeedBot{ID: bot.ID, Token: bot.Token}
	}
	return out
}

func seedChats(b config.Bootstrap) []service.SeedChat {
	out := make([]service.SeedChat, len(b.Chats))
	for i, chat := range b.Chats {
		out[i] = service.SeedChat{ID: chat.ID, Role: chat.Role}
	}
	return out
}
