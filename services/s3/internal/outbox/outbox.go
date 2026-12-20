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
	repo     *repo.Repo
	blobs    BlobDeleter
	interval time.Duration
	batch    int
}

// New creates a Processor. interval is the period of Run and batch the number
// of rows taken per round.
func New(r *repo.Repo, blobs BlobDeleter, interval time.Duration, batch int) *Processor {
	return &Processor{repo: r, blobs: blobs, interval: interval, batch: batch}
}

// Deliver tries the rows with the ids once, right after the transaction that
// wrote them. A failed row is left untouched for Run.
func (p *Processor) Deliver(ctx context.Context, ids []int64) {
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

// Run delivers due rows every interval until ctx is cancelled. A failed row is
// postponed with exponential backoff; an error never stops the loop.
func (p *Processor) Run(ctx context.Context) {
	// INV OBJ-14: a worker stops only when its context is cancelled; an error ends a round, never the loop.
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		p.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// drain works through the due rows, one batch after another while batches are full.
func (p *Processor) drain(ctx context.Context) {
	for ctx.Err() == nil {
		rows, err := p.repo.DueOutbox(ctx, p.batch)
		if err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "load due outbox rows failed", "err", err)
			}
			return
		}
		settled := 0
		for _, row := range rows {
			if ctx.Err() != nil {
				return
			}
			if p.settle(ctx, row) {
				settled++
			}
		}
		// A row that could be neither completed nor postponed stays due; stop instead of spinning on it.
		if len(rows) < p.batch || settled < len(rows) {
			return
		}
	}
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
