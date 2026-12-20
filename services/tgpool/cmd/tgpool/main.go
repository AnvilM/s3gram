// Command tgpool is the only service that talks to Telegram: it stores, reads
// and deletes files in Telegram chats.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"project/tgpool/internal/api"
	"project/tgpool/internal/config"
	"project/tgpool/internal/driver/telegram"
	"project/tgpool/internal/platform/health"
	"project/tgpool/internal/platform/httpx"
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
	drv, err := newDriver(cfg, logger)
	if err != nil {
		return fmt.Errorf("telegram driver: %w", err)
	}
	go sweep.Run(ctx, logger, cfg.TmpDir(), cfg.TmpMaxAge, cfg.SweepInterval)

	svc := service.New(drv, cfg.TmpDir(), cfg.MaxFileBytes, logger)

	handler := httpx.Chain(api.New(svc),
		httpx.RequestID,
		httpx.Logging(logger),
		httpx.Recover(logger),
	)
	srv := httpx.NewServer(cfg.ListenAddr, handler, cfg.ReadHeaderTimeout)

	logger.Info("tgpool starting", "addr", cfg.ListenAddr, "bots", len(cfg.Telegram.BotIDs), "data_chats", len(cfg.Telegram.DataChats))
	return httpx.Run(ctx, logger, srv)
}

func newDriver(cfg config.Config, logger *slog.Logger) (*telegram.Driver, error) {
	t := cfg.Telegram
	bots := make([]telegram.Bot, len(t.BotIDs))
	for i := range bots {
		bots[i] = telegram.Bot{ID: t.BotIDs[i], Token: t.BotTokens[i]}
	}
	d, err := telegram.New(telegram.Config{
		APIBase:               t.APIBase,
		Bots:                  bots,
		DataChats:             t.DataChats,
		ControlChat:           t.ControlChat,
		ControlBotID:          t.ControlBotID,
		BotMessagesPerSecond:  t.BotMessagesPerSecond,
		ChatMinInterval:       t.ChatMinInterval,
		ChatMessagesPerMinute: t.ChatMessagesPerMinute,
		MaxAttempts:           t.MaxAttempts,
		RetryBaseDelay:        t.RetryBaseDelay,
		RetryAfterMax:         t.RetryAfterMax,
		APITimeout:            t.APITimeout,
		TransferTimeout:       t.TransferTimeout,
		CacheMaxBytes:         cfg.CacheMaxBytes,
		CacheDir:              cfg.CacheDir(),
		TmpDir:                cfg.TmpDir(),
	}, logger)
	if err != nil {
		return nil, err
	}
	return d, nil
}
