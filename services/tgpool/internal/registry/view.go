package registry

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/keys"
	"project/tgpool/internal/pool"
)

// ErrNoTarget reports that no pair can carry the send.
var ErrNoTarget = errors.New("no target")

// Usable reports whether new sends may go through the bot: it is healthy.
func (b Bot) Usable() bool { return b.Health == HealthOK }

// Unreadable reports whether files of the bot cannot be read: the bot is dead.
func (b Bot) Unreadable() bool { return b.Health == HealthDead }

// Usable reports whether new sends may go into the chat: it is healthy.
func (c Chat) Usable() bool { return c.Health == HealthOK }

// Unreadable reports whether files in the chat cannot be read: the chat is dead.
func (c Chat) Unreadable() bool { return c.Health == HealthDead }

// Healthy reports whether the link is healthy: the bot is an administrator with the right to post in the chat.
func (l Link) Healthy() bool { return l.Health == HealthOK }

// View is an immutable view of the registry. It is built once from the
// repository and never changes; every registry write builds a new one. The
// slices and maps it returns are shared and must not be modified.
type View struct {
	bots     map[int64]Bot
	chats    map[int64]Chat
	links    map[driver.Pair]Link
	tokens   map[int64]string
	botList  []Bot
	chatList []Chat
	linkList []Link
	// revision is the id of the last pool event that the rows of the view contain.
	revision int64
}

// SetRevision records the last pool event that the rows of the view contain. It is called before the view is
// published.
func (s *View) SetRevision(r int64) { s.revision = r }

// Build makes a View of the rows of the registry. It opens the sealed token of
// every bot; the tokens live in the View, in memory only.
func Build(bots []Bot, chats []Chat, links []Link, sealer *keys.Sealer) (*View, error) {
	s := &View{
		bots:   make(map[int64]Bot, len(bots)),
		chats:  make(map[int64]Chat, len(chats)),
		links:  make(map[driver.Pair]Link, len(links)),
		tokens: make(map[int64]string, len(bots)),
	}
	for _, b := range bots {
		s.bots[b.ID] = b
		token, err := sealer.Open(b.ID, b.TokenSealed)
		if err != nil {
			return nil, fmt.Errorf("open the token of bot %d: %w", b.ID, err)
		}
		s.tokens[b.ID] = token
	}
	for _, c := range chats {
		s.chats[c.ID] = c
	}
	for _, l := range links {
		s.links[driver.Pair{BotID: l.BotID, ChatID: l.ChatID}] = l
	}
	s.botList = slices.Clone(bots)
	slices.SortFunc(s.botList, func(a, b Bot) int { return cmp.Compare(a.ID, b.ID) })
	s.chatList = slices.Clone(chats)
	slices.SortFunc(s.chatList, func(a, b Chat) int { return cmp.Compare(a.ID, b.ID) })
	s.linkList = slices.Clone(links)
	slices.SortFunc(s.linkList, func(a, b Link) int {
		return cmp.Or(cmp.Compare(a.BotID, b.BotID), cmp.Compare(a.ChatID, b.ChatID))
	})
	return s, nil
}

// Bots returns every bot in id order.
func (s *View) Bots() []Bot { return s.botList }

// Chats returns every chat in id order.
func (s *View) Chats() []Chat { return s.chatList }

// Links returns every link in (bot id, chat id) order.
func (s *View) Links() []Link { return s.linkList }

// Bot returns a registered bot.
func (s *View) Bot(id int64) (Bot, bool) {
	b, ok := s.bots[id]
	return b, ok
}

// Chat returns a registered chat.
func (s *View) Chat(id int64) (Chat, bool) {
	c, ok := s.chats[id]
	return c, ok
}

// Link returns the link of a pair.
func (s *View) Link(botID, chatID int64) (Link, bool) {
	l, ok := s.links[driver.Pair{BotID: botID, ChatID: chatID}]
	return l, ok
}

// Token returns the token of a registered bot. Callers use it to build one request and never keep or log it.
func (s *View) Token(botID int64) (string, bool) {
	t, ok := s.tokens[botID]
	return t, ok
}

// healthy reports whether the link of a pair exists and is healthy.
func (s *View) healthy(botID, chatID int64) bool {
	l, ok := s.links[driver.Pair{BotID: botID, ChatID: chatID}]
	return ok && l.Healthy()
}

