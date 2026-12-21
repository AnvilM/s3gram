package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"project/tgpool/internal/driver"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/registry"
	"project/tgpool/internal/repo"
)

// BotChecker asks Telegram who owns a bot token.
type BotChecker interface {
	// GetMe returns the identity of the bot of token. It answers driver.ErrBotRejected when Telegram refuses
	// the token and driver.ErrUnavailable when Telegram cannot answer. Its errors never contain the token.
	GetMe(ctx context.Context, token string) (driver.BotInfo, error)
}

// LinkChecker checks links on demand.
type LinkChecker interface {
	// CheckLinks asks Telegram about the links of the pairs and their bots and stores what it learns. checked is
	// false when a link got no answer for a transient reason.
	CheckLinks(ctx context.Context, pairs []driver.Pair) (checked bool, err error)
}

// Admin changes the registry on behalf of the owner. Every change is written to
// the database first and then becomes visible by a rebuild of the registry view.
type Admin struct {
	*Writer
	checker BotChecker
	links   LinkChecker
	log     *slog.Logger
}

// NewAdmin creates an Admin on the writer of the registry.
func NewAdmin(w *Writer, checker BotChecker, links LinkChecker, log *slog.Logger) *Admin {
	return &Admin{Writer: w, checker: checker, links: links, log: log}
}

// LinkResult is the answer to saving a link.
type LinkResult struct {
	registry.Link
	// Checked is false when Telegram could not be asked about the link; its health is then unchanged.
	Checked bool `json:"checked"`
}

// Overview is the answer of the overview of the pool.
type Overview struct {
	// Bots are the registered bots.
	Bots []registry.Bot `json:"bots"`
	// Chats are the registered chats.
	Chats []registry.Chat `json:"chats"`
	// Links are the links between bots and chats.
	Links []registry.Link `json:"links"`
	// Warnings list what the owner should fix.
	Warnings []string `json:"warnings"`
	// FailedDeletes is the number of accepted deletions that Telegram refused for good; read from the database.
	FailedDeletes int64 `json:"failed_deletes"`
}

// CreateBotInput is the body that registers a bot.
type CreateBotInput struct {
	// Token is the bot token; it is validated with Telegram and stored sealed. It is never returned or logged.
	Token string `json:"token"`
	// Label is an optional free-form name, at most 64 characters.
	Label string `json:"label"`
	// Domain is an optional failure domain, at most 64 characters.
	Domain string `json:"domain"`
}

// PatchBotInput is the body that changes a bot. Absent fields stay as they are; at least one field is required.
type PatchBotInput struct {
	// Label replaces the label.
	Label *string `json:"label"`
	// Domain replaces the domain.
	Domain *string `json:"domain"`
	// AdminState is active, disabled or draining.
	AdminState *string `json:"admin_state"`
	// Token replaces the token; it must belong to the same bot id and is validated with Telegram.
	Token *string `json:"token"`
}

// CreateChatInput is the body that registers a chat.
type CreateChatInput struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Role is the pool of the chat; it never changes.
	Role string `json:"role"`
	// Label is an optional free-form name, at most 64 characters.
	Label string `json:"label"`
	// Domain is an optional failure domain, at most 64 characters.
	Domain string `json:"domain"`
}

// PatchChatInput is the body that changes a chat. Absent fields stay as they are; at least one field is required.
type PatchChatInput struct {
	// Label replaces the label.
	Label *string `json:"label"`
	// Domain replaces the domain.
	Domain *string `json:"domain"`
	// AdminState is active, disabled or draining.
	AdminState *string `json:"admin_state"`
}

// PutLinkInput is the body that creates or changes a link.
type PutLinkInput struct {
	// Duties are what the bot may do in the chat: ingest, replicate or both.
	Duties []registry.Duty `json:"duties"`
	// AdminState is active or disabled; absent means active for a new link and unchanged for an existing one.
	AdminState *string `json:"admin_state"`
}

