// Package pool enforces the Telegram send limits in memory.
package pool

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"project/tgpool/internal/driver"
)

// Limits are the send limits applied by a Pool.
type Limits struct {
	// BotInterval is the minimum spacing between two sends of one bot.
	BotInterval time.Duration
	// ChatInterval is the minimum spacing between two sends into one chat.
	ChatInterval time.Duration
	// PairPerMinute is the number of sends through one (bot, chat) pair in any sliding minute.
	PairPerMinute int
	// PairInterval is the minimum spacing between two sends through one (bot, chat) pair.
	PairInterval time.Duration
	// ForwardBotSharePercent is the share, from 1 to 100, of the rate of a bot that forwards may use, so that
	// forwards leave room for uploads. The minimum spacing between two forwards of one bot is
	// BotInterval * 100 / ForwardBotSharePercent.
	ForwardBotSharePercent int
}

// forwardBotInterval is the minimum spacing between two forwards of one bot.
func (l Limits) forwardBotInterval() time.Duration {
	return l.BotInterval * 100 / time.Duration(l.ForwardBotSharePercent)
}

type botState struct {
	// lastSend is the time of the last send of the bot, an upload or a forward.
	lastSend time.Time
	// lastForward is the time of the last forward of the bot.
	lastForward  time.Time
	blockedUntil time.Time
}

type chatState struct {
	lastSend time.Time
}

type pairState struct {
	lastSend time.Time
	window   []time.Time
}

// Pool is the in-memory limiter of the send limits. It knows nothing of the
// registry: it keeps the state of every bot, chat and pair it was asked about,
// so its state survives a rebuild of the registry.
type Pool struct {
	mu     sync.Mutex
	limits Limits
	bots   map[int64]*botState
	chats  map[int64]*chatState
	pairs  map[driver.Pair]*pairState
}

// New creates a Pool with the given limits.
func New(limits Limits) *Pool {
	return &Pool{
		limits: limits,
		bots:   make(map[int64]*botState),
		chats:  make(map[int64]*chatState),
		pairs:  make(map[driver.Pair]*pairState),
	}
}

// Available returns the earliest time a send through pair is allowed. forward says that the send is a forward,
// which the share of the bot's rate for forwards limits further.
func (p *Pool) Available(pair driver.Pair, now time.Time, forward bool) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.availableLocked(pair, now, forward)
}

// Reserve records a send through pair at now; forward says that the send is a forward.
func (p *Pool) Reserve(pair driver.Pair, now time.Time, forward bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.botLocked(pair.BotID)
	b.lastSend = now
	if forward {
		b.lastForward = now
	}
	p.chatLocked(pair.ChatID).lastSend = now
	pr := p.pairLocked(pair)
	pr.lastSend = now
	pr.window = append(pr.window, now)
}

// Block stops all sends of a bot for d, for example after a 429 answer.
func (p *Pool) Block(botID int64, d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	until := time.Now().Add(d)
	if b := p.botLocked(botID); until.After(b.blockedUntil) {
		b.blockedUntil = until
	}
}

// Blocked reports whether a block stops the sends of a bot at now.
func (p *Pool) Blocked(botID int64, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.botLocked(botID).blockedUntil.After(now)
}

// BlockedFor returns how long the block of a bot lasts from now; 0 when it is not blocked.
func (p *Pool) BlockedFor(botID int64, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(p.botLocked(botID).blockedUntil.Sub(now), 0)
}

// availableLocked returns the earliest time a send through pair is allowed.
func (p *Pool) availableLocked(pair driver.Pair, now time.Time, forward bool) time.Time {
	b := p.botLocked(pair.BotID)
	c := p.chatLocked(pair.ChatID)
	pr := p.pairLocked(pair)
	pr.window = pr.window[expired(pr.window, now):]
	return p.earliest(b, c, pr.lastSend, pr.window, forward)
}

