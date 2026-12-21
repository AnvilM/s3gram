// Package linkcheck asks Telegram whether a saved link and its bot work and
// reports what it learns, so that the link can be used or is marked dead.
package linkcheck

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/registry"
)

// Telegram is what the checker needs from the driver. Neither call changes the registry.
type Telegram interface {
	// GetMe asks who owns token; it answers driver.ErrBotRejected when Telegram refuses it.
	GetMe(ctx context.Context, token string) (driver.BotInfo, error)
	// ChatMember asks for the membership of bot botID in the chat; see driver.Driver.
	ChatMember(ctx context.Context, token string, botID, chatID int64) (driver.Member, error)
}

// Sink takes the outcome of a check.
type Sink interface {
	// Apply stores the observations and rebuilds the registry view.
	Apply(ctx context.Context, o registry.Observation) error
}

// Checker checks bots with getMe and links with getChatMember.
type Checker struct {
	reg  *registry.Registry
	tg   Telegram
	sink Sink
	log  *slog.Logger

	// mu lets one check run at a time, so that an older outcome never overwrites a newer one.
	mu sync.Mutex
}

// New creates a Checker.
func New(reg *registry.Registry, tg Telegram, sink Sink, log *slog.Logger) *Checker {
	return &Checker{reg: reg, tg: tg, sink: sink, log: log}
}

// CheckLinks checks the given links and their bots and stores what Telegram answers. checked is false when a
// link got no answer for a transient reason; its health is then left as it is.
func (c *Checker) CheckLinks(ctx context.Context, pairs []driver.Pair) (checked bool, err error) {
	var botIDs []int64
	for _, pr := range pairs {
		if !slices.Contains(botIDs, pr.BotID) {
			botIDs = append(botIDs, pr.BotID)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	view := c.reg.Load()
	var obs registry.Observation
	checked = true

	// refused holds the bots that Telegram refused in this check, accepted the ones it accepted.
	refused := make(map[int64]bool)
	accepted := make(map[int64]bool)
	for _, id := range botIDs {
		token, ok := view.Token(id)
		if !ok {
			continue
		}
		info, err := c.tg.GetMe(ctx, token)
		switch {
		case err == nil:
			accepted[id] = true
			obs.Bots = append(obs.Bots, registry.BotObservation{BotID: id, Health: registry.HealthOK, Username: info.Username})
		case errors.Is(err, driver.ErrBotRejected):
			refused[id] = true
			obs.Bots = append(obs.Bots, registry.BotObservation{BotID: id, Health: registry.HealthDead, Reason: registry.ReasonUnauthorized})
		default:
			c.log.Warn("check of a bot failed", "bot_id", id, "err", err)
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
	}

	for _, pr := range pairs {
		if refused[pr.BotID] {
			// The answer about the bot settles the link: it cannot be used.
			continue
		}
		bot, ok := view.Bot(pr.BotID)
		if !ok || bot.DeletedAt != nil || (bot.Health == registry.HealthDead && !accepted[pr.BotID]) {
			checked = false
			continue
		}
		token, ok := view.Token(pr.BotID)
		if !ok {
			checked = false
			continue
		}
		member, err := c.tg.ChatMember(ctx, token, pr.BotID, pr.ChatID)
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
			checked = false
			c.log.Warn("check of a link failed", "bot_id", pr.BotID, "chat_id", pr.ChatID, "err", err)
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
	}
	if err := c.sink.Apply(ctx, obs); err != nil {
		return false, err
	}
	return checked, nil
}

// linkObservation judges the membership of a bot: an administrator or the creator that may post is healthy,
// an administrator that may not post and any other status make the link dead.
func linkObservation(pr driver.Pair, m driver.Member) registry.LinkObservation {
	o := registry.LinkObservation{BotID: pr.BotID, ChatID: pr.ChatID, CanPost: m.CanPost, CanDelete: m.CanDelete}
	switch {
	case m.Status != "creator" && m.Status != "administrator":
		o.Health, o.Reason = registry.HealthDead, cmp.Or(m.Status, "unknown_status")
		o.CanPost, o.CanDelete = false, false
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
