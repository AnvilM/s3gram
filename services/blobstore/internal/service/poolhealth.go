package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/events"
	"project/blobstore/internal/repo"
)

// healthRetryMax is the longest wait between two attempts of the first read of the pool health.
const healthRetryMax = time.Minute

// PoolHealth follows the registry of tgpool and the namespaces and publishes both as one placement. It reads the
// pool health at the start, on each pool event, on reconciliation and on each namespace write. It never changes
// the state of a stored file.
type PoolHealth struct {
	repo *repo.Repo
	tg   *tgpool.Client
	log  *slog.Logger

	// state is the placement in force; nil until the first answer of tgpool.
	state atomic.Pointer[placement]
	// applied is the revision of the last read that is fully applied.
	applied atomic.Int64

	// refreshing lets one read or namespace write run at a time, so that an older answer never replaces a newer
	// one and a write is never pruned by an answer that is older than it.
	refreshing sync.Mutex
	// onRead is called after a new placement is in force.
	onRead func()
	// onErase is called after events of erased blobs were committed.
	onErase func()

	// gate keeps a new placement from arriving while the end of a repair is recorded.
	gate sync.RWMutex
	// generation counts the placements; gate guards it.
	generation uint64
}

// NewPoolHealth creates a PoolHealth.
func NewPoolHealth(r *repo.Repo, tg *tgpool.Client, log *slog.Logger) *PoolHealth {
	return &PoolHealth{repo: r, tg: tg, log: log, onRead: func() {}, onErase: func() {}}
}

// current returns the placement in force. ok is false before the pool health was read.
func (h *PoolHealth) current() (p *placement, ok bool) {
	p = h.state.Load()
	return p, p != nil
}

// Requirements returns what the repository judges groups with. ok is false before the pool health was read.
func (h *PoolHealth) Requirements() (need repo.Requirements, ok bool) {
	p, ok := h.current()
	if !ok {
		return repo.Requirements{StorageChats: []int64{}, LiveBots: []int64{}, LiveChats: []int64{}}, false
	}
	return p.requirements(), true
}

// OnRead sets the function that is called after each new placement. It is set before the first read.
func (h *PoolHealth) OnRead(f func()) { h.onRead = f }

// OnErase sets the function that is called after a namespace was erased. It is set before the HTTP server starts.
func (h *PoolHealth) OnErase(f func()) { h.onErase = f }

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

// Run reads the pool health at the start, retrying with a backoff until one read succeeded. It does not depend
// on the event stream.
func (h *PoolHealth) Run(ctx context.Context) {
	wait := time.Second
	for h.state.Load() == nil {
		err := h.Refresh(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		h.log.WarnContext(ctx, "first read of the pool health failed", "err", err)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		wait = min(2*wait, healthRetryMax)
	}
}

// Apply handles a pool event. An event whose revision is applied already changes nothing.
func (h *PoolHealth) Apply(ctx context.Context, m events.Message) error {
	rev, err := strconv.ParseInt(m.Fields["revision"], 10, 64)
	if err == nil && rev <= h.applied.Load() {
		return nil
	}
	return h.Refresh(ctx)
}

// Refresh reads the pool health and applies it. It returns nil only after its consequences are committed. A read
// that fails keeps the last known placement.
func (h *PoolHealth) Refresh(ctx context.Context) error {
	h.refreshing.Lock()
	defer h.refreshing.Unlock()

	answer, err := h.tg.PoolHealth(ctx)
	if err != nil {
		return fmt.Errorf("fetch pool health: %w", err)
	}
	return h.apply(ctx, answer)
}

// apply removes the members that the registry does not know, then publishes the placement. refreshing is held.
func (h *PoolHealth) apply(ctx context.Context, answer tgpool.PoolHealth) error {
	// A member is bound to one registration: an entity that is registered again does not return by itself.
	bots, chats := registered(answer)
	if err := h.repo.PruneMembers(ctx, bots, chats); err != nil {
		return err
	}
	if err := h.publish(ctx, answer); err != nil {
		return err
	}
	h.applied.Store(answer.Revision)
	return nil
}

// publish puts the placement of the answer and the stored namespaces in force and makes due every parked group
// that misses a requirement. refreshing is held.
func (h *PoolHealth) publish(ctx context.Context, answer tgpool.PoolHealth) error {
	namespaces, err := h.repo.Namespaces(ctx)
	if err != nil {
		return err
	}
	next := newPlacement(answer, namespaces)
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
