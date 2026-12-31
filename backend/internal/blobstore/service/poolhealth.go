package service

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"s3gram/internal/platform/wake"
	"s3gram/internal/blobstore/repo"
	"s3gram/internal/tgpool/registry"
)

// PoolHealth follows the registry of tgpool and the stored placement and publishes both as one snapshot. It reads
// the pool health before anything is served, on each signal of a registry write and on each placement write. It
// never changes the state of a stored file.
type PoolHealth struct {
	repo *repo.Repo
	tg   Pool
	log  *slog.Logger

	// state is the placement in force; set by the first Refresh.
	state atomic.Pointer[placement]
	// wake wakes Run after a registry write.
	wake *wake.Signal

	// refreshing lets one read or placement write run at a time, so that an older answer never replaces a newer
	// one and a write is never pruned by an answer that is older than it.
	refreshing sync.Mutex
	// onRead is called after a new placement is in force.
	onRead func()

	// gate keeps a new placement from arriving while the end of a repair is recorded.
	gate sync.RWMutex
	// generation counts the placements; gate guards it.
	generation uint64
}

// NewPoolHealth creates a PoolHealth.
func NewPoolHealth(r *repo.Repo, tg Pool, signal *wake.Signal, log *slog.Logger) *PoolHealth {
	return &PoolHealth{repo: r, tg: tg, wake: signal, log: log, onRead: func() {}}
}

// current returns the placement in force. Refresh succeeds once before any other use of the PoolHealth.
func (h *PoolHealth) current() *placement { return h.state.Load() }

// Requirements returns what the repository judges groups with.
func (h *PoolHealth) Requirements() repo.Requirements { return h.current().requirements() }

// OnRead sets the function that is called after each new placement. It is set before the first read.
func (h *PoolHealth) OnRead(f func()) { h.onRead = f }

// Generation identifies the placement that is in force.
func (h *PoolHealth) Generation() uint64 {
	h.gate.RLock()
	defer h.gate.RUnlock()
	return h.generation
}

// Settle runs record while no new placement can arrive. changed reports whether one arrived after since was taken.
func (h *PoolHealth) Settle(since uint64, record func(changed bool)) {
	h.gate.RLock()
	defer h.gate.RUnlock()
	record(h.generation != since)
}

// Signal tells that the registry changed; it never blocks.
func (h *PoolHealth) Signal() { h.wake.Notify() }

// Run reads the pool health on each signal until ctx ends. A failed read is made again with a backoff.
func (h *PoolHealth) Run(ctx context.Context) {
	h.wake.Run(ctx, func(ctx context.Context) (time.Duration, error) {
		if err := h.Refresh(ctx); err != nil {
			return 0, err
		}
		return wake.Idle, nil
	})
}

// Refresh reads the pool health and applies it. It returns nil only after its consequences are committed. A read
// that fails keeps the last known placement.
func (h *PoolHealth) Refresh(ctx context.Context) error {
	h.refreshing.Lock()
	defer h.refreshing.Unlock()

	return h.apply(ctx, h.tg.PoolHealth())
}

// apply removes the members that the registry does not know, then publishes the placement. refreshing is held.
func (h *PoolHealth) apply(ctx context.Context, answer registry.PoolHealth) error {
	// A member is bound to one registration: an entity that is registered again does not return by itself.
	bots, chats := registered(answer)
	if err := h.repo.PruneMembers(ctx, bots, chats); err != nil {
		return err
	}
	return h.publish(ctx, answer)
}

// publish puts the answer and the stored placement in force and makes due every parked group
// that misses a requirement. refreshing is held.
func (h *PoolHealth) publish(ctx context.Context, answer registry.PoolHealth) error {
	stored, err := h.repo.Placement(ctx)
	if err != nil {
		return err
	}
	next := newPlacement(answer, stored)
	h.gate.Lock()
	h.state.Store(next)
	h.generation++
	h.gate.Unlock()
	h.onRead()

	groups, err := h.repo.UnparkGroups(ctx, next.requirements())
	if err != nil {
		return err
	}
	if groups > 0 {
		h.log.InfoContext(ctx, "parked groups that miss a requirement made due", "groups", groups)
	}
	return nil
}
