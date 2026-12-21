package events

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// readBatch is the number of entries one read takes.
	readBatch = 100
	// blockTime is how long a read waits for a new entry before it asks again.
	blockTime = 30 * time.Second
)

// Message is an entry of a stream.
type Message struct {
	// ID is the id of the entry in the stream.
	ID string
	// Fields are the fields of the entry.
	Fields map[string]string
}

// Handler applies an event. It returns nil only after the change is committed, because the entry is acknowledged
// then. A duplicate must be harmless.
type Handler func(ctx context.Context, m Message) error

// Reconcile brings the consumer in line with the source of the events over HTTP.
type Reconcile func(ctx context.Context) error

// Consumer reads one stream through a consumer group with a stable consumer name.
type Consumer struct {
	rdb       *redis.Client
	stream    string
	group     string
	name      string
	handle    Handler
	reconcile Reconcile
	log       *slog.Logger
}

// NewConsumer creates a Consumer.
func NewConsumer(rdb *redis.Client, stream, group, name string, handle Handler, reconcile Reconcile, log *slog.Logger) *Consumer {
	return &Consumer{rdb: rdb, stream: stream, group: group, name: name, handle: handle, reconcile: reconcile, log: log}
}

// Run consumes until ctx ends. Every session creates the group first and then reconciles, so a restart, a lost
// connection, a group that Redis lost and a stream that was trimmed past the last entry read all end in the same
// state. A failed session is retried with a backoff.
func (c *Consumer) Run(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		err := c.session(ctx, func() { failures = 0 })
		if ctx.Err() != nil {
			return
		}
		c.log.WarnContext(ctx, "event consumer session ended", "stream", c.stream, "err", err)
		if sleep(ctx, backoff(failures)) != nil {
			return
		}
		failures++
	}
}

// session runs until a failure. ready is called once the group exists and the reconciliation is done.
func (c *Consumer) session(ctx context.Context, ready func()) error {
	// The group is created before the source is read, so that no event falls between the two.
	if err := c.rdb.XGroupCreateMkStream(ctx, c.stream, c.group, "$").Err(); err != nil && !isBusyGroup(err) {
		return fmt.Errorf("create group: %w", err)
	}
	// The last entry of the stream at this point is covered by the reconciliation.
	newest, err := c.rdb.XRevRangeN(ctx, c.stream, "+", "-", 1).Result()
	if err != nil {
		return fmt.Errorf("read the newest entry: %w", err)
	}
	var last string
	if len(newest) > 0 {
		last = newest[0].ID
	}
	if err := c.reconcile(ctx); err != nil {
		return fmt.Errorf("reconcile: %w", err)
	}
	ready()
	// Entries that were delivered to this consumer and not acknowledged come first.
	for {
		n, _, err := c.step(ctx, "0", -1)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	for ctx.Err() == nil {
		if err := c.checkTrimmed(ctx, last); err != nil {
			return err
		}
		_, read, err := c.step(ctx, ">", blockTime)
		if err != nil {
			return err
		}
		if read != "" {
			last = read
		}
	}
	return ctx.Err()
}

// step reads one batch from id, applies it and acknowledges each entry after its change is committed. A negative
// block does not wait. It returns the number of entries and the id of the last one.
func (c *Consumer) step(ctx context.Context, id string, block time.Duration) (n int, last string, err error) {
	res, err := c.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    c.group,
		Consumer: c.name,
		Streams:  []string{c.stream, id},
		Count:    readBatch,
		Block:    block,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("read stream: %w", err)
	}
	for _, s := range res {
		for _, m := range s.Messages {
			n++
			last = m.ID
			if m.Values != nil {
				msg := Message{ID: m.ID, Fields: make(map[string]string, len(m.Values))}
				for k, v := range m.Values {
					msg.Fields[k] = stringValue(v)
				}
				if err := c.handle(ctx, msg); err != nil {
					return n, last, fmt.Errorf("apply event %s: %w", m.ID, err)
				}
			}
			if err := c.rdb.XAck(ctx, c.stream, c.group, m.ID).Err(); err != nil {
				return n, last, fmt.Errorf("acknowledge event %s: %w", m.ID, err)
			}
		}
	}
	return n, last, nil
}

// checkTrimmed fails when the oldest entry of the stream is newer than the last one read: entries may be lost, and
// the next session reconciles. An empty last checks nothing.
func (c *Consumer) checkTrimmed(ctx context.Context, last string) error {
	if last == "" {
		return nil
	}
	oldest, err := c.rdb.XRangeN(ctx, c.stream, "-", "+", 1).Result()
	if err != nil {
		return fmt.Errorf("read the oldest entry: %w", err)
	}
	if len(oldest) > 0 && newerID(oldest[0].ID, last) {
		return errors.New("the stream is trimmed past the last entry read")
	}
	return nil
}

// newerID reports whether the stream entry id a is after b. An id is "<milliseconds>-<sequence>".
func newerID(a, b string) bool {
	aTime, aSeq := splitID(a)
	bTime, bSeq := splitID(b)
	return aTime > bTime || (aTime == bTime && aSeq > bSeq)
}

func splitID(id string) (ms, seq uint64) {
	first, second, _ := strings.Cut(id, "-")
	ms, _ = strconv.ParseUint(first, 10, 64)
	seq, _ = strconv.ParseUint(second, 10, 64)
	return ms, seq
}
