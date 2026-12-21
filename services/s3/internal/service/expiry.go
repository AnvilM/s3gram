package service

import (
	"context"
	"log/slog"
	"time"

	"project/s3/internal/platform/wake"
)

const (
	// minExpiryBackoff and maxExpiryBackoff bound the wait after a failed round of a TTL worker.
	minExpiryBackoff = 5 * time.Second
	maxExpiryBackoff = time.Hour
)

// runExpiry runs round at start and then after the time it names, until ctx is cancelled. A round that fails or
// leaves expired rows behind is run again with a backoff. No signal ends a wait: a row written during one expires
// after it.
func runExpiry(ctx context.Context, worker string, round wake.Round) {
	// INV OBJ-14: a worker stops only when its context is cancelled; an error ends a round, never the loop.
	backoff := minExpiryBackoff
	for ctx.Err() == nil {
		next, err := round(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "worker round failed", "worker", worker, "retry_in", backoff, "err", err)
			next, backoff = backoff, min(2*backoff, maxExpiryBackoff)
		} else {
			backoff = minExpiryBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}
