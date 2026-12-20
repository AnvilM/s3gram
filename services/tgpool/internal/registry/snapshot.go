package registry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/keys"
	"project/tgpool/internal/pool"
)

// ErrNoTarget reports that no link can carry the send.
var ErrNoTarget = errors.New("no target")

// Usable reports whether new sends may go through the bot: it is not deleted, active and healthy.
func (b Bot) Usable() bool {
	return b.DeletedAt == nil && b.AdminState == StateActive && b.Health == HealthOK
}

// Unreadable reports whether files of the bot cannot be read: the bot is deleted or dead.
func (b Bot) Unreadable() bool { return b.DeletedAt != nil || b.Health == HealthDead }

// Usable reports whether new sends may go into the chat: it is not deleted, active and healthy.
func (c Chat) Usable() bool {
	return c.DeletedAt == nil && c.AdminState == StateActive && c.Health == HealthOK
}

// Unreadable reports whether files in the chat cannot be read: the chat is deleted or dead.
func (c Chat) Unreadable() bool { return c.DeletedAt != nil || c.Health == HealthDead }

// Usable reports whether new sends may go through the link: it is active and healthy.
func (l Link) Usable() bool { return l.AdminState == StateActive && l.Health == HealthOK }

// Snapshot is an immutable view of the registry. It is built once from the
// repository and never changes; every registry write builds a new one. The
// slices and maps it returns are shared and must not be modified.
type Snapshot struct {
	bots     map[int64]Bot
	chats    map[int64]Chat
	links    map[driver.Pair]Link
	tokens   map[int64]string
	botList  []Bot
	chatList []Chat
	linkList []Link
}

