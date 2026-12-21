// Package wake runs a background worker when there is work, told over Redis Pub/Sub.
//
// Postgres is the source of truth: a message only means "there is work" and carries no data. A worker runs a round
// at start, on every subscription of its channel, on a message and at the time its last round named. A message that
// could not be published is published again until it succeeds.
package wake

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// minBackoff and maxBackoff bound the wait after a failed round or publish.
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

// Signal is the channel of one worker.
type Signal struct {
	rdb     *redis.Client
	channel string
	log     *slog.Logger
	pending chan struct{}
}

// New creates the Signal of the worker that listens on channel, named "<service>:wake:<worker>".
func New(rdb *redis.Client, channel string, log *slog.Logger) *Signal {
	return &Signal{rdb: rdb, channel: channel, log: log, pending: make(chan struct{}, 1)}
}

// Notify tells that there is work. It is called after the work is committed and never blocks.
func (s *Signal) Notify() { poke(s.pending) }

// Run runs the rounds of the worker and publishes its notifications until ctx ends.
func (s *Signal) Run(ctx context.Context, round Round) {
	// The subscription comes before the first round, so that no work falls between the two.
	sub := s.rdb.Subscribe(ctx, s.channel)
	messages := sub.ChannelWithSubscriptions()

	woken := make(chan struct{}, 1)
	// A subscription ends the wait after a failure of the worker and of the publisher: Redis is reachable.
	subscribed := make(chan struct{}, 1)
	reachable := make(chan struct{}, 1)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for m := range messages {
			switch m.(type) {
			case *redis.Subscription:
				poke(subscribed)
				poke(reachable)
			case *redis.Message:
				poke(woken)
			}
		}
	}()
	go func() {
		defer wg.Done()
		s.publish(ctx, reachable)
	}()

	s.work(ctx, round, woken, subscribed)
	// Closing the subscription ends the listener. The client may be closed already.
	_ = sub.Close()
	wg.Wait()
}

func (s *Signal) work(ctx context.Context, round Round, woken, subscribed <-chan struct{}) {
	backoff := minBackoff
	for ctx.Err() == nil {
		// The round covers what was signalled so far; a signal during the round causes one more.
		drain(woken)
		drain(subscribed)
		next, err := round(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.log.ErrorContext(ctx, "worker round failed", "worker", s.channel, "retry_in", backoff, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-subscribed:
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
		case <-woken:
		case <-subscribed:
		case <-due:
		}
	}
}

// publish sends the pending notifications. A failed one is sent again with a backoff.
func (s *Signal) publish(ctx context.Context, reachable <-chan struct{}) {
	backoff := minBackoff
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.pending:
		}
		for {
			err := s.rdb.Publish(ctx, s.channel, "").Err()
			if err == nil || ctx.Err() != nil {
				break
			}
			s.log.WarnContext(ctx, "publish wake signal failed", "channel", s.channel, "retry_in", backoff, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-reachable:
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, maxBackoff)
		}
		backoff = minBackoff
	}
}

func poke(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func drain(c <-chan struct{}) {
	select {
	case <-c:
	default:
	}
}
