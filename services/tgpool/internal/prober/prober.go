// Package prober asks Telegram whether the bots and links of the registry
// still work and reports what it learns, so that dead entities stop being used
// and revived ones come back without the owner's help.
package prober

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/registry"
)

// Telegram is what the prober needs from the driver. Neither call changes the registry.
type Telegram interface {
	// GetMe asks who owns token; it answers driver.ErrBotRejected when Telegram refuses it.
	GetMe(ctx context.Context, token string) (driver.BotInfo, error)
	// ChatMember asks for the membership of bot botID in the chat; see driver.Driver.
	ChatMember(ctx context.Context, token string, botID, chatID int64) (driver.Member, error)
}

// Sink takes the outcome of a probe round.
type Sink interface {
	// Apply stores the observations and rebuilds the registry snapshot.
	Apply(ctx context.Context, o registry.Observation) error
}

// Prober probes bots with getMe and links with getChatMember.
type Prober struct {
	reg      *registry.Registry
	tg       Telegram
	sink     Sink
	interval time.Duration
	log      *slog.Logger

	// mu lets one round run at a time, so that a requested round never overlaps the periodic one.
	mu sync.Mutex
}

// New creates a Prober that runs a round every interval.
func New(reg *registry.Registry, tg Telegram, sink Sink, interval time.Duration, log *slog.Logger) *Prober {
	return &Prober{reg: reg, tg: tg, sink: sink, interval: interval, log: log}
}

// Run probes once at start and then every interval until ctx ends.
func (p *Prober) Run(ctx context.Context) {
	if err := p.Round(ctx); err != nil && ctx.Err() == nil {
		p.log.Error("probe round failed", "err", err)
	}
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := p.Round(ctx); err != nil && ctx.Err() == nil {
				p.log.Error("probe round failed", "err", err)
			}
		}
	}
}

// Round probes every bot that is not deleted and every link whose bot is not dead, and returns when
// the outcome is stored.
func (p *Prober) Round(ctx context.Context) error {
	snap := p.reg.Load()
	var bots []int64
	for _, b := range snap.Bots() {
		if b.DeletedAt == nil {
			bots = append(bots, b.ID)
		}
	}
	var pairs []driver.Pair
	for _, l := range snap.Links() {
		pairs = append(pairs, driver.Pair{BotID: l.BotID, ChatID: l.ChatID})
	}
	return p.probe(ctx, bots, pairs)
}

// ProbeLinks probes the given links and their bots, for a link that was just created or restored.
func (p *Prober) ProbeLinks(ctx context.Context, pairs []driver.Pair) error {
	var bots []int64
	for _, pr := range pairs {
		if !slices.Contains(bots, pr.BotID) {
			bots = append(bots, pr.BotID)
		}
	}
	return p.probe(ctx, bots, pairs)
}

func (p *Prober) probe(ctx context.Context, botIDs []int64, pairs []driver.Pair) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap := p.reg.Load()
	var obs registry.Observation

	// refused holds the bots that Telegram refused in this round, accepted the ones it accepted.
	refused := make(map[int64]bool)
	accepted := make(map[int64]bool)
	for _, id := range botIDs {
		token, ok := snap.Token(id)
		if !ok {
			continue
		}
		info, err := p.tg.GetMe(ctx, token)
		switch {
		case err == nil:
			accepted[id] = true
			obs.Bots = append(obs.Bots, registry.BotObservation{BotID: id, Health: registry.HealthOK, Username: info.Username})
		case errors.Is(err, driver.ErrBotRejected):
			refused[id] = true
			obs.Bots = append(obs.Bots, registry.BotObservation{BotID: id, Health: registry.HealthDead, Reason: registry.ReasonUnauthorized})
		default:
			p.log.Warn("probe of a bot failed", "bot_id", id, "err", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}

	for _, pr := range pairs {
		bot, ok := snap.Bot(pr.BotID)
		if !ok || bot.DeletedAt != nil || refused[pr.BotID] || (bot.Health == registry.HealthDead && !accepted[pr.BotID]) {
			continue
		}
		token, ok := snap.Token(pr.BotID)
		if !ok {
			continue
		}
		member, err := p.tg.ChatMember(ctx, token, pr.BotID, pr.ChatID)
		switch {
		case err == nil:
			obs.Links = append(obs.Links, linkObservation(pr, member))
		case errors.Is(err, driver.ErrChatNotFound):
			obs.Links = append(obs.Links, deadLink(pr, registry.ReasonChatNotFound))
		case errors.Is(err, driver.ErrForbidden):
			obs.Links = append(obs.Links, deadLink(pr, registry.ReasonForbidden))
		case errors.Is(err, driver.ErrBotRejected):
			refused[pr.BotID] = true
			obs.Bots = append(obs.Bots, registry.BotObservation{BotID: pr.BotID, Health: registry.HealthDead, Reason: registry.ReasonUnauthorized})
		default:
			p.log.Warn("probe of a link failed", "bot_id", pr.BotID, "chat_id", pr.ChatID, "err", err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return p.sink.Apply(ctx, obs)
}

// linkObservation judges the membership of a bot: an administrator or the creator that may post is healthy,
// an administrator that may not post and any other status make the link dead.
func linkObservation(pr driver.Pair, m driver.Member) registry.LinkObservation {
	o := registry.LinkObservation{BotID: pr.BotID, ChatID: pr.ChatID, CanPost: m.CanPost, CanDelete: m.CanDelete, CanPin: m.CanPin}
	switch {
	case m.Status != "creator" && m.Status != "administrator":
		o.Health, o.Reason = registry.HealthDead, cmp.Or(m.Status, "unknown_status")
		o.CanPost, o.CanDelete, o.CanPin = false, false, false
	case !m.CanPost:
		o.Health, o.Reason = registry.HealthDead, registry.ReasonNoPostRight
	default:
		o.Health = registry.HealthOK
	}
	return o
}

// deadLink is the observation of a link that Telegram does not let the bot use; it holds no rights.
func deadLink(pr driver.Pair, reason string) registry.LinkObservation {
	return registry.LinkObservation{BotID: pr.BotID, ChatID: pr.ChatID, Health: registry.HealthDead, Reason: reason}
}
