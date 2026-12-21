package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// maxStreamLen is the approximate length a stream is trimmed to.
	maxStreamLen = 100000
	// relayBatch is the number of outbox rows one flush takes.
	relayBatch = 100
)

// Row is a row of an outbox table: an event that is committed and not yet in its stream.
type Row struct {
	ID     int64
	Stream string
	// Payload is a JSON object; each member becomes a field of the stream entry.
	Payload []byte
}

// Source is the outbox table of a publisher.
type Source interface {
	// Pending returns up to limit rows in id order.
	Pending(ctx context.Context, limit int) ([]Row, error)
	// Remove deletes rows that are in their stream.
	Remove(ctx context.Context, ids []int64) error
}

// Gate runs before the outbox is read. It returns a function that ends the hold, or an error that makes the relay
// wait and try again.
type Gate func(ctx context.Context) (release func(), err error)

// Waker runs the rounds of a worker when there is work; internal/platform/wake implements it.
type Waker interface {
	// Notify tells that there is work; it never blocks.
	Notify()
	// Run runs rounds until ctx ends. A round answers the time until the next due work, zero for at once and a
	// negative value for none.
	Run(ctx context.Context, round func(ctx context.Context) (next time.Duration, err error))
}

// Relay moves outbox rows to their streams in id order. It runs when an event is committed (Signal) and at start,
// and again with a backoff after a failure; it never polls.
type Relay struct {
	rdb   *redis.Client
	src   Source
	gate  Gate
	log   *slog.Logger
	waker Waker
}

// NewRelay creates a Relay. A nil gate holds nothing.
func NewRelay(rdb *redis.Client, src Source, gate Gate, waker Waker, log *slog.Logger) *Relay {
	return &Relay{rdb: rdb, src: src, gate: gate, waker: waker, log: log}
}

// Signal tells the relay that an event was committed; it never blocks.
func (r *Relay) Signal() { r.waker.Notify() }

// Run relays until ctx ends.
func (r *Relay) Run(ctx context.Context) { r.waker.Run(ctx, r.round) }

// round flushes one batch. It stops at the first failure, so the order of the rows is kept.
func (r *Relay) round(ctx context.Context) (time.Duration, error) {
	more, err := r.flush(ctx)
	switch {
	case err != nil:
		return 0, err
	case more:
		return 0, nil
	}
	return -1, nil
}

// flush sends one batch. It reports whether the batch was full, so more rows may wait.
func (r *Relay) flush(ctx context.Context) (more bool, err error) {
	rows, err := r.read(ctx)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	sent := make([]int64, 0, len(rows))
	for _, row := range rows {
		values, err := fields(row.Payload)
		if err == nil {
			err = r.rdb.XAdd(ctx, &redis.XAddArgs{Stream: row.Stream, MaxLen: maxStreamLen, Approx: true, Values: values}).Err()
		}
		if err != nil {
			r.remove(ctx, sent)
			return false, fmt.Errorf("send event %d: %w", row.ID, err)
		}
		sent = append(sent, row.ID)
	}
	if err := r.src.Remove(ctx, sent); err != nil {
		return false, fmt.Errorf("remove sent events: %w", err)
	}
	return len(rows) == relayBatch, nil
}

// read takes the next rows while the gate holds.
func (r *Relay) read(ctx context.Context) ([]Row, error) {
	if r.gate != nil {
		release, err := r.gate(ctx)
		if err != nil {
			return nil, fmt.Errorf("gate: %w", err)
		}
		defer release()
	}
	return r.src.Pending(ctx, relayBatch)
}

// remove drops the rows that are sent; a failure leaves them to be sent again, which is harmless.
func (r *Relay) remove(ctx context.Context, ids []int64) {
	if len(ids) == 0 {
		return
	}
	if err := r.src.Remove(ctx, ids); err != nil {
		r.log.WarnContext(ctx, "remove sent events failed", "err", err)
	}
}

// fields turns a JSON object into the fields of a stream entry.
func fields(payload []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("decode payload: %w", err)
	}
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		out[k] = stringValue(v)
	}
	return out, nil
}
