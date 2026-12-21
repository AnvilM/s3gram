// Package outbox delivers the cleanup that follows a committed catalog change.
// The rows are written in the transaction of the change; a delivery right after
// the commit is an optimization, the worker is what guarantees that every row
// is delivered.
package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"project/s3/internal/platform/wake"
	"project/s3/internal/repo"
)

// KindBlobDelete is the outbox kind that tells blobstore to delete a blob. Its
// payload is {"blob_id": "<uuid>"}.
const KindBlobDelete = "blob.delete"

const (
	minBackoff = 5 * time.Second
	maxBackoff = time.Hour
)

// BlobDeleter deletes a blob in blobstore. Deleting an unknown blob succeeds.
type BlobDeleter interface {
	Delete(ctx context.Context, id uuid.UUID) error
}

// Processor delivers outbox rows.
type Processor struct {
	repo  *repo.Repo
	blobs BlobDeleter
	wake  *wake.Signal
	batch int
}

// New creates a Processor. batch is the number of rows taken per round.
func New(r *repo.Repo, blobs BlobDeleter, signal *wake.Signal, batch int) *Processor {
	return &Processor{repo: r, blobs: blobs, wake: signal, batch: batch}
}

// Deliver tries the rows with the ids once, right after the transaction that
// wrote them, and then signals the worker. A failed row is left untouched for Run.
func (p *Processor) Deliver(ctx context.Context, ids []int64) {
	// The worker is signalled after this attempt, so that it does not deliver the same rows at the same time.
	defer p.wake.Notify()
	rows, err := p.repo.OutboxByIDs(ctx, ids)
	if err != nil {
		slog.WarnContext(ctx, "load outbox rows failed", "err", err)
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		if err := p.execute(ctx, row); err != nil {
			slog.DebugContext(ctx, "inline outbox delivery failed", "outbox_id", row.ID, "kind", row.Kind, "err", err)
			continue
		}
		// INV OBJ-15: an outbox row is removed only after its delivery succeeded.
		if err := p.repo.CompleteOutbox(ctx, row.ID); err != nil {
			slog.WarnContext(ctx, "complete outbox row failed", "outbox_id", row.ID, "err", err)
		}
	}
}

// Run delivers due rows until ctx is cancelled: when rows are written and at the earliest next attempt. A failed
// row is postponed with exponential backoff; an error never stops the loop.
func (p *Processor) Run(ctx context.Context) {
	// INV OBJ-14: a worker stops only when its context is cancelled; an error ends a round, never the loop.
	p.wake.Run(ctx, p.round)
}

// round works through one batch of due rows.
func (p *Processor) round(ctx context.Context) (time.Duration, error) {
	rows, err := p.repo.DueOutbox(ctx, p.batch)
	if err != nil {
		return 0, fmt.Errorf("load due outbox rows: %w", err)
	}
	settled := 0
	for _, row := range rows {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if p.settle(ctx, row) {
			settled++
		}
	}
	// A row that could be neither completed nor postponed stays due; back off instead of spinning on it.
	if settled < len(rows) {
		return 0, wake.ErrStalled
	}
	if len(rows) >= p.batch {
		return 0, nil
	}
	wait, ok, err := p.repo.NextOutbox(ctx)
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return wake.Idle, nil
	}
	return wait, nil
}

// settle delivers a row and then removes it, or postpones it. It reports
// whether the row left the due set.
func (p *Processor) settle(ctx context.Context, row repo.OutboxRow) bool {
	if err := p.execute(ctx, row); err != nil {
		if ctx.Err() != nil {
			return false
		}
		delay := backoff(row.Attempts)
		slog.WarnContext(ctx, "outbox delivery failed",
			"outbox_id", row.ID, "kind", row.Kind, "attempts", row.Attempts+1, "retry_in", delay, "err", err)
		if err := p.repo.FailOutbox(ctx, row.ID, delay); err != nil {
			slog.ErrorContext(ctx, "postpone outbox row failed", "outbox_id", row.ID, "err", err)
			return false
		}
		return true
	}
	// INV OBJ-15: an outbox row is removed only after its delivery succeeded.
	if err := p.repo.CompleteOutbox(ctx, row.ID); err != nil {
		slog.ErrorContext(ctx, "complete outbox row failed", "outbox_id", row.ID, "err", err)
		return false
	}
	return true
}

// execute performs the cleanup a row stands for.
func (p *Processor) execute(ctx context.Context, row repo.OutboxRow) error {
	switch row.Kind {
	case KindBlobDelete:
		id, err := uuid.Parse(row.Payload["blob_id"])
		if err != nil {
			return fmt.Errorf("%s payload: %w", row.Kind, err)
		}
		return p.blobs.Delete(ctx, id)
	default:
		return fmt.Errorf("unknown outbox kind %q", row.Kind)
	}
}

// backoff is the delay after a row failed attempts times before: 5 s, doubling, at most 1 h.
func backoff(attempts int) time.Duration {
	d := minBackoff
	for i := 0; i < attempts && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}
