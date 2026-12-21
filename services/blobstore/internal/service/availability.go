package service

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"project/blobstore/internal/platform/wake"
	"project/blobstore/internal/repo"
)

// Availability derives the availability of stored blobs from the stored files, the namespaces and the pool health. Its Run is the only
// code that writes it.
type Availability struct {
	repo      *repo.Repo
	health    *PoolHealth
	published func()
	log       *slog.Logger
	wake      *wake.Signal
	// done is the placement that every stored blob was computed with; only Run uses it.
	done *placement
}

// NewAvailability creates an Availability. published is called after events were committed.
func NewAvailability(r *repo.Repo, health *PoolHealth, published func(), signal *wake.Signal, log *slog.Logger) *Availability {
	return &Availability{repo: r, health: health, published: published, log: log, wake: signal}
}

// Signal tells that a new placement is in force or that a group became dirty; it never blocks.
func (a *Availability) Signal() { a.wake.Notify() }

// Run recomputes until ctx ends: every stored blob after a change of the placement, the blobs of dirty groups
// after a change of files. Nothing is computed before the pool health was read. A failure is retried with a backoff.
func (a *Availability) Run(ctx context.Context) { a.wake.Run(ctx, a.round) }

func (a *Availability) round(ctx context.Context) (time.Duration, error) {
	if p, ok := a.health.current(); ok {
		if err := a.recompute(ctx, p); err != nil {
			return 0, fmt.Errorf("recompute availability: %w", err)
		}
	}
	return wake.Idle, nil
}

func (a *Availability) recompute(ctx context.Context, p *placement) error {
	need := p.requirements()
	var changed int64
	// What is committed is published even when the next step fails.
	defer func() {
		if changed > 0 {
			a.log.InfoContext(ctx, "availability of blobs changed", "blobs", changed)
			a.published()
		}
	}()
	if a.done == nil || !p.sameAvailability(a.done) {
		n, err := a.repo.RecomputeAll(ctx, need)
		if err != nil {
			return err
		}
		a.done = p
		changed += n
	}
	n, err := a.repo.RecomputeDirty(ctx, need)
	if err != nil {
		return err
	}
	changed += n
	return nil
}

// sameAvailability reports whether both placements derive the same availability from the same files.
func (p *placement) sameAvailability(o *placement) bool {
	a, b := p.requirements(), o.requirements()
	return slices.Equal(a.LiveBots, b.LiveBots) && slices.Equal(a.LiveChats, b.LiveChats) &&
		maps.EqualFunc(p.byBucket, o.byBucket, func(x, y *namespace) bool {
			return slices.Equal(x.inboxChats, y.inboxChats) && slices.Equal(x.storageChats, y.storageChats)
		})
}

// BlobStatesPage is one page of the blobs that are not ok or whose erasure is not acknowledged.
type BlobStatesPage struct {
	Items []repo.BlobState
	// Next is the id to continue after; uuid.Nil on the last page.
	Next uuid.UUID
	// Watermark is the revision that every change up to is visible in this and the following pages; it is read
	// with the first page only.
	Watermark int64
}

// BlobStates returns up to limit such blobs after the given id.
func (s *Service) BlobStates(ctx context.Context, after uuid.UUID, limit int) (BlobStatesPage, error) {
	var page BlobStatesPage
	// The watermark is read before the items, so that every change up to it is visible in them.
	if after == uuid.Nil {
		rev, err := s.repo.AvailabilityRevision(ctx)
		if err != nil {
			return BlobStatesPage{}, err
		}
		page.Watermark = rev
	}
	items, err := s.repo.BlobStates(ctx, after, limit+1)
	if err != nil {
		return BlobStatesPage{}, err
	}
	if len(items) > limit {
		items = slices.Clip(items[:limit])
		page.Next = items[limit-1].ID
	}
	page.Items = items
	return page, nil
}