// Overview returns the registry with its warnings. Deleted bots and chats are left out unless includeDeleted is set.
func (a *Admin) Overview(ctx context.Context, includeDeleted bool) (Overview, error) {
	failed, err := a.repo.CountFailedDeletes(ctx)
	if err != nil {
		return Overview{}, err
	}
	view := a.reg.Load()
	out := Overview{
		Bots:          make([]registry.Bot, 0, len(view.Bots())),
		Chats:         make([]registry.Chat, 0, len(view.Chats())),
		Links:         view.Links(),
		Warnings:      view.Warnings(),
		FailedDeletes: failed,
	}
	if out.Links == nil {
		out.Links = []registry.Link{}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	if failed > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d accepted deletions were refused by Telegram and will not be retried", failed))
	}
	for _, b := range view.Bots() {
		if includeDeleted || b.DeletedAt == nil {
			out.Bots = append(out.Bots, b)
		}
	}
	for _, c := range view.Chats() {
		if includeDeleted || c.DeletedAt == nil {
			out.Chats = append(out.Chats, c)
		}
	}
	return out, nil
}

// PoolHealth returns the bots and chats that are unreadable or draining and the chats that can be forwarded from.
func (a *Admin) PoolHealth() registry.PoolHealth {
	return a.reg.Load().PoolHealth()
}

// Capacity answers how long until an ingest into the pool finds a free send slot.
func (a *Admin) Capacity(pool string) (time.Duration, error) {
	var p httpx.Problems
	registry.ValidateRole(&p, "pool", pool)
	if err := p.Err(); err != nil {
		return 0, err
	}
	wait, err := a.reg.Capacity(registry.Query{Purpose: registry.DutyIngest, Pool: pool})
	if errors.Is(err, registry.ErrNoTarget) {
		return 0, httpx.NoTarget(noTargetRetryAfter)
	}
	return wait, err
}

// Bot returns one bot, a deleted one included.
func (a *Admin) Bot(id int64) (registry.Bot, error) {
	b, ok := a.reg.Load().Bot(id)
	if !ok {
		return registry.Bot{}, httpx.NotFound("bot not found")
	}
	return b, nil
}

// Chat returns one chat, a deleted one included.
func (a *Admin) Chat(id int64) (registry.Chat, error) {
	c, ok := a.reg.Load().Chat(id)
	if !ok {
		return registry.Chat{}, httpx.NotFound("chat not found")
	}
	return c, nil
}

