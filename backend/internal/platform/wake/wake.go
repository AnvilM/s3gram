// Package wake runs a background worker when there is work, told by an in-process signal.
//
// Postgres is the source of truth: a signal only means "there is work" and carries no data. A worker runs a round
// at start, on a signal and at the time its last round named.
package wake

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

const (
	// minBackoff and maxBackoff bound the wait after a failed round.
	minBackoff = 5 * time.Second
	maxBackoff = time.Hour
)

// Idle is the answer of a round that has no next due time: the worker waits for a signal.
const Idle time.Duration = -1

// ErrStalled is the answer of a round that left due work it could not settle.
var ErrStalled = errors.New("the round made no progress")

// Round does the work that is due. It returns the time until the next due work: zero when more is due at once,
// Idle when none is scheduled. A round that cannot settle due work returns an error, so that it is not run again
// at once.
type Round = func(ctx context.Context) (next time.Duration, err error)

// Signal is the signal of one worker.
type Signal struct {
	name  string
	log   *slog.Logger
	woken chan struct{}
}

// New creates the Signal of the worker called name.
func New(name string, log *slog.Logger) *Signal {
	return &Signal{name: name, log: log, woken: make(chan struct{}, 1)}
}

// Notify tells that there is work. It is called after the work is committed and never blocks. Signals that are
// not yet taken by the worker coalesce into one.
func (s *Signal) Notify() {
	select {
	case s.woken <- struct{}{}:
	default:
	}
}

// Run runs the rounds of the worker until ctx ends.
func (s *Signal) Run(ctx context.Context, round Round) {
	backoff := minBackoff
	for ctx.Err() == nil {
		// The round covers what was signalled so far; a signal during the round causes one more.
		select {
		case <-s.woken:
		default:
		}
		next, err := round(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.log.ErrorContext(ctx, "worker round failed", "worker", s.name, "retry_in", backoff, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, maxBackoff)
			continue
		}
		backoff = minBackoff
		if next == 0 {
			continue
		}
		var due <-chan time.Time
		if next > 0 {
			due = time.After(next)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.woken:
		case <-due:
		}
	}
}
