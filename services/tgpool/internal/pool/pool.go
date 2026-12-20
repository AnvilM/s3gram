// Package pool selects the (bot, chat) pair of an upload and enforces the
// Telegram send limits in memory.
package pool

import (
	"context"
	"errors"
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
	// ChatPerMinute is the number of sends into one chat in any sliding minute.
	ChatPerMinute int
}

type botState struct {
	lastSend     time.Time
	blockedUntil time.Time
}

type chatState struct {
	lastSend time.Time
	window   []time.Time
}

// Pool rotates over the (bot, chat) pairs of the data chats.
type Pool struct {
	mu     sync.Mutex
	limits Limits
	pairs  []driver.Pair
	next   int
	bots   map[int64]*botState
	chats  map[int64]*chatState
}

// New builds a pool over every combination of the bots and the data chats.
func New(botIDs, chatIDs []int64, limits Limits) *Pool {
	p := &Pool{
		limits: limits,
		bots:   make(map[int64]*botState),
		chats:  make(map[int64]*chatState),
	}
	for _, c := range chatIDs {
		for _, b := range botIDs {
			p.pairs = append(p.pairs, driver.Pair{BotID: b, ChatID: c})
		}
	}
	return p
}

// Acquire reserves a send slot on the first pair, in rotation order, that is
// not excluded and whose limits allow a send now; otherwise it waits for the
// earliest slot. When every pair is excluded the excluded ones are used.
func (p *Pool) Acquire(ctx context.Context, exclude []driver.Pair) (driver.Pair, error) {
	n := len(p.pairs)
	if n == 0 {
		return driver.Pair{}, errors.New("no send targets configured")
	}
	allowed := make([]bool, n)
	found := false
	for i, pr := range p.pairs {
		allowed[i] = !slices.Contains(exclude, pr)
		found = found || allowed[i]
	}
	if !found {
		for i := range allowed {
			allowed[i] = true
		}
	}
	for {
		p.mu.Lock()
		now := time.Now()
		wait := time.Duration(-1)
		for i := 0; i < n; i++ {
			idx := (p.next + i) % n
			if !allowed[idx] {
				continue
			}
			pr := p.pairs[idx]
			at := p.availableLocked(pr, now)
			if !at.After(now) {
				p.reserveLocked(pr, now)
				p.next = (idx + 1) % n
				p.mu.Unlock()
				return pr, nil
			}
			if d := at.Sub(now); wait < 0 || d < wait {
				wait = d
			}
		}
		p.mu.Unlock()
		if err := driver.Sleep(ctx, wait); err != nil {
			return driver.Pair{}, err
		}
	}
}

// AcquireFixed reserves a send slot on one given pair, waiting for its limits.
func (p *Pool) AcquireFixed(ctx context.Context, pr driver.Pair) (driver.Pair, error) {
	for {
		p.mu.Lock()
		now := time.Now()
		at := p.availableLocked(pr, now)
		if !at.After(now) {
			p.reserveLocked(pr, now)
			p.mu.Unlock()
			return pr, nil
		}
		p.mu.Unlock()
		if err := driver.Sleep(ctx, at.Sub(now)); err != nil {
			return driver.Pair{}, err
		}
	}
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

// availableLocked returns the earliest time a send on pr is allowed.
func (p *Pool) availableLocked(pr driver.Pair, now time.Time) time.Time {
	// INV TGP-5: the bot spacing, the chat spacing, the per-minute window and a 429 block all gate a send.
	b := p.botLocked(pr.BotID)
	c := p.chatLocked(pr.ChatID)
	at := b.blockedUntil
	if t := b.lastSend.Add(p.limits.BotInterval); t.After(at) {
		at = t
	}
	if t := c.lastSend.Add(p.limits.ChatInterval); t.After(at) {
		at = t
	}
	cut := now.Add(-time.Minute)
	drop := 0
	for drop < len(c.window) && !c.window[drop].After(cut) {
		drop++
	}
	c.window = c.window[drop:]
	if k := p.limits.ChatPerMinute; k > 0 && len(c.window) >= k {
		if t := c.window[len(c.window)-k].Add(time.Minute); t.After(at) {
			at = t
		}
	}
	return at
}

func (p *Pool) reserveLocked(pr driver.Pair, now time.Time) {
	b := p.botLocked(pr.BotID)
	c := p.chatLocked(pr.ChatID)
	b.lastSend = now
	c.lastSend = now
	c.window = append(c.window, now)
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
