package service

import (
	"context"
	"fmt"
	"strconv"

	"project/tgpool/internal/registry"
)

// bootstrapDomain is the failure domain of every bot and chat that the bootstrap seed creates.
const bootstrapDomain = "bootstrap"

// SeedBot is a bot of the bootstrap seed.
type SeedBot struct {
	// ID is the bot id: the digits before the first colon of the token.
	ID int64
	// Token is the bot token; it is stored sealed and never logged.
	Token string
}

// SeedChat is a chat of the bootstrap seed.
type SeedChat struct {
	// ID is the Telegram chat id.
	ID int64
	// Role is the pool of the chat.
	Role string
}

// Seed fills the registry from the bootstrap bots and chats, in one transaction,
// when the registry holds no bot and no chat row. Every bot gets a link to every
// chat: the duty control for a chat of the role control, the duties ingest and
// replicate for any other. Seeded rows are active and not probed yet. It reports whether it
// seeded; call Reload afterwards, and probe.
func (a *Admin) Seed(ctx context.Context, bots []SeedBot, chats []SeedChat) (bool, error) {
	if len(bots) == 0 && len(chats) == 0 {
		return false, nil
	}
	botRows := make([]registry.Bot, 0, len(bots))
	for _, b := range bots {
		sealed, err := a.sealer.Seal(b.ID, b.Token)
		if err != nil {
			return false, fmt.Errorf("seal token of bot %d: %w", b.ID, err)
		}
		botRows = append(botRows, registry.Bot{
			ID:          b.ID,
			Label:       "bootstrap-" + strconv.FormatInt(b.ID, 10),
			Domain:      bootstrapDomain,
			TokenSealed: sealed,
			AdminState:  registry.StateActive,
			Health:      registry.HealthPending,
		})
	}
	chatRows := make([]registry.Chat, 0, len(chats))
	var linkRows []registry.Link
	for _, c := range chats {
		chatRows = append(chatRows, registry.Chat{
			ID:         c.ID,
			Label:      "bootstrap-" + strconv.FormatInt(c.ID, 10),
			Domain:     bootstrapDomain,
			Role:       c.Role,
			AdminState: registry.StateActive,
			Health:     registry.HealthPending,
		})
		duties := []registry.Duty{registry.DutyIngest, registry.DutyReplicate}
		if c.Role == registry.RoleControl {
			duties = []registry.Duty{registry.DutyControl}
		}
		for _, b := range bots {
			linkRows = append(linkRows, registry.Link{
				BotID:      b.ID,
				ChatID:     c.ID,
				Duties:     duties,
				AdminState: registry.StateActive,
				Health:     registry.HealthPending,
			})
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	seeded, err := a.repo.SeedIfEmpty(ctx, botRows, chatRows, linkRows)
	if err != nil {
		return false, err
	}
	if seeded {
		a.log.Info("registry seeded from the bootstrap variables", "bots", len(botRows), "chats", len(chatRows), "links", len(linkRows))
	}
	return seeded, nil
}