// CreateBot validates the token with Telegram and registers the bot as active.
func (a *Admin) CreateBot(ctx context.Context, in CreateBotInput) (registry.Bot, error) {
	in.Label, in.Domain = strings.TrimSpace(in.Label), strings.TrimSpace(in.Domain)
	var p httpx.Problems
	id, ok := registry.BotID(in.Token)
	if !ok {
		p.Add("token", "must be <bot id>:<secret>")
	}
	registry.ValidateText(&p, "label", in.Label)
	registry.ValidateText(&p, "domain", in.Domain)
	if err := p.Err(); err != nil {
		return registry.Bot{}, err
	}
	info, err := a.checkToken(ctx, in.Token, id)
	if err != nil {
		return registry.Bot{}, err
	}
	sealed, err := a.sealer.Seal(id, in.Token)
	if err != nil {
		return registry.Bot{}, fmt.Errorf("seal token of bot %d: %w", id, err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	bot, err := a.repo.InsertBot(ctx, registry.Bot{
		ID:          id,
		Label:       in.Label,
		Domain:      in.Domain,
		Username:    info.Username,
		TokenSealed: sealed,
		AdminState:  registry.StateActive,
		Health:      registry.HealthOK,
	})
	if errors.Is(err, repo.ErrExists) {
		return registry.Bot{}, httpx.Conflict("bot is already registered", nil)
	}
	if err != nil {
		return registry.Bot{}, err
	}
	if err := a.reload(ctx); err != nil {
		return registry.Bot{}, err
	}
	a.log.Info("bot registered", "bot_id", id, "username", info.Username)
	return bot, nil
}

// UpdateBot changes the label, domain, state or token of a bot that is not deleted.
func (a *Admin) UpdateBot(ctx context.Context, id int64, in PatchBotInput) (registry.Bot, error) {
	var p httpx.Problems
	if in.Label == nil && in.Domain == nil && in.AdminState == nil && in.Token == nil {
		p.Add("body", "at least one field is required")
	}
	if in.Label != nil {
		*in.Label = strings.TrimSpace(*in.Label)
		registry.ValidateText(&p, "label", *in.Label)
	}
	if in.Domain != nil {
		*in.Domain = strings.TrimSpace(*in.Domain)
		registry.ValidateText(&p, "domain", *in.Domain)
	}
	if in.AdminState != nil {
		registry.ValidateEntityState(&p, "admin_state", *in.AdminState)
	}
	if in.Token != nil {
		if tokenID, ok := registry.BotID(*in.Token); !ok || tokenID != id {
			p.Add("token", "must be <bot id>:<secret> of this bot")
		}
	}
	if err := p.Err(); err != nil {
		return registry.Bot{}, err
	}
	var sealed []byte
	var username string
	if in.Token != nil {
		info, err := a.checkToken(ctx, *in.Token, id)
		if err != nil {
			return registry.Bot{}, err
		}
		username = info.Username
		if sealed, err = a.sealer.Seal(id, *in.Token); err != nil {
			return registry.Bot{}, fmt.Errorf("seal token of bot %d: %w", id, err)
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	bot, err := a.repo.GetBot(ctx, id)
	if err != nil {
		return registry.Bot{}, notFound("bot", err)
	}
	if bot.DeletedAt != nil {
		return registry.Bot{}, httpx.NotFound("bot not found")
	}
	if in.Label != nil {
		bot.Label = *in.Label
	}
	if in.Domain != nil {
		bot.Domain = *in.Domain
	}
	if in.AdminState != nil {
		bot.AdminState = *in.AdminState
	}
	if sealed != nil {
		bot.TokenSealed = sealed
		bot.Username = username
	}
	out, err := a.repo.UpdateBot(ctx, bot)
	if err != nil {
		return registry.Bot{}, notFound("bot", err)
	}
	if sealed != nil {
		// Telegram accepted the new token a moment ago, which is what a check of the bot would find.
		if _, err := a.repo.SetBotHealth(ctx, id, registry.HealthOK, ""); err != nil {
			return registry.Bot{}, err
		}
	}
	if err := a.reload(ctx); err != nil {
		return registry.Bot{}, err
	}
	if sealed != nil {
		out, _ = a.reg.Load().Bot(id)
	}
	a.log.Info("bot updated", "bot_id", id, "admin_state", out.AdminState, "token_replaced", sealed != nil)
	return out, nil
}

// DeleteBot tombstones a bot that is disabled or draining.
func (a *Admin) DeleteBot(ctx context.Context, id int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var chatIDs []int64
	for _, l := range a.reg.Load().Links() {
		if l.BotID == id {
			chatIDs = append(chatIDs, l.ChatID)
		}
	}
	if err := a.repo.TombstoneBot(ctx, id); err != nil {
		return deleteError("bot", err)
	}
	for _, chatID := range chatIDs {
		if err := a.deriveChat(ctx, chatID); err != nil {
			return err
		}
	}
	if err := a.reload(ctx); err != nil {
		return err
	}
	a.log.Info("bot deleted", "bot_id", id)
	return nil
}

// CreateChat registers a chat as active.
func (a *Admin) CreateChat(ctx context.Context, in CreateChatInput) (registry.Chat, error) {
	in.Label, in.Domain = strings.TrimSpace(in.Label), strings.TrimSpace(in.Domain)
	var p httpx.Problems
	if in.ID == 0 {
		p.Add("id", "must not be zero")
	}
	registry.ValidateRole(&p, "role", in.Role)
	registry.ValidateText(&p, "label", in.Label)
	registry.ValidateText(&p, "domain", in.Domain)
	if err := p.Err(); err != nil {
		return registry.Chat{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	chat, err := a.repo.InsertChat(ctx, registry.Chat{
		ID:         in.ID,
		Label:      in.Label,
		Domain:     in.Domain,
		Role:       in.Role,
		AdminState: registry.StateActive,
		Health:     registry.HealthPending,
	})
	if errors.Is(err, repo.ErrExists) {
		return registry.Chat{}, httpx.Conflict("chat is already registered", nil)
	}
	if err != nil {
		return registry.Chat{}, err
	}
	if err := a.reload(ctx); err != nil {
		return registry.Chat{}, err
	}
	a.log.Info("chat registered", "chat_id", in.ID, "role", in.Role)
	return chat, nil
}

// UpdateChat changes the label, domain or state of a chat that is not deleted.
func (a *Admin) UpdateChat(ctx context.Context, id int64, in PatchChatInput) (registry.Chat, error) {
	var p httpx.Problems
	if in.Label == nil && in.Domain == nil && in.AdminState == nil {
		p.Add("body", "at least one field is required")
	}
	if in.Label != nil {
		*in.Label = strings.TrimSpace(*in.Label)
		registry.ValidateText(&p, "label", *in.Label)
	}
	if in.Domain != nil {
		*in.Domain = strings.TrimSpace(*in.Domain)
		registry.ValidateText(&p, "domain", *in.Domain)
	}
	if in.AdminState != nil {
		registry.ValidateEntityState(&p, "admin_state", *in.AdminState)
	}
	if err := p.Err(); err != nil {
		return registry.Chat{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	chat, err := a.repo.GetChat(ctx, id)
	if err != nil {
		return registry.Chat{}, notFound("chat", err)
	}
	if chat.DeletedAt != nil {
		return registry.Chat{}, httpx.NotFound("chat not found")
	}
	if in.Label != nil {
		chat.Label = *in.Label
	}
	if in.Domain != nil {
		chat.Domain = *in.Domain
	}
	if in.AdminState != nil {
		chat.AdminState = *in.AdminState
	}
	out, err := a.repo.UpdateChat(ctx, chat)
	if err != nil {
		return registry.Chat{}, notFound("chat", err)
	}
	if err := a.reload(ctx); err != nil {
		return registry.Chat{}, err
	}
	a.log.Info("chat updated", "chat_id", id, "admin_state", out.AdminState)
	return out, nil
}

// DeleteChat tombstones a chat that is disabled or draining.
func (a *Admin) DeleteChat(ctx context.Context, id int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.repo.TombstoneChat(ctx, id); err != nil {
		return deleteError("chat", err)
	}
	if err := a.reload(ctx); err != nil {
		return err
	}
	a.log.Info("chat deleted", "chat_id", id)
	return nil
}

// PutLink creates the link of a pair or changes its duties and state, and checks it at once. Both the bot and the
// chat must be registered and not deleted. A check that cannot be done leaves a new link pending and an existing
// link with its health.
func (a *Admin) PutLink(ctx context.Context, botID, chatID int64, in PutLinkInput) (LinkResult, error) {
	out, err := a.putLink(ctx, botID, chatID, in)
	if err != nil {
		return LinkResult{}, err
	}
	checked, err := a.links.CheckLinks(ctx, []driver.Pair{{BotID: botID, ChatID: chatID}})
	if err != nil {
		a.log.Warn("check of a stored link failed", "bot_id", botID, "chat_id", chatID, "err", err)
		return LinkResult{Link: out}, nil
	}
	if fresh, ok := a.reg.Load().Link(botID, chatID); ok {
		out = fresh
	}
	return LinkResult{Link: out, Checked: checked}, nil
}

// putLink writes the link and rebuilds the view.
func (a *Admin) putLink(ctx context.Context, botID, chatID int64, in PutLinkInput) (registry.Link, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	bot, err := a.repo.GetBot(ctx, botID)
	if err != nil {
		return registry.Link{}, notFound("bot", err)
	}
	chat, err := a.repo.GetChat(ctx, chatID)
	if err != nil {
		return registry.Link{}, notFound("chat", err)
	}
	if bot.DeletedAt != nil {
		return registry.Link{}, httpx.NotFound("bot not found")
	}
	if chat.DeletedAt != nil {
		return registry.Link{}, httpx.NotFound("chat not found")
	}
	var p httpx.Problems
	registry.ValidateDuties(&p, "duties", in.Duties)
	if in.AdminState != nil {
		registry.ValidateLinkState(&p, "admin_state", *in.AdminState)
	}
	if err := p.Err(); err != nil {
		return registry.Link{}, err
	}

	link := registry.Link{
		BotID:      botID,
		ChatID:     chatID,
		Duties:     registry.SortDuties(in.Duties),
		AdminState: registry.StateActive,
		Health:     registry.HealthPending,
	}
	if in.AdminState != nil {
		link.AdminState = *in.AdminState
	} else if existing, err := a.repo.GetLink(ctx, botID, chatID); err == nil {
		link.AdminState = existing.AdminState
	} else if !errors.Is(err, repo.ErrNotFound) {
		return registry.Link{}, err
	}
	out, err := a.repo.UpsertLink(ctx, link)
	if err != nil {
		return registry.Link{}, err
	}
	if err := a.deriveChat(ctx, chatID); err != nil {
		return registry.Link{}, err
	}
	if err := a.reload(ctx); err != nil {
		return registry.Link{}, err
	}
	a.log.Info("link stored", "bot_id", botID, "chat_id", chatID, "admin_state", out.AdminState)
	return out, nil
}

// DeleteLink removes the link of a pair.
func (a *Admin) DeleteLink(ctx context.Context, botID, chatID int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.repo.DeleteLink(ctx, botID, chatID); err != nil {
		return notFound("link", err)
	}
	if err := a.deriveChat(ctx, chatID); err != nil {
		return err
	}
	if err := a.reload(ctx); err != nil {
		return err
	}
	a.log.Info("link removed", "bot_id", botID, "chat_id", chatID)
	return nil
}

// Plan answers what a send with the given purpose, pool and avoid list would choose now.
// It reserves no send slot.
func (a *Admin) Plan(purpose, pool string, avoid []driver.Pair) (registry.Target, error) {
	var p httpx.Problems
	duty := registry.Duty(purpose)
	switch duty {
	case registry.DutyIngest, registry.DutyReplicate:
	default:
		p.Add("purpose", "must be ingest or replicate")
	}
	registry.ValidateRole(&p, "pool", pool)
	if err := p.Err(); err != nil {
		return registry.Target{}, err
	}
	t, err := a.reg.Plan(registry.Query{Purpose: duty, Pool: pool, Avoid: avoid})
	if errors.Is(err, registry.ErrNoTarget) {
		return registry.Target{}, httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "no target")
	}
	return t, err
}

// checkToken asks Telegram who owns token and requires that it is the bot with the given id.
func (a *Admin) checkToken(ctx context.Context, token string, id int64) (driver.BotInfo, error) {
	info, err := a.checker.GetMe(ctx, token)
	var le *driver.LimitError
	switch {
	case errors.As(err, &le):
		return driver.BotInfo{}, httpx.RateLimited(http.StatusTooManyRequests, le.RetryAfter)
	case errors.Is(err, driver.ErrBotRejected):
		return driver.BotInfo{}, httpx.ValidationFailed(httpx.Problem{Field: "token", Problem: "rejected by Telegram"})
	case errors.Is(err, driver.ErrUnavailable):
		return driver.BotInfo{}, httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "Telegram is unavailable")
	case err != nil:
		return driver.BotInfo{}, fmt.Errorf("check token of bot %d: %w", id, err)
	}
	if info.ID != id {
		return driver.BotInfo{}, httpx.ValidationFailed(httpx.Problem{Field: "token", Problem: "belongs to another bot than its id says"})
	}
	return info, nil
}

// notFound maps a repository miss to 404 and passes any other error on.
func notFound(what string, err error) error {
	if errors.Is(err, repo.ErrNotFound) {
		return httpx.NotFound(what + " not found")
	}
	return err
}

// deleteError maps the outcome of a tombstone or a link removal to an API error.
func deleteError(what string, err error) error {
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return httpx.NotFound(what + " not found")
	case errors.Is(err, repo.ErrConflict):
		return httpx.Conflict(what+" must be disabled or draining before it is deleted", nil)
	}
	return err
}