// Actor chooses the bot that acts on a stored message of a chat, for example to
// delete it. The bot that holds the message does it when it is usable and its
// link to the chat is not dead. Otherwise
// it is the usable bot with the lowest id that has a healthy link to the chat
// with the right to delete. A chat that is dead or not registered has no actor.
func (s *View) Actor(botID, chatID int64) (int64, bool) {
	chat, ok := s.chats[chatID]
	if !ok || chat.Unreadable() {
		return 0, false
	}
	own, linked := s.links[driver.Pair{BotID: botID, ChatID: chatID}]
	if bot, ok := s.bots[botID]; ok && bot.Usable() && !(linked && own.Health == HealthDead) {
		return botID, true
	}
	for _, l := range s.linkList {
		if l.ChatID == chatID && l.Health == HealthOK && l.CanDelete && s.bots[l.BotID].Usable() {
			return l.BotID, true
		}
	}
	return 0, false
}

// PoolHealth is the registry and its health as callers see it.
type PoolHealth struct {
	// Revision is the last pool event that the lists contain.
	Revision int64 `json:"revision"`
	// Bots are the registered bots in id order.
	Bots []PoolBot `json:"bots"`
	// Chats are the registered chats in id order.
	Chats []PoolChat `json:"chats"`
	// Links are the links in (bot id, chat id) order.
	Links []PoolLink `json:"links"`
}

// PoolBot is a bot of PoolHealth.
type PoolBot struct {
	ID int64 `json:"id"`
	// Registration differs for every registration of the same id.
	Registration int64 `json:"registration"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
}

// PoolChat is a chat of PoolHealth.
type PoolChat struct {
	ID int64 `json:"id"`
	// Registration differs for every registration of the same id.
	Registration int64 `json:"registration"`
	// Type is inbox or storage.
	Type string `json:"type"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
}

// PoolLink is a link of PoolHealth.
type PoolLink struct {
	BotID  int64 `json:"bot_id"`
	ChatID int64 `json:"chat_id"`
	// Healthy reports whether the bot may post in the chat.
	Healthy bool `json:"healthy"`
}

// PoolHealth lists the registry with its health. No list is nil.
func (s *View) PoolHealth() PoolHealth {
	out := PoolHealth{
		Revision: s.revision,
		Bots:     make([]PoolBot, 0, len(s.botList)),
		Chats:    make([]PoolChat, 0, len(s.chatList)),
		Links:    make([]PoolLink, 0, len(s.linkList)),
	}
	for _, b := range s.botList {
		out.Bots = append(out.Bots, PoolBot{ID: b.ID, Registration: b.Registration, Health: b.Health})
	}
	for _, c := range s.chatList {
		out.Chats = append(out.Chats, PoolChat{ID: c.ID, Registration: c.Registration, Type: c.Type, Health: c.Health})
	}
	for _, l := range s.linkList {
		out.Links = append(out.Links, PoolLink{BotID: l.BotID, ChatID: l.ChatID, Healthy: l.Healthy()})
	}
	return out
}

// Warnings lists what the owner should fix, in this order: every dead bot, every dead chat and every pending link.
func (s *View) Warnings() []string {
	var out []string
	for _, b := range s.botList {
		if b.Health == HealthDead {
			out = append(out, fmt.Sprintf("bot %d is dead: %s", b.ID, b.HealthReason))
		}
	}
	for _, c := range s.chatList {
		if c.Health == HealthDead {
			out = append(out, fmt.Sprintf("chat %d is dead: %s", c.ID, c.HealthReason))
		}
	}
	for _, l := range s.linkList {
		if l.Health == HealthPending {
			out = append(out, fmt.Sprintf("link %d:%d is pending: check it", l.BotID, l.ChatID))
		}
	}
	return out
}

// Target is the pair a send goes through.
type Target struct {
	// BotID is the bot that sends.
	BotID int64 `json:"bot_id"`
	// ChatID is the chat that receives.
	ChatID int64 `json:"chat_id"`
}

// group is a chat that can receive a send and the bots that can send into it, in id order.
type group struct {
	chatID int64
	botIDs []int64
}

