// Package events carries events between services over Redis Streams.
//
// A publisher writes every event to a table in the transaction of the change and a Relay moves the rows to the
// stream. A Consumer reads a stream through a consumer group, applies each event and acknowledges it only after the
// change is committed. Redis is never the source of truth: a Consumer reconciles with the source of the events over
// HTTP whenever it may have missed some.
package events

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// minBackoff and maxBackoff bound the wait after a failure of a relay or a consumer.
	minBackoff = time.Second
	maxBackoff = time.Minute
)

// Open creates a Redis client for url. It does not connect; each call connects when it is made, so a service
// starts while Redis is down.
func Open(url string) (*redis.Client, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, errors.New("invalid Redis URL")
	}
	return redis.NewClient(opts), nil
}

// backoff is the wait after the given number of earlier failures: one second, doubling up to a minute.
func backoff(failures int) time.Duration {
	wait := minBackoff
	for i := 0; i < failures && wait < maxBackoff; i++ {
		wait *= 2
	}
	return min(wait, maxBackoff)
}

// sleep waits for d or until ctx ends, and returns the error of ctx in that case.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// stringValue renders a field of a stream entry.
func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func isBusyGroup(err error) bool { return err != nil && strings.HasPrefix(err.Error(), "BUSYGROUP") }