// Build makes a Snapshot of the rows of the registry, tombstones included. It
// opens the sealed token of every bot that is not deleted; the tokens live in
// the Snapshot, in memory only.
func Build(bots []Bot, chats []Chat, links []Link, sealer *keys.Sealer) (*Snapshot, error) {
	s := &Snapshot{
		bots:   make(map[int64]Bot, len(bots)),
		chats:  make(map[int64]Chat, len(chats)),
		links:  make(map[driver.Pair]Link, len(links)),
		tokens: make(map[int64]string, len(bots)),
	}
	for _, b := range bots {
		s.bots[b.ID] = b
		if b.DeletedAt != nil {
			continue
		}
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

// Bots returns every bot, tombstones included, in id order.
func (s *Snapshot) Bots() []Bot { return s.botList }

// Chats returns every chat, tombstones included, in id order.
func (s *Snapshot) Chats() []Chat { return s.chatList }

// Links returns every link in (bot id, chat id) order.
func (s *Snapshot) Links() []Link { return s.linkList }

// Bot returns a bot, a tombstone included.
func (s *Snapshot) Bot(id int64) (Bot, bool) {
	b, ok := s.bots[id]
	return b, ok
}

// Chat returns a chat, a tombstone included.
func (s *Snapshot) Chat(id int64) (Chat, bool) {
	c, ok := s.chats[id]
	return c, ok
}

// Link returns the link of a pair.
func (s *Snapshot) Link(botID, chatID int64) (Link, bool) {
	l, ok := s.links[driver.Pair{BotID: botID, ChatID: chatID}]
	return l, ok
}

// Token returns the token of a bot that is not deleted. Callers use it to build one request and never keep or log it.
func (s *Snapshot) Token(botID int64) (string, bool) {
	t, ok := s.tokens[botID]
	return t, ok
}

// Readable reports whether the file at a location can be read: its bot and its
// chat are known and neither is unreadable.
func (s *Snapshot) Readable(botID, chatID int64) bool {
	bot, okBot := s.bots[botID]
	chat, okChat := s.chats[chatID]
	return okBot && okChat && !bot.Unreadable() && !chat.Unreadable()
}

// Counts reports whether the file at a location counts as a healthy copy: it
// is readable and neither its bot nor its chat is draining.
func (s *Snapshot) Counts(botID, chatID int64) bool {
	return s.Readable(botID, chatID) &&
		s.bots[botID].AdminState != StateDraining &&
		s.chats[chatID].AdminState != StateDraining
}

// Forwardable reports whether a chat can serve as the source of a forward: some
// link of the chat is healthy and its bot is usable.
func (s *Snapshot) Forwardable(chatID int64) bool {
	for _, l := range s.linkList {
		if l.ChatID == chatID && l.Health == HealthOK && s.bots[l.BotID].Usable() {
			return true
		}
	}
	return false
}

// Adoptable reports whether the file at a location is lost to its own bot but
// can still be copied: its chat is readable and forwardable and its bot is not.
func (s *Snapshot) Adoptable(botID, chatID int64) bool {
	bot, okBot := s.bots[botID]
	chat, okChat := s.chats[chatID]
	return okBot && okChat && bot.Unreadable() && !chat.Unreadable() && s.Forwardable(chatID)
}

// Actor chooses the bot that acts on a stored message of a chat, for example to
// delete it. The bot that holds the message does it when it is usable. Otherwise
// it is the usable bot with the lowest id that has a healthy link to the chat
// with the right that right asks for. A chat that is deleted, dead or unknown
// has no actor.
func (s *Snapshot) Actor(botID, chatID int64, right func(Link) bool) (int64, bool) {
	chat, ok := s.chats[chatID]
	if !ok || chat.Unreadable() {
		return 0, false
	}
	if bot, ok := s.bots[botID]; ok && bot.Usable() {
		return botID, true
	}
	for _, l := range s.linkList {
		if l.ChatID == chatID && l.Health == HealthOK && right(l) && s.bots[l.BotID].Usable() {
			return l.BotID, true
		}
	}
	return 0, false
}

// PoolHealth lists the bots and chats whose files callers should treat differently, by id.
type PoolHealth struct {
	// UnreadableBots are the bots that are deleted or dead: their files cannot be read.
	UnreadableBots []int64 `json:"unreadable_bots"`
	// UnreadableChats are the chats that are deleted or dead: their files cannot be read.
	UnreadableChats []int64 `json:"unreadable_chats"`
	// DrainingBots are the bots under evacuation that are not deleted: their files stay readable but stop counting as copies.
	DrainingBots []int64 `json:"draining_bots"`
	// DrainingChats are the chats under evacuation that are not deleted.
	DrainingChats []int64 `json:"draining_chats"`
	// ForwardableChats are the readable chats from which a healthy bot can forward a message.
	ForwardableChats []int64 `json:"forwardable_chats"`
}

// PoolHealth computes the sets of PoolHealth. Every list is in id order and none is nil.
func (s *Snapshot) PoolHealth() PoolHealth {
	out := PoolHealth{
		UnreadableBots:   []int64{},
		UnreadableChats:  []int64{},
		DrainingBots:     []int64{},
		DrainingChats:    []int64{},
		ForwardableChats: []int64{},
	}
	for _, b := range s.botList {
		switch {
		case b.Unreadable():
			out.UnreadableBots = append(out.UnreadableBots, b.ID)
		case b.AdminState == StateDraining:
			out.DrainingBots = append(out.DrainingBots, b.ID)
		}
	}
	for _, c := range s.chatList {
		switch {
		case c.Unreadable():
			out.UnreadableChats = append(out.UnreadableChats, c.ID)
		case c.AdminState == StateDraining:
			out.DrainingChats = append(out.DrainingChats, c.ID)
		}
		if !c.Unreadable() && s.Forwardable(c.ID) {
			out.ForwardableChats = append(out.ForwardableChats, c.ID)
		}
	}
	return out
}

// ControlTarget is a pair that holds recovery snapshots: a control chat and the bot that acts in it.
type ControlTarget = driver.ControlTarget

// ControlTargets returns one target per control chat that can take a snapshot
// now, in chat id order. The bot of a chat is the eligible bot with the lowest
// id. A link that was not probed yet is eligible, so that a restore can start
// before the first probe finishes.
func (s *Snapshot) ControlTargets() []ControlTarget {
	chosen := make(map[int64]int64)
	for _, l := range s.linkList {
		chat := s.chats[l.ChatID]
		if chat.Role != RoleControl || !l.HasDuty(DutyControl) || !controlEligible(s.bots[l.BotID], chat, l) {
			continue
		}
		if _, ok := chosen[l.ChatID]; !ok {
			chosen[l.ChatID] = l.BotID
		}
	}
	out := make([]ControlTarget, 0, len(chosen))
	for chatID, botID := range chosen {
		out = append(out, ControlTarget{ChatID: chatID, BotID: botID})
	}
	slices.SortFunc(out, func(a, b ControlTarget) int { return cmp.Compare(a.ChatID, b.ChatID) })
	return out
}

// controlEligible reports whether a link can carry control documents: bot, chat
// and link exist, are active and not dead, and a link that was probed holds the posting and pinning rights.
func controlEligible(bot Bot, chat Chat, l Link) bool {
	if bot.DeletedAt != nil || chat.DeletedAt != nil {
		return false
	}
	if bot.AdminState != StateActive || chat.AdminState != StateActive || l.AdminState != StateActive {
		return false
	}
	if bot.Health == HealthDead || chat.Health == HealthDead || l.Health == HealthDead {
		return false
	}
	return l.Health != HealthOK || (l.CanPost && l.CanPin)
}

// poolDuty is a duty exercised in the chats of one role.
type poolDuty struct {
	role string
	duty Duty
}

// Warnings lists what the owner should fix: no control target, every bot, chat and link that is dead
// (tombstones left out), and every pool that has links for a duty but none that is usable for it.
func (s *Snapshot) Warnings() []string {
	var out []string
	if len(s.ControlTargets()) == 0 {
		out = append(out, "no control target")
	}
	for _, b := range s.botList {
		if b.DeletedAt == nil && b.Health == HealthDead {
			out = append(out, fmt.Sprintf("bot %d is dead: %s", b.ID, b.HealthReason))
		}
	}
	for _, c := range s.chatList {
		if c.DeletedAt == nil && c.Health == HealthDead {
			out = append(out, fmt.Sprintf("chat %d is dead: %s", c.ID, c.HealthReason))
		}
	}
	for _, l := range s.linkList {
		if l.Health == HealthDead {
			out = append(out, fmt.Sprintf("link %d:%d is dead: %s", l.BotID, l.ChatID, l.HealthReason))
		}
	}
	declared := make(map[poolDuty]bool)
	working := make(map[poolDuty]bool)
	for _, l := range s.linkList {
		chat := s.chats[l.ChatID]
		for _, d := range l.Duties {
			k := poolDuty{role: chat.Role, duty: d}
			declared[k] = true
			if l.Usable() && s.bots[l.BotID].Usable() && chat.Usable() {
				working[k] = true
			}
		}
	}
	pools := make([]poolDuty, 0, len(declared))
	for k := range declared {
		pools = append(pools, k)
	}
	slices.SortFunc(pools, func(a, b poolDuty) int {
		return cmp.Or(strings.Compare(a.role, b.role), slices.Index(dutyOrder, a.duty)-slices.Index(dutyOrder, b.duty))
	})
	for _, k := range pools {
		if !working[k] {
			out = append(out, fmt.Sprintf("pool %q has no usable link for duty %q", k.role, string(k.duty)))
		}
	}
	return out
}

// Query describes a send for Select.
type Query struct {
	// Purpose is the duty the link must carry: ingest, replicate or control.
	Purpose Duty
	// Pool is the role of the chat; control for the purpose control.
	Pool string
	// Avoid lists pairs whose chat is never used and whose bot and domains are avoided while another choice exists.
	Avoid []driver.Pair
	// SourceChat, when not zero, makes the bot need a healthy link to that chat as well: the source of a forward.
	SourceChat int64
}

// Target is the pair a send goes through.
type Target struct {
	// BotID is the bot that sends.
	BotID int64 `json:"bot_id"`
	// ChatID is the chat that receives.
	ChatID int64 `json:"chat_id"`
	// Tier is the tier of the choice, 1 to 3; a higher tier means more of the avoid list was relaxed.
	Tier int `json:"tier"`
}

// avoidSets are the entities that an avoid list names.
type avoidSets struct {
	chats   map[int64]bool
	bots    map[int64]bool
	domains map[string]bool
}

func (s *Snapshot) avoided(avoid []driver.Pair) avoidSets {
	av := avoidSets{
		chats:   make(map[int64]bool),
		bots:    make(map[int64]bool),
		domains: make(map[string]bool),
	}
	for _, p := range avoid {
		av.chats[p.ChatID] = true
		av.bots[p.BotID] = true
		if d := s.bots[p.BotID].Domain; d != "" {
			av.domains[d] = true
		}
		if d := s.chats[p.ChatID].Domain; d != "" {
			av.domains[d] = true
		}
	}
	return av
}

// candidates returns the links that can carry the send, in (bot id, chat id) order.
func (s *Snapshot) candidates(q Query) []Link {
	var out []Link
	for _, l := range s.linkList {
		bot, chat := s.bots[l.BotID], s.chats[l.ChatID]
		// INV TGP-12: only a link that is usable for the purpose and the pool carries a send.
		if !l.Usable() || !bot.Usable() || !chat.Usable() || !l.HasDuty(q.Purpose) || chat.Role != q.Pool {
			continue
		}
		if q.SourceChat != 0 {
			src, ok := s.links[driver.Pair{BotID: l.BotID, ChatID: q.SourceChat}]
			if !ok || src.Health != HealthOK {
				continue
			}
		}
		out = append(out, l)
	}
	return out
}

// tier returns the first non-empty tier of the candidates of q and its links,
// or 0 and nothing. Tier 1 avoids the bots and the domains of the avoid list,
// tier 2 only the bots, tier 3 neither; a chat of the avoid list is in no tier.
func (s *Snapshot) tier(q Query) (int, []Link) {
	av := s.avoided(q.Avoid)
	var all, noBot, noBotNoDomain []Link
	for _, l := range s.candidates(q) {
		// INV TGP-12: a chat named by avoid is never used; the tiers relax only bots and domains.
		if av.chats[l.ChatID] {
			continue
		}
		all = append(all, l)
		if av.bots[l.BotID] {
			continue
		}
		noBot = append(noBot, l)
		if !av.domains[s.bots[l.BotID].Domain] && !av.domains[s.chats[l.ChatID].Domain] {
			noBotNoDomain = append(noBotNoDomain, l)
		}
	}
	switch {
	case len(noBotNoDomain) > 0:
		return 1, noBotNoDomain
	case len(noBot) > 0:
		return 2, noBot
	case len(all) > 0:
		return 3, all
	}
	return 0, nil
}

// Registry holds the current Snapshot and the send limits, and selects the pair of a send.
type Registry struct {
	snap    atomic.Pointer[Snapshot]
	limiter *pool.Pool

	// mu serializes the choice of a send slot, so that two sends never reserve the same one.
	mu       sync.Mutex
	rotation map[string]int
}

// New creates a Registry with an empty Snapshot. The limiter keeps its state across Replace.
func New(limiter *pool.Pool) *Registry {
	r := &Registry{limiter: limiter, rotation: make(map[string]int)}
	r.snap.Store(&Snapshot{})
	return r
}

// Load returns the current Snapshot.
func (r *Registry) Load() *Snapshot { return r.snap.Load() }

// Replace makes s the current Snapshot.
func (r *Registry) Replace(s *Snapshot) { r.snap.Store(s) }

// Block stops all sends of a bot for d, for example after a 429 answer.
func (r *Registry) Block(botID int64, d time.Duration) { r.limiter.Block(botID, d) }

func rotationKey(q Query) string { return string(q.Purpose) + "/" + q.Pool }

// Select chooses the pair of a send and reserves its send slot. It takes the
// first non-empty tier, rotates round-robin over its links and takes the first
// link whose limits allow a send now; otherwise it waits for the earliest one,
// bounded by ctx. The tier is chosen again on every wait, because the registry
// may change meanwhile. It answers ErrNoTarget when no tier has a link.
func (r *Registry) Select(ctx context.Context, q Query) (Target, error) {
	for {
		tier, links := r.snap.Load().tier(q)
		if len(links) == 0 {
			return Target{}, ErrNoTarget
		}
		target, wait, ok := r.take(q, tier, links)
		if ok {
			return target, nil
		}
		if err := driver.Sleep(ctx, wait); err != nil {
			return Target{}, err
		}
	}
}

// take reserves a send slot on the first link of the tier, in rotation order,
// whose limits allow a send now. Otherwise it reports how long until one does.
func (r *Registry) take(q Query, tier int, links []Link) (Target, time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	key := rotationKey(q)
	n := len(links)
	start := r.rotation[key] % n
	wait := time.Duration(-1)
	for i := 0; i < n; i++ {
		idx := (start + i) % n
		l := links[idx]
		pair := driver.Pair{BotID: l.BotID, ChatID: l.ChatID}
		at := r.limiter.Available(pair, now)
		if !at.After(now) {
			r.limiter.Reserve(pair, now)
			r.rotation[key] = idx + 1
			return Target{BotID: l.BotID, ChatID: l.ChatID, Tier: tier}, 0, true
		}
		if d := at.Sub(now); wait < 0 || d < wait {
			wait = d
		}
	}
	return Target{}, wait, false
}

// Plan answers what Select would choose now, without reserving a send slot or
// moving the rotation. When no link is free it names the first one in rotation order.
func (r *Registry) Plan(q Query) (Target, error) {
	tier, links := r.snap.Load().tier(q)
	if len(links) == 0 {
		return Target{}, ErrNoTarget
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	n := len(links)
	start := r.rotation[rotationKey(q)] % n
	for i := 0; i < n; i++ {
		l := links[(start+i)%n]
		if !r.limiter.Available(driver.Pair{BotID: l.BotID, ChatID: l.ChatID}, now).After(now) {
			return Target{BotID: l.BotID, ChatID: l.ChatID, Tier: tier}, nil
		}
	}
	l := links[start]
	return Target{BotID: l.BotID, ChatID: l.ChatID, Tier: tier}, nil
}

// Acquire reserves a send slot on a given pair, waiting for its limits, bounded by ctx.
// It does not look at the state of the pair: the caller chose it.
func (r *Registry) Acquire(ctx context.Context, pair driver.Pair) error {
	for {
		r.mu.Lock()
		now := time.Now()
		at := r.limiter.Available(pair, now)
		if !at.After(now) {
			r.limiter.Reserve(pair, now)
			r.mu.Unlock()
			return nil
		}
		r.mu.Unlock()
		if err := driver.Sleep(ctx, at.Sub(now)); err != nil {
			return err
		}
	}
}
