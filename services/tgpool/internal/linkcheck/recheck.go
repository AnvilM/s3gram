package linkcheck

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/registry"
)

const (
	// batchSize bounds the pairs of one call of CheckLinks, so that other checks get their turn.
	batchSize = 10
	// batchPause is the wait between two calls of CheckLinks of one run.
	batchPause = time.Second
)

// pairKey names one registration of a pair; a bot or chat that is registered again gets a new key.
type pairKey struct {
	botID, chatID   int64
	botReg, chatReg int64
}

// backoff is the schedule of one broken pair.
type backoff struct {
	delay time.Duration
	due   time.Time
}

// Scheduler decides when links are checked. It checks broken pairs on a timer with a growing delay, and any pairs
// on request. A pair is broken when its link is not healthy or its bot is dead. The delays live in memory only.
type Scheduler struct {
	reg      *registry.Registry
	checker  *Checker
	min, max time.Duration
	log      *slog.Logger

	// mu guards state.
	mu    sync.Mutex
	state map[pairKey]*backoff
}

// NewScheduler creates a Scheduler. minDelay is positive and maxDelay is not below it.
func NewScheduler(reg *registry.Registry, checker *Checker, minDelay, maxDelay time.Duration, log *slog.Logger) *Scheduler {
	return &Scheduler{reg: reg, checker: checker, min: minDelay, max: maxDelay, log: log, state: make(map[pairKey]*backoff)}
}

// Run checks the due broken pairs every minimum delay until ctx ends. With no broken pair it asks Telegram nothing.
func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.min)
	defer ticker.Stop()
	for {
		s.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Check checks the pairs at once, whatever their health and delay, and starts their delays anew. checked is false
// when some pair got no answer.
func (s *Scheduler) Check(ctx context.Context, pairs []driver.Pair) (checked bool) {
	view := s.reg.Load()
	s.mu.Lock()
	for _, pr := range pairs {
		if key, ok := keyOf(view, pr); ok {
			delete(s.state, key)
		}
	}
	s.mu.Unlock()
	return s.run(ctx, pairs, nil)
}

// sweep brings the state in line with the registry and checks the pairs that are due.
func (s *Scheduler) sweep(ctx context.Context) {
	view := s.reg.Load()
	now := time.Now()
	// A due time between two ticks is served by the nearer one.
	horizon := now.Add(s.min / 2)

	var due []driver.Pair
	entries := make(map[driver.Pair]*backoff)
	broken := make(map[pairKey]bool)

	s.mu.Lock()
	for _, l := range view.Links() {
		pr := driver.Pair{BotID: l.BotID, ChatID: l.ChatID}
		key, ok := keyOf(view, pr)
		if !ok || !isBroken(view, l) {
			continue
		}
		broken[key] = true
		b, known := s.state[key]
		if !known {
			s.state[key] = &backoff{delay: s.min, due: now.Add(s.min)}
			continue
		}
		// INV TGP-23: only a broken pair whose delay has passed is checked on the timer.
		if !b.due.After(horizon) {
			due = append(due, pr)
			entries[pr] = b
		}
	}
	for key := range s.state {
		if !broken[key] {
			delete(s.state, key)
		}
	}
	s.mu.Unlock()

	s.run(ctx, due, func(batch []driver.Pair) { s.postpone(batch, entries) })
}

// postpone doubles the delay of the pairs of a batch that are still broken and forgets the others. A pair whose
// entry was replaced or removed meanwhile is left alone.
func (s *Scheduler) postpone(batch []driver.Pair, entries map[driver.Pair]*backoff) {
	view := s.reg.Load()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pr := range batch {
		key, ok := keyOf(view, pr)
		if !ok || s.state[key] != entries[pr] {
			continue
		}
		if l, ok := view.Link(pr.BotID, pr.ChatID); !ok || !isBroken(view, l) {
			delete(s.state, key)
			continue
		}
		b := s.state[key]
		b.delay = min(2*b.delay, s.max)
		b.due = time.Now().Add(b.delay)
	}
}

// run checks the pairs one bot at a time in bounded batches with a pause between them. after, when set, is called
// with every batch that was tried. It stops when ctx ends.
func (s *Scheduler) run(ctx context.Context, pairs []driver.Pair, after func(batch []driver.Pair)) (checked bool) {
	checked = true
	for i, batch := range batches(pairs) {
		if i > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(batchPause):
			}
		}
		ok, err := s.checker.CheckLinks(ctx, batch)
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			s.log.Warn("check of links failed", "bot_id", batch[0].BotID, "links", len(batch), "err", err)
		}
		checked = checked && ok && err == nil
		if after != nil {
			after(batch)
		}
	}
	return checked
}

// batches splits the pairs into runs of one bot of at most batchSize pairs.
func batches(pairs []driver.Pair) [][]driver.Pair {
	sorted := slices.Clone(pairs)
	slices.SortFunc(sorted, func(a, b driver.Pair) int {
		return cmp.Or(cmp.Compare(a.BotID, b.BotID), cmp.Compare(a.ChatID, b.ChatID))
	})
	var out [][]driver.Pair
	for start := 0; start < len(sorted); {
		end := start + 1
		for end < len(sorted) && end-start < batchSize && sorted[end].BotID == sorted[start].BotID {
			end++
		}
		out = append(out, sorted[start:end])
		start = end
	}
	return out
}

// keyOf returns the key of a pair; ok is false when its bot or chat is not registered.
func keyOf(view *registry.View, pr driver.Pair) (pairKey, bool) {
	bot, botOK := view.Bot(pr.BotID)
	chat, chatOK := view.Chat(pr.ChatID)
	return pairKey{botID: pr.BotID, chatID: pr.ChatID, botReg: bot.Registration, chatReg: chat.Registration}, botOK && chatOK
}

// isBroken reports whether the link is not healthy or its bot is dead.
func isBroken(view *registry.View, l registry.Link) bool {
	bot, ok := view.Bot(l.BotID)
	return !l.Healthy() || (ok && bot.Health == registry.HealthDead)
}
