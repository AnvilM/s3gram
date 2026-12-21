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

// Revision returns the last pool event that the rows of the view contain.
func (s *View) Revision() int64 { return s.revision }

// Build makes a View of the rows of the registry, tombstones included. It
// opens the sealed token of every bot that is not deleted; the tokens live in
// the View, in memory only.
func Build(bots []Bot, chats []Chat, links []Link, sealer *keys.Sealer) (*View, error) {
	s := &View{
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
func (s *View) Bots() []Bot { return s.botList }

// Chats returns every chat, tombstones included, in id order.
func (s *View) Chats() []Chat { return s.chatList }

// Links returns every link in (bot id, chat id) order.
func (s *View) Links() []Link { return s.linkList }

// Bot returns a bot, a tombstone included.
func (s *View) Bot(id int64) (Bot, bool) {
	b, ok := s.bots[id]
	return b, ok
}

// Chat returns a chat, a tombstone included.
func (s *View) Chat(id int64) (Chat, bool) {
	c, ok := s.chats[id]
	return c, ok
}

// Link returns the link of a pair.
func (s *View) Link(botID, chatID int64) (Link, bool) {
	l, ok := s.links[driver.Pair{BotID: botID, ChatID: chatID}]
	return l, ok
}

// Token returns the token of a bot that is not deleted. Callers use it to build one request and never keep or log it.
func (s *View) Token(botID int64) (string, bool) {
	t, ok := s.tokens[botID]
	return t, ok
}

// Readable reports whether the file at a location can be read: its bot and its
// chat are known and neither is unreadable.
func (s *View) Readable(botID, chatID int64) bool {
	bot, okBot := s.bots[botID]
	chat, okChat := s.chats[chatID]
	return okBot && okChat && !bot.Unreadable() && !chat.Unreadable()
}

// Counts reports whether the file at a location counts as a healthy copy: it
// is readable and neither its bot nor its chat is draining.
func (s *View) Counts(botID, chatID int64) bool {
	return s.Readable(botID, chatID) &&
		s.bots[botID].AdminState != StateDraining &&
		s.chats[chatID].AdminState != StateDraining
}

// healthy reports whether the link of a pair exists and is healthy.
func (s *View) healthy(botID, chatID int64) bool {
	l, ok := s.links[driver.Pair{BotID: botID, ChatID: chatID}]
	return ok && l.Healthy()
}

// Forwardable reports whether a chat can serve as the source of a forward: some
// link of the chat is healthy and its bot is usable.
func (s *View) Forwardable(chatID int64) bool {
	for _, l := range s.linkList {
		if l.ChatID == chatID && l.Health == HealthOK && s.bots[l.BotID].Usable() {
			return true
		}
	}
	return false
}

// Adoptable reports whether the file at a location is lost to its own bot but
// can still be copied: its chat is readable and forwardable and its bot is not.
func (s *View) Adoptable(botID, chatID int64) bool {
	bot, okBot := s.bots[botID]
	chat, okChat := s.chats[chatID]
	return okBot && okChat && bot.Unreadable() && !chat.Unreadable() && s.Forwardable(chatID)
}

// Actor chooses the bot that acts on a stored message of a chat, for example to
// delete it. The bot that holds the message does it when it is usable and its
// link to the chat is not dead. Otherwise
// it is the usable bot with the lowest id that has a healthy link to the chat
// with the right to delete. A chat that is deleted, dead or unknown has no actor.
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
	// DeletedBots are the tombstoned bots; they are listed as unreadable too.
	DeletedBots []int64 `json:"deleted_bots"`
	// DeletedChats are the tombstoned chats; they are listed as unreadable too.
	DeletedChats []int64 `json:"deleted_chats"`
	// Chats are the chats that are not deleted, with the topology that callers need, in id order.
	Chats []PoolChat `json:"chats"`
	// Revision is the last pool event that these sets contain.
	Revision int64 `json:"revision"`
}

// PoolChat is a chat of the pool topology.
type PoolChat struct {
	// ID is the chat id.
	ID int64 `json:"id"`
	// Type is storage or forward.
	Type string `json:"type"`
	// AdminState is active, disabled or draining.
	AdminState string `json:"admin_state"`
	// SourceChatIDs are the storage chats whose files the chat holds copies of, in id order; never nil.
	SourceChatIDs []int64 `json:"source_chat_ids"`
}

// PoolHealth computes the sets of PoolHealth. Every list is in id order and none is nil.
func (s *View) PoolHealth() PoolHealth {
	out := PoolHealth{
		UnreadableBots:   []int64{},
		UnreadableChats:  []int64{},
		DrainingBots:     []int64{},
		DrainingChats:    []int64{},
		ForwardableChats: []int64{},
		DeletedBots:      []int64{},
		DeletedChats:     []int64{},
		Chats:            []PoolChat{},
		Revision:         s.revision,
	}
	for _, b := range s.botList {
		if b.DeletedAt != nil {
			out.DeletedBots = append(out.DeletedBots, b.ID)
		}
		switch {
		case b.Unreadable():
			out.UnreadableBots = append(out.UnreadableBots, b.ID)
		case b.AdminState == StateDraining:
			out.DrainingBots = append(out.DrainingBots, b.ID)
		}
	}
	for _, c := range s.chatList {
		if c.DeletedAt != nil {
			out.DeletedChats = append(out.DeletedChats, c.ID)
		} else {
			out.Chats = append(out.Chats, PoolChat{
				ID:            c.ID,
				Type:          c.Type,
				AdminState:    c.AdminState,
				SourceChatIDs: append([]int64{}, c.SourceChatIDs...),
			})
		}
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

// Warnings lists what the owner should fix, in this order: every bot, chat and link that is dead (tombstones left
// out), every pending link, a registry with no usable storage chat, chats without bots, forward chats without
// sources, storage chats that are a source of no forward chat, forward chats with a source that no bot can forward
// from, chats with exactly one usable bot and storage chats that could not be restored.
func (s *View) Warnings() []string {
	var out []string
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
		if l.Health == HealthPending {
			out = append(out, fmt.Sprintf("link %d:%d is pending: check it", l.BotID, l.ChatID))
		}
	}
	if len(s.uploadGroups()) == 0 {
		out = append(out, "no usable storage chat")
	}
	isSource := make(map[int64]bool)
	for _, c := range s.chatList {
		if c.DeletedAt != nil {
			continue
		}
		if len(c.BotIDs) == 0 {
			out = append(out, fmt.Sprintf("chat %d has no bots", c.ID))
		}
		if c.Type == ChatForward && len(c.SourceChatIDs) == 0 {
			out = append(out, fmt.Sprintf("forward chat %d has no sources", c.ID))
		}
		if c.Type == ChatForward {
			for _, id := range c.SourceChatIDs {
				isSource[id] = true
			}
		}
	}
	for _, c := range s.chatList {
		if c.DeletedAt == nil && c.Type == ChatStorage && !isSource[c.ID] {
			out = append(out, fmt.Sprintf("storage chat %d is a source of no forward chat", c.ID))
		}
	}
	for _, f := range s.chatList {
		if f.DeletedAt != nil || f.Type != ChatForward {
			continue
		}
		for _, src := range f.SourceChatIDs {
			if !s.hasForwarder(f.ID, src) {
				out = append(out, fmt.Sprintf("forward chat %d has no bot with healthy links to both the chat and its source %d", f.ID, src))
			}
		}
	}
	for _, c := range s.chatList {
		if c.DeletedAt == nil && s.usableBots(c) == 1 {
			out = append(out, fmt.Sprintf("chat %d has exactly one usable bot", c.ID))
		}
	}
	for _, c := range s.chatList {
		if c.DeletedAt == nil && c.Type == ChatStorage && !s.restorable(c.ID) {
			out = append(out, fmt.Sprintf("storage chat %d cannot be restored: no forward chat with it as a source has a healthy link to a bot of another storage chat", c.ID))
		}
	}
	return out
}

// usableBots counts the usable bots of a chat that have a healthy link to it.
func (s *View) usableBots(c Chat) int {
	n := 0
	for _, id := range c.BotIDs {
		if b, ok := s.bots[id]; ok && b.Usable() && s.healthy(id, c.ID) {
			n++
		}
	}
	return n
}

// hasForwarder reports whether some usable bot of the forward chat has healthy links to the chat and to the source.
func (s *View) hasForwarder(forwardID, sourceID int64) bool {
	f, ok := s.chats[forwardID]
	if !ok {
		return false
	}
	for _, id := range f.BotIDs {
		if b, ok := s.bots[id]; ok && b.Usable() && s.healthy(id, forwardID) && s.healthy(id, sourceID) {
			return true
		}
	}
	return false
}

// restorable reports whether a lost storage chat could be restored: some forward chat that has it as a source
// has a healthy link to a usable bot that is attached to another storage chat that is not deleted.
func (s *View) restorable(storageID int64) bool {
	for _, f := range s.chatList {
		if f.DeletedAt != nil || f.Type != ChatForward || !slices.Contains(f.SourceChatIDs, storageID) {
			continue
		}
		for _, id := range f.BotIDs {
			if b, ok := s.bots[id]; !ok || !b.Usable() || !s.healthy(id, f.ID) {
				continue
			}
			for _, t := range s.chatList {
				if t.DeletedAt == nil && t.Type == ChatStorage && t.ID != storageID && slices.Contains(t.BotIDs, id) {
					return true
				}
			}
		}
	}
	return false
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

// uploadGroups returns the candidates of an upload: the storage chats that are usable, with their usable bots
// that have a healthy link, in chat id order. A chat without such a bot is left out.
func (s *View) uploadGroups() []group {
	var out []group
	for _, c := range s.chatList {
		// INV TGP-12: an upload goes only through a usable bot of a usable storage chat.
		if c.Type != ChatStorage || !c.Usable() {
			continue
		}
		var ids []int64
		for _, id := range c.BotIDs {
			if b, ok := s.bots[id]; ok && b.Usable() && s.healthy(id, c.ID) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			out = append(out, group{chatID: c.ID, botIDs: ids})
		}
	}
	return out
}

// forwardGroups returns the candidates of a forward of a message of the source chat into one of the targets, in
// chat id order. A target is a usable chat of either type. A bot is attached to the target, usable, and has a
// healthy link to the target and to the source chat; the source and a target may be the same chat.
func (s *View) forwardGroups(source int64, targets []int64) []group {
	ids := slices.Clone(targets)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var out []group
	for _, t := range ids {
		c, ok := s.chats[t]
		// INV TGP-12: a forward goes only through a usable bot of a usable chat, and the bot needs a healthy link to the source chat as well.
		if !ok || !c.Usable() {
			continue
		}
		var bots []int64
		for _, id := range c.BotIDs {
			if b, ok := s.bots[id]; ok && b.Usable() && s.healthy(id, t) && s.healthy(id, source) {
				bots = append(bots, id)
			}
		}
		if len(bots) > 0 {
			out = append(out, group{chatID: t, botIDs: bots})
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

// BlockedFor returns how long a block still stops the sends of a bot; 0 when none does.
func (r *Registry) BlockedFor(botID int64) time.Duration { return r.limiter.BlockedFor(botID, time.Now()) }

// SelectUpload chooses the pair of an upload and reserves its send slot, without waiting. It goes round-robin
// over the storage chats, then over the bots of the chosen chat, and skips a pair under a send limit. It answers
// ErrNoTarget when no pair is a candidate and a driver.LimitError, with the shortest wait, when every candidate
// is limited; nothing is reserved then.
func (r *Registry) SelectUpload() (Target, error) {
	return r.pick(kindUpload, r.view.Load().uploadGroups(), false)
}

// SelectForward chooses the pair of a forward of a message of the source chat into one of the target chats and
// reserves its send slot, without waiting. It goes round-robin over the targets, then over the bots of the
// chosen target, and skips a pair under a send limit. It answers ErrNoTarget when no pair is a candidate and a
// driver.LimitError, with the shortest wait, when every candidate is limited; nothing is reserved then.
func (r *Registry) SelectForward(source int64, targets []int64) (Target, error) {
	return r.pick(kindForward, r.view.Load().forwardGroups(source, targets), true)
}

// HasTarget reports whether some target chat is usable and has a usable bot with a healthy link to it, whatever
// the source chat of a forward is. It tells a forward with no usable target from one whose source no bot can reach.
func (r *Registry) HasTarget(targets []int64) bool {
	view := r.view.Load()
	for _, t := range targets {
		if len(view.forwardGroups(t, []int64{t})) > 0 {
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

// Capacity answers how long until an upload finds a free send slot, 0 when one is free now. It reserves nothing
// and leaves the rotation alone. It answers ErrNoTarget when no pair is a candidate.
func (r *Registry) Capacity() (time.Duration, error) {
	groups := r.view.Load().uploadGroups()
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
func (r *Registry) ReuseUpload(pair driver.Pair) bool {
	return r.reuse(pair, r.view.Load().uploadGroups(), false)
}

// ReuseForward records a forward through pair without gating it, for the retry of a forward that found no free
// slot. It reports false, and records nothing, when the pair can no longer forward a message of the source chat
// or its bot is blocked by a 429.
func (r *Registry) ReuseForward(pair driver.Pair, source int64) bool {
	return r.reuse(pair, r.view.Load().forwardGroups(source, []int64{pair.ChatID}), true)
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
