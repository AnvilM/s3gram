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

// Availability derives the availability of blobs from the pool health and the stored files. Its Run is the only
// code that writes it.
type Availability struct {
	repo      *repo.Repo
	health    *PoolHealth
	published func()
	log       *slog.Logger
	wake      *wake.Signal
	// done is the pool state that every stored blob was computed with; only Run uses it.
	done *poolState
}

// NewAvailability creates an Availability. published is called after events were committed.
func NewAvailability(r *repo.Repo, health *PoolHealth, published func(), signal *wake.Signal, log *slog.Logger) *Availability {
	return &Availability{repo: r, health: health, published: published, log: log, wake: signal}
}

// Signal tells that the pool health was read or that a group became dirty; it never blocks.
func (a *Availability) Signal() { a.wake.Notify() }

// Run recomputes until ctx ends: every stored blob after a change of the pool health, the blobs of dirty groups
// after a change of files. Nothing is computed before the pool health was read. A failure is retried with a backoff.
func (a *Availability) Run(ctx context.Context) { a.wake.Run(ctx, a.round) }

func (a *Availability) round(ctx context.Context) (time.Duration, error) {
	if state := a.health.state.Load(); state != nil {
		if err := a.recompute(ctx, state); err != nil {
			return 0, fmt.Errorf("recompute availability: %w", err)
		}
	}
	return wake.Idle, nil
}

func (a *Availability) recompute(ctx context.Context, state *poolState) error {
	pool := state.availabilityPool()
	var changed int64
	if a.done == nil || !state.sameAvailability(a.done) {
		n, err := a.repo.RecomputeAll(ctx, pool)
		if err != nil {
			return err
		}
		a.done = state
		changed += n
	}
	// What is committed is published even when the next step fails.
	defer func() {
		if changed > 0 {
			a.log.InfoContext(ctx, "availability of blobs changed", "blobs", changed)
			a.published()
		}
	}()
	n, err := a.repo.RecomputeDirty(ctx, pool)
	if err != nil {
		return err
	}
	changed += n
	return nil
}

// sameAvailability reports whether both states derive the same availability from the same files.
func (s *poolState) sameAvailability(o *poolState) bool {
	return maps.Equal(s.unreadableBots, o.unreadableBots) && maps.Equal(s.unreadableChats, o.unreadableChats) &&
		maps.Equal(s.deletedBots, o.deletedBots) && maps.Equal(s.deletedChats, o.deletedChats) &&
		maps.Equal(s.forwardableChats, o.forwardableChats)
}

func (s *poolState) availabilityPool() repo.Pool {
	return repo.Pool{
		UnreadableBots:   s.unreadableBots.union(nil),
		UnreadableChats:  s.unreadableChats.union(nil),
		DeletedBots:      s.deletedBots.union(nil),
		DeletedChats:     s.deletedChats.union(nil),
		ForwardableChats: s.forwardableChats.union(nil),
	}
}

// BlobStatesPage is one page of the blobs that are not ok.
type BlobStatesPage struct {
	Items []repo.BlobState
	// Next is the id to continue after; uuid.Nil on the last page.
	Next uuid.UUID
	// Watermark is the revision that every change up to is visible in this and the following pages; it is read
	// with the first page only.
	Watermark int64
}

// BlobStates returns up to limit stored blobs that are not ok, after the given id.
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
