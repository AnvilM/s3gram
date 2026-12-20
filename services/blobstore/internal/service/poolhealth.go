package service

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// idSet is a set of bot or chat ids.
type idSet map[int64]struct{}

func newIDSet(ids []int64) idSet {
	s := make(idSet, len(ids))
	for _, id := range ids {
		s[id] = struct{}{}
	}
	return s
}

func (s idSet) has(id int64) bool {
	_, ok := s[id]
	return ok
}

// newly returns the ids of s that prev does not hold.
func (s idSet) newly(prev idSet) []int64 {
	var out []int64
	for id := range s {
		if !prev.has(id) {
			out = append(out, id)
		}
	}
	return out
}

// poolState is one answer of tgpool about the bots and chats that cannot be used.
type poolState struct {
	// unreadable ids are deleted or dead entities; their files cannot be read.
	unreadableBots, unreadableChats idSet
	// draining ids are entities that are being evacuated; their files are readable but do not count as copies.
	drainingBots, drainingChats idSet
	// forwardableChats are the chats in which a usable bot can forward a message.
	forwardableChats idSet
}

func newPoolState(h tgpool.PoolHealth) *poolState {
	return &poolState{
		unreadableBots:   newIDSet(h.UnreadableBots),
		unreadableChats:  newIDSet(h.UnreadableChats),
		drainingBots:     newIDSet(h.DrainingBots),
		drainingChats:    newIDSet(h.DrainingChats),
		forwardableChats: newIDSet(h.ForwardableChats),
	}
}

// healthyState is what is assumed before the first answer of tgpool.
var healthyState = newPoolState(tgpool.PoolHealth{})

// PoolHealth follows which bots and chats tgpool cannot use and classifies the locations of stored files by it.
// It never changes the state of a stored file; the entities answer for themselves, the files for themselves.
type PoolHealth struct {
	repo  *repo.Repo
	tg    *tgpool.Client
	grace time.Duration
	log   *slog.Logger

	// state is the last answer of tgpool; nil until the first one arrived.
	state atomic.Pointer[poolState]
	// seen is the state that repairs were scheduled for; only the loop of Run touches it.
	seen *poolState
}

// NewPoolHealth creates a PoolHealth. grace is the wait before the copies of an entity that became unreadable are replaced.
func NewPoolHealth(r *repo.Repo, tg *tgpool.Client, grace time.Duration, log *slog.Logger) *PoolHealth {
	return &PoolHealth{repo: r, tg: tg, grace: grace, log: log, seen: healthyState}
}

func (h *PoolHealth) current() *poolState {
	if s := h.state.Load(); s != nil {
		return s
	}
	return healthyState
}

// Readable reports whether the bot and the chat of a location are both usable for reading it.
func (h *PoolHealth) Readable(loc repo.Location) bool {
	s := h.current()
	return !s.unreadableBots.has(loc.BotID) && !s.unreadableChats.has(loc.ChatID)
}

// Counts reports whether a location is readable and neither its bot nor its chat is being drained.
func (h *PoolHealth) Counts(loc repo.Location) bool {
	s := h.current()
	return h.Readable(loc) && !s.drainingBots.has(loc.BotID) && !s.drainingChats.has(loc.ChatID)
}

// Adoptable reports whether a location can still serve as the source of a forward: its chat is readable and
// can be forwarded from, and its bot is not.
func (h *PoolHealth) Adoptable(loc repo.Location) bool {
	s := h.current()
	return !s.unreadableChats.has(loc.ChatID) && s.unreadableBots.has(loc.BotID) && s.forwardableChats.has(loc.ChatID)
}

// Run fetches the pool health every interval, once at the start, until ctx ends. A fetch that fails keeps the
// last known state.
func (h *PoolHealth) Run(ctx context.Context, interval time.Duration) {
	h.refresh(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.refresh(ctx)
		}
	}
}

func (h *PoolHealth) refresh(ctx context.Context) {
	answer, err := h.tg.PoolHealth(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.log.WarnContext(ctx, "pool health fetch failed, keeping the last known state", "err", err)
		}
		return
	}
	next := newPoolState(answer)
	h.state.Store(next)
	if h.schedule(ctx, next) {
		h.seen = next
	}
}

// schedule makes the groups of every entity that newly became unreadable due after the grace, and the groups
// of every entity that newly started draining due at once. The first answer counts every listed entity as new.
// It reports whether every write succeeded; otherwise the same entities are scheduled again at the next fetch.
func (h *PoolHealth) schedule(ctx context.Context, next *poolState) bool {
	now := time.Now()
	later := now.Add(h.grace)
	ok := true
	run := func(kind string, ids []int64, due time.Time, f func(context.Context, int64, time.Time) (int64, error)) {
		for _, id := range ids {
			groups, err := f(ctx, id, due)
			if err != nil {
				h.log.ErrorContext(ctx, "schedule repair failed", "entity", kind, "id", id, "err", err)
				ok = false
				continue
			}
			h.log.InfoContext(ctx, "repair scheduled", "entity", kind, "id", id, "groups", groups, "due", due)
		}
	}
	run("unreadable bot", next.unreadableBots.newly(h.seen.unreadableBots), later, h.repo.ScheduleRepairForBot)
	run("unreadable chat", next.unreadableChats.newly(h.seen.unreadableChats), later, h.repo.ScheduleRepairForChat)
	run("draining bot", next.drainingBots.newly(h.seen.drainingBots), now, h.repo.ScheduleRepairForBot)
	run("draining chat", next.drainingChats.newly(h.seen.drainingChats), now, h.repo.ScheduleRepairForChat)
	return ok
}