// ascending returns ids in ascending order without duplicates.
func ascending(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// uploadGroups returns the candidates of an upload: the usable inbox chats of chatIDs, with the usable bots of
// botIDs that have a healthy link, in chat id order. A chat without such a bot is left out.
func (s *View) uploadGroups(botIDs, chatIDs []int64) []group {
	bots := ascending(botIDs)
	var out []group
	for _, chatID := range ascending(chatIDs) {
		c, ok := s.chats[chatID]
		// INV TGP-19: an upload goes only through a healthy bot and a healthy inbox chat that the caller named.
		if !ok || c.Type != ChatInbox || !c.Usable() {
			continue
		}
		var ids []int64
		for _, id := range bots {
			if b, ok := s.bots[id]; ok && b.Usable() && s.healthy(id, chatID) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			out = append(out, group{chatID: chatID, botIDs: ids})
		}
	}
	return out
}

// forwardGroups returns the candidates of a forward of a message of the source chat into one of the targets, in
// chat id order. A target is a usable storage chat. A bot is one of botIDs, usable, and has a healthy link to the
// target and to the source chat; the source and a target may be the same chat, and the source may be of any type.
func (s *View) forwardGroups(source int64, targets, botIDs []int64) []group {
	bots := ascending(botIDs)
	var out []group
	for _, t := range ascending(targets) {
		c, ok := s.chats[t]
		// INV TGP-19: a forward goes only through a healthy bot and a healthy storage chat that the caller named,
		// and the bot needs a healthy link to the source chat as well.
		if !ok || c.Type != ChatStorage || !c.Usable() {
			continue
		}
		var ids []int64
		for _, id := range bots {
			if b, ok := s.bots[id]; ok && b.Usable() && s.healthy(id, t) && s.healthy(id, source) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			out = append(out, group{chatID: t, botIDs: ids})
		}
	}
	return out
}

// Registry holds the current View and the send limits, and selects the pair of a send.
type Registry struct {
	view    atomic.Pointer[View]
	limiter *pool.Pool

	// mu serializes the choice of a send slot, so that two sends never reserve the same one.
	mu sync.Mutex
	// lastChat is the chat that the last send of a kind went into.
	lastChat map[string]int64
	// lastBot is the bot that the last send of a kind into a chat went through.
	lastBot map[rotation]int64
}

// rotation names the round-robin of the bots of one chat for one kind of send.
type rotation struct {
	kind   string
	chatID int64
}

// Kinds of send.
const (
	kindUpload  = "upload"
	kindForward = "forward"
)

// New creates a Registry with an empty View. The limiter keeps its state across Replace.
func New(limiter *pool.Pool) *Registry {
	r := &Registry{limiter: limiter, lastChat: make(map[string]int64), lastBot: make(map[rotation]int64)}
	r.view.Store(&View{})
	return r
}

// Load returns the current View.
func (r *Registry) Load() *View { return r.view.Load() }

// Replace makes s the current View.
func (r *Registry) Replace(s *View) { r.view.Store(s) }

// Block stops all sends of a bot for d, for example after a 429 answer.
func (r *Registry) Block(botID int64, d time.Duration) { r.limiter.Block(botID, d) }

// LimiterSnapshot reads the state of the send limits without creating any.
func (r *Registry) LimiterSnapshot() pool.Snapshot { return r.limiter.Snapshot(time.Now()) }

// BlockedFor returns how long a block still stops the sends of a bot; 0 when none does.
func (r *Registry) BlockedFor(botID int64) time.Duration { return r.limiter.BlockedFor(botID, time.Now()) }

// SelectUpload chooses the pair of an upload among the bots and chats and reserves its send slot, without
// waiting. It goes round-robin over the chats, then over the bots of the chosen chat, and skips a pair under a
// send limit. It answers ErrNoTarget when no pair is a candidate and a driver.LimitError, with the shortest wait,
// when every candidate is limited; nothing is reserved then.
func (r *Registry) SelectUpload(botIDs, chatIDs []int64) (Target, error) {
	return r.pick(kindUpload, r.view.Load().uploadGroups(botIDs, chatIDs), false)
}

// SelectForward chooses the pair of a forward of a message of the source chat into one of the target chats
// through one of the bots and reserves its send slot, without waiting. It goes round-robin over the targets, then
// over the bots of the chosen target, and skips a pair under a send limit. It answers ErrNoTarget when no pair is
// a candidate and a driver.LimitError, with the shortest wait, when every candidate is limited; nothing is
// reserved then.
func (r *Registry) SelectForward(source int64, targets, botIDs []int64) (Target, error) {
	return r.pick(kindForward, r.view.Load().forwardGroups(source, targets, botIDs), true)
}

// HasTarget reports whether some target chat is a usable storage chat and one of the bots is usable with a healthy
// link to it, whatever the source chat of a forward is. It tells a forward with no usable target from one whose
// source no bot can reach.
func (r *Registry) HasTarget(targets, botIDs []int64) bool {
	view := r.view.Load()
	for _, t := range targets {
		if len(view.forwardGroups(t, []int64{t}, botIDs)) > 0 {
			return true
		}
	}
	return false
}

// pick walks the groups round-robin, starting after the chat that the previous send of the kind went into, and
// in each chat the bots starting after the bot that the previous send into it used. It reserves the first pair
// whose limits allow a send now and moves both rotations past it.
func (r *Registry) pick(kind string, groups []group, forward bool) (Target, error) {
	if len(groups) == 0 {
		return Target{}, ErrNoTarget
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// INV TGP-15: a send never waits for a slot.
	now := time.Now()
	wait := time.Duration(-1)
	start := startAfter(len(groups), r.lastChat[kind], func(i int) int64 { return groups[i].chatID })
	for i := range groups {
		g := groups[(start+i)%len(groups)]
		rot := rotation{kind: kind, chatID: g.chatID}
		bs := startAfter(len(g.botIDs), r.lastBot[rot], func(i int) int64 { return g.botIDs[i] })
		for j := range g.botIDs {
			botID := g.botIDs[(bs+j)%len(g.botIDs)]
			pair := driver.Pair{BotID: botID, ChatID: g.chatID}
			at := r.limiter.Available(pair, now, forward)
			if !at.After(now) {
				r.limiter.Reserve(pair, now, forward)
				r.lastChat[kind] = g.chatID
				r.lastBot[rot] = botID
				return Target{BotID: botID, ChatID: g.chatID}, nil
			}
			if d := at.Sub(now); wait < 0 || d < wait {
				wait = d
			}
		}
	}
	return Target{}, &driver.LimitError{RetryAfter: wait}
}

// startAfter returns the index of the first of n ascending ids that is above last, or 0 when none is.
func startAfter(n int, last int64, id func(i int) int64) int {
	for i := 0; i < n; i++ {
		if id(i) > last {
			return i
		}
	}
	return 0
}

// Capacity answers how long until an upload among the bots and chats finds a free send slot, 0 when one is free now. It reserves nothing
// and leaves the rotation alone. It answers ErrNoTarget when no pair is a candidate.
func (r *Registry) Capacity(botIDs, chatIDs []int64) (time.Duration, error) {
	groups := r.view.Load().uploadGroups(botIDs, chatIDs)
	if len(groups) == 0 {
		return 0, ErrNoTarget
	}
	now := time.Now()
	wait := time.Duration(-1)
	for _, g := range groups {
		for _, botID := range g.botIDs {
			d := max(r.limiter.Available(driver.Pair{BotID: botID, ChatID: g.chatID}, now, false).Sub(now), 0)
			if wait < 0 || d < wait {
				wait = d
			}
		}
	}
	return wait, nil
}

// ReuseUpload records an upload through pair without gating it, for the retry of an upload that found no free
// slot. It reports false, and records nothing, when the pair can no longer carry an upload or its bot is blocked
// by a 429.
func (r *Registry) ReuseUpload(pair driver.Pair, botIDs, chatIDs []int64) bool {
	return r.reuse(pair, r.view.Load().uploadGroups(botIDs, chatIDs), false)
}

// ReuseForward records a forward through pair without gating it, for the retry of a forward that found no free
// slot. It reports false, and records nothing, when the pair can no longer forward a message of the source chat
// or its bot is blocked by a 429.
func (r *Registry) ReuseForward(pair driver.Pair, source int64, botIDs []int64) bool {
	return r.reuse(pair, r.view.Load().forwardGroups(source, []int64{pair.ChatID}, botIDs), true)
}

func (r *Registry) reuse(pair driver.Pair, groups []group, forward bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.limiter.Blocked(pair.BotID, now) {
		return false
	}
	for _, g := range groups {
		if g.chatID == pair.ChatID && slices.Contains(g.botIDs, pair.BotID) {
			r.limiter.Reserve(pair, now, forward)
			return true
		}
	}
	return false
}
