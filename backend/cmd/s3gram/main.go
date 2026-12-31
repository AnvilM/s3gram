// Command s3gram serves the S3 protocol and the management routes, and keeps the objects in Telegram chats.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"s3gram/internal/app"
	"s3gram/internal/config"
	"s3gram/internal/platform/health"
)

func main() {
	if health.IsCommand(os.Args) {
		os.Exit(health.Run())
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "s3gram:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return app.Run(ctx, cfg)
}
