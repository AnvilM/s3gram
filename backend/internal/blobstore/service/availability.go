package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"s3gram/internal/blobstore/repo"
	"s3gram/internal/platform/wake"
)

// Availability derives the availability of stored blobs from the stored files, the placement and the pool health.
// Its Run is the only code that writes it.
type Availability struct {
	repo   *repo.Repo
	health *PoolHealth
	log    *slog.Logger
	wake   *wake.Signal
	// done is the placement that every stored blob was computed with; only Run uses it.
	done *placement
}

// NewAvailability creates an Availability.
func NewAvailability(r *repo.Repo, health *PoolHealth, signal *wake.Signal, log *slog.Logger) *Availability {
	return &Availability{repo: r, health: health, log: log, wake: signal}
}

// Signal tells that a new placement is in force or that a group became dirty; it never blocks.
func (a *Availability) Signal() { a.wake.Notify() }

// Run recomputes until ctx ends: every stored blob after a change of the placement, the blobs of dirty groups
// after a change of files. A failure is retried with a backoff.
func (a *Availability) Run(ctx context.Context) { a.wake.Run(ctx, a.round) }

func (a *Availability) round(ctx context.Context) (time.Duration, error) {
	if err := a.recompute(ctx, a.health.current()); err != nil {
		return 0, fmt.Errorf("recompute availability: %w", err)
	}
	return wake.Idle, nil
}

func (a *Availability) recompute(ctx context.Context, p *placement) error {
	need := p.requirements()
	var changed int64
	// What is committed is logged even when the next step fails.
	defer func() {
		if changed > 0 {
			a.log.InfoContext(ctx, "availability of blobs changed", "blobs", changed)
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
		slices.Equal(p.set.inboxChats, o.set.inboxChats) && slices.Equal(p.set.storageChats, o.set.storageChats)
}
