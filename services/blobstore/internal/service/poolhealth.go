package service

import (
	"context"
	"errors"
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

// union returns the ids of s and of other. The result is never nil.
func (s idSet) union(other idSet) []int64 {
	out := make([]int64, 0, len(s)+len(other))
	for id := range s {
		out = append(out, id)
	}
	for id := range other {
		if !s.has(id) {
			out = append(out, id)
		}
	}
	return out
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
	// deleted entities never come back; they are unreadable too.
	deletedBots, deletedChats idSet
	// topology is what the chats of the pool require of the stored files.
	topology topology
}

// forwardPair is a forward chat and one storage chat that it copies.
type forwardPair struct {
	forwardID, sourceID int64
}

// topology is the storage chats and the (forward chat, source chat) pairs of the forward chats that are not
// draining, both in the order of the chat ids.
type topology struct {
	storage []int64
	pairs   []forwardPair
}

func newTopology(chats []tgpool.Chat) topology {
	var t topology
	for _, c := range chats {
		switch {
		case c.Type == tgpool.ChatStorage:
			t.storage = append(t.storage, c.ID)
		case c.Type == tgpool.ChatForward && c.AdminState != tgpool.StateDraining:
			for _, source := range c.SourceChatIDs {
				t.pairs = append(t.pairs, forwardPair{forwardID: c.ID, sourceID: source})
			}
		}
	}
	return t
}

// forwardChat is a forward chat with the storage chats that it copies.
type forwardChat struct {
	id        int64
	sourceIDs []int64
}

// forwards groups the pairs by forward chat, in id order.
func (t topology) forwards() []forwardChat {
	var out []forwardChat
	for _, p := range t.pairs {
		if n := len(out); n == 0 || out[n-1].id != p.forwardID {
			out = append(out, forwardChat{id: p.forwardID})
		}
		last := &out[len(out)-1]
		last.sourceIDs = append(last.sourceIDs, p.sourceID)
	}
	return out
}

// requirements is what a group must satisfy under this state, as the repository judges it. Every slice is non-nil.
func (s *poolState) requirements() repo.Requirements {
	need := repo.Requirements{
		StorageChats:  append([]int64{}, s.topology.storage...),
		ForwardChats:  make([]int64, len(s.topology.pairs)),
		SourceChats:   make([]int64, len(s.topology.pairs)),
		ExcludedBots:  s.unreadableBots.union(s.drainingBots),
		ExcludedChats: s.unreadableChats.union(s.drainingChats),
	}
	for i, p := range s.topology.pairs {
		need.ForwardChats[i], need.SourceChats[i] = p.forwardID, p.sourceID
	}
	return need
}

func newPoolState(h tgpool.PoolHealth) *poolState {
	return &poolState{
		unreadableBots:   newIDSet(h.UnreadableBots),
		unreadableChats:  newIDSet(h.UnreadableChats),
		drainingBots:     newIDSet(h.DrainingBots),
		drainingChats:    newIDSet(h.DrainingChats),
		forwardableChats: newIDSet(h.ForwardableChats),
		deletedBots:      newIDSet(h.DeletedBots),
		deletedChats:     newIDSet(h.DeletedChats),
		topology:         newTopology(h.Chats),
	}
}

// healthRetryMax is the longest wait between two attempts of the first read of the pool health.
const healthRetryMax = time.Minute

// healthyState is what is assumed before the first answer of tgpool.
var healthyState = newPoolState(tgpool.PoolHealth{})

// PoolHealth follows which bots and chats tgpool cannot use and classifies the locations of stored files by it.
// It reads the pool health at the start, on each pool event and on reconciliation, and schedules repair after each
// read. It never changes the state of a stored file; the entities answer for themselves, the files for themselves.
type PoolHealth struct {
	repo  *repo.Repo
	tg    *tgpool.Client
	grace time.Duration
	log   *slog.Logger

	// state is the last answer of tgpool; nil until the first one arrived.
	state atomic.Pointer[poolState]
	// applied is the revision of the last read whose repairs are scheduled.
	applied atomic.Int64

	// refreshing lets one read run at a time, so that an older answer never replaces a newer one.
	refreshing sync.Mutex
	// onRead is called after a new answer is in force.
	onRead func()
	// seen is the state that repairs were scheduled for; refreshing guards it.
	seen *poolState

	// gate keeps a new answer from arriving while the end of a repair is recorded.
	gate sync.RWMutex
	// generation counts the answers; gate guards it.
	generation uint64
}

// NewPoolHealth creates a PoolHealth. grace is the wait before the copies of an entity that became unreadable
// are replaced.
func NewPoolHealth(r *repo.Repo, tg *tgpool.Client, grace time.Duration, log *slog.Logger) *PoolHealth {
	return &PoolHealth{repo: r, tg: tg, grace: grace, log: log, seen: healthyState, onRead: func() {}}
}

func (h *PoolHealth) current() *poolState {
	if s := h.state.Load(); s != nil {
		return s
	}
	return healthyState
}

// Topology returns the chats that copies are required in. ok is false before the pool health was read.
func (h *PoolHealth) Topology() (t topology, ok bool) {
	s := h.state.Load()
	if s == nil {
		return topology{}, false
	}
	return s.topology, true
}

// Requirements returns what a group must satisfy. Before the pool health was read it requires nothing.
func (h *PoolHealth) Requirements() repo.Requirements { return h.current().requirements() }

// OnRead sets the function that is called after each read of the pool health. It is set before the first read.
func (h *PoolHealth) OnRead(f func()) { h.onRead = f }

// Generation identifies the answer of tgpool that is in force.
func (h *PoolHealth) Generation() uint64 {
	h.gate.RLock()
	defer h.gate.RUnlock()
	return h.generation
}

// Settle runs record while no new answer can arrive. changed reports whether one arrived after since was taken.
func (h *PoolHealth) Settle(since uint64, record func(changed bool)) {
	h.gate.RLock()
	defer h.gate.RUnlock()
	record(h.generation != since)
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

// Refresh reads the pool health and schedules the repairs that follow from it. It returns nil only after they
// are committed. A read that fails keeps the last known state.
func (h *PoolHealth) Refresh(ctx context.Context) error {
	h.refreshing.Lock()
	defer h.refreshing.Unlock()

	answer, err := h.tg.PoolHealth(ctx)
	if err != nil {
		return fmt.Errorf("fetch pool health: %w", err)
	}
	next := newPoolState(answer)
	h.gate.Lock()
	h.state.Store(next)
	h.generation++
	h.gate.Unlock()
	h.onRead()

	// The new entities are scheduled first: the grace of their groups must be set before parked groups are made due.
	if err := h.schedule(ctx, next); err != nil {
		return err
	}
	h.seen = next
	groups, err := h.repo.UnparkGroups(ctx, next.requirements())
	if err != nil {
		return err
	}
	if groups > 0 {
		h.log.InfoContext(ctx, "parked groups that miss a requirement made due", "groups", groups)
	}
	h.applied.Store(answer.Revision)
	return nil
}

// schedule makes the groups of every entity that newly became unreadable or started draining due for repair.
// Draining groups are due at once. Of an unreadable entity, a group without a readable copy is due at once and
// every other group after the grace. The first answer counts every listed entity as new. When a write fails the
// same entities are scheduled again at the next read.
func (h *PoolHealth) schedule(ctx context.Context, next *poolState) error {
	now := time.Now()
	later := now.Add(h.grace)
	unreadableBots := next.unreadableBots.union(nil)
	unreadableChats := next.unreadableChats.union(nil)
	var errs []error
	run := func(kind string, ids []int64, due time.Time, f func(context.Context, int64, time.Time, []int64, []int64) (int64, error)) {
		for _, id := range ids {
			groups, err := f(ctx, id, due, unreadableBots, unreadableChats)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %d: %w", kind, id, err))
				continue
			}
			h.log.InfoContext(ctx, "repair scheduled", "entity", kind, "id", id, "groups", groups, "due", due)
		}
	}
	run("unreadable bot", next.unreadableBots.newly(h.seen.unreadableBots), later, h.repo.ScheduleRepairForBot)
	run("unreadable chat", next.unreadableChats.newly(h.seen.unreadableChats), later, h.repo.ScheduleRepairForChat)
	run("draining bot", next.drainingBots.newly(h.seen.drainingBots), now, h.repo.ScheduleRepairForBot)
	run("draining chat", next.drainingChats.newly(h.seen.drainingChats), now, h.repo.ScheduleRepairForChat)
	return errors.Join(errs...)
}