// earliest returns the earliest time the limits allow a send, from the state of the bot, the chat and the pair.
// window holds the sends of the pair within the last minute. It changes nothing.
func (p *Pool) earliest(b *botState, c *chatState, pairLastSend time.Time, window []time.Time, forward bool) time.Time {
	// INV TGP-5: the bot spacing, the forward spacing of the bot, the chat spacing, the pair spacing, the per-pair window per minute and a 429 block all gate a send.
	at := b.blockedUntil
	if t := b.lastSend.Add(p.limits.BotInterval); t.After(at) {
		at = t
	}
	if forward {
		if t := b.lastForward.Add(p.limits.forwardBotInterval()); t.After(at) {
			at = t
		}
	}
	if t := c.lastSend.Add(p.limits.ChatInterval); t.After(at) {
		at = t
	}
	if t := pairLastSend.Add(p.limits.PairInterval); t.After(at) {
		at = t
	}
	if k := p.limits.PairPerMinute; k > 0 && len(window) >= k {
		if t := window[len(window)-k].Add(time.Minute); t.After(at) {
			at = t
		}
	}
	return at
}

// expired returns how many leading sends of a window are a minute old or older at now.
func expired(window []time.Time, now time.Time) int {
	cut := now.Add(-time.Minute)
	n := 0
	for n < len(window) && !window[n].After(cut) {
		n++
	}
	return n
}

// PairSnapshot is the state of the send limits of one (bot, chat) pair.
type PairSnapshot struct {
	Pair            driver.Pair
	SendsLastMinute int
	// AvailableAt is the earliest time an upload through the pair is allowed, never before the time of the snapshot.
	AvailableAt time.Time
}

// BotSnapshot is the state of the send limits of one bot.
type BotSnapshot struct {
	BotID int64
	// BlockedUntil is the end of a block; zero when the bot is not blocked.
	BlockedUntil time.Time
}

// Snapshot is a copy of the state of a Pool at one time.
type Snapshot struct {
	// Pairs are the pairs that have state, in (bot id, chat id) order.
	Pairs []PairSnapshot
	// Bots are the bots that have state, in id order.
	Bots                []BotSnapshot
	LimitPerMinute      int
	ForwardSharePercent int
}

// Snapshot reads the state of the limits at now. It creates no state for a bot, chat or pair.
func (p *Pool) Snapshot(now time.Time) Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := Snapshot{
		Pairs:               make([]PairSnapshot, 0, len(p.pairs)),
		Bots:                make([]BotSnapshot, 0, len(p.bots)),
		LimitPerMinute:      p.limits.PairPerMinute,
		ForwardSharePercent: p.limits.ForwardBotSharePercent,
	}
	for pair, pr := range p.pairs {
		b, ok := p.bots[pair.BotID]
		if !ok {
			b = &botState{}
		}
		c, ok := p.chats[pair.ChatID]
		if !ok {
			c = &chatState{}
		}
		window := pr.window[expired(pr.window, now):]
		at := p.earliest(b, c, pr.lastSend, window, false)
		if at.Before(now) {
			at = now
		}
		out.Pairs = append(out.Pairs, PairSnapshot{Pair: pair, SendsLastMinute: len(window), AvailableAt: at})
	}
	for id, b := range p.bots {
		bot := BotSnapshot{BotID: id}
		if b.blockedUntil.After(now) {
			bot.BlockedUntil = b.blockedUntil
		}
		out.Bots = append(out.Bots, bot)
	}
	slices.SortFunc(out.Pairs, func(a, b PairSnapshot) int {
		return cmp.Or(cmp.Compare(a.Pair.BotID, b.Pair.BotID), cmp.Compare(a.Pair.ChatID, b.Pair.ChatID))
	})
	slices.SortFunc(out.Bots, func(a, b BotSnapshot) int { return cmp.Compare(a.BotID, b.BotID) })
	return out
}

func (p *Pool) botLocked(id int64) *botState {
	b, ok := p.bots[id]
	if !ok {
		b = &botState{}
		p.bots[id] = b
	}
	return b
}

func (p *Pool) chatLocked(id int64) *chatState {
	c, ok := p.chats[id]
	if !ok {
		c = &chatState{}
		p.chats[id] = c
	}
	return c
}

func (p *Pool) pairLocked(pair driver.Pair) *pairState {
	s, ok := p.pairs[pair]
	if !ok {
		s = &pairState{}
		p.pairs[pair] = s
	}
	return s
}
