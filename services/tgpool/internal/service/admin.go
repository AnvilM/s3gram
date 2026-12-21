package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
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

// LinkResult is the answer to checking a link.
type LinkResult struct {
	registry.Link
	// Checked is false when Telegram could not be asked about the link; its health is then unchanged.
	Checked bool `json:"checked"`
}

// ChatResult is the answer to changing the bots or the sources of a chat.
type ChatResult struct {
	registry.Chat
	// Checked is false when Telegram could not be asked about the new links; their health is then unchanged.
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
}

// PatchBotInput is the body that changes a bot. Absent fields stay as they are; at least one field is required.
type PatchBotInput struct {
	// Label replaces the label.
	Label *string `json:"label"`
	// AdminState is active, disabled or draining.
	AdminState *string `json:"admin_state"`
	// Token replaces the token; it must belong to the same bot id and is validated with Telegram.
	Token *string `json:"token"`
}

// CreateChatInput is the body that registers a chat.
type CreateChatInput struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Type is storage or forward; it never changes.
	Type string `json:"type"`
	// Label is an optional free-form name, at most 64 characters.
	Label string `json:"label"`
}

// PatchChatInput is the body that changes a chat. Absent fields stay as they are; at least one field is required.
type PatchChatInput struct {
	// Label replaces the label.
	Label *string `json:"label"`
	// AdminState is active, disabled or draining.
	AdminState *string `json:"admin_state"`
}

// SetChatBotsInput is the body that replaces the bots of a chat.
type SetChatBotsInput struct {
	// BotIDs are the bots to attach; an empty list detaches every bot. Absent or null is refused.
	BotIDs []int64 `json:"bot_ids"`
}

// SetChatSourcesInput is the body that replaces the sources of a forward chat.
type SetChatSourcesInput struct {
	// ChatIDs are the storage chats to copy from; an empty list removes every source. Absent or null is refused.
	ChatIDs []int64 `json:"chat_ids"`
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

// Capacity answers how long until an upload finds a free send slot.
func (a *Admin) Capacity() (time.Duration, error) {
	wait, err := a.reg.Capacity()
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
	in.Label = strings.TrimSpace(in.Label)
	var p httpx.Problems
	id, ok := registry.BotID(in.Token)
	if !ok {
		p.Add("token", "must be <bot id>:<secret>")
	}
	registry.ValidateText(&p, "label", in.Label)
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

// UpdateBot changes the label, state or token of a bot that is not deleted.
func (a *Admin) UpdateBot(ctx context.Context, id int64, in PatchBotInput) (registry.Bot, error) {
	var p httpx.Problems
	if in.Label == nil && in.AdminState == nil && in.Token == nil {
		p.Add("body", "at least one field is required")
	}
	if in.Label != nil {
		*in.Label = strings.TrimSpace(*in.Label)
		registry.ValidateText(&p, "label", *in.Label)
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
	chatIDs := a.chatsOfBots([]int64{id})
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

// CreateChat registers a chat as active, with no bots and no sources.
func (a *Admin) CreateChat(ctx context.Context, in CreateChatInput) (registry.Chat, error) {
	in.Label = strings.TrimSpace(in.Label)
	var p httpx.Problems
	if in.ID == 0 {
		p.Add("id", "must not be zero")
	}
	registry.ValidateChatType(&p, "type", in.Type)
	registry.ValidateText(&p, "label", in.Label)
	if err := p.Err(); err != nil {
		return registry.Chat{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	chat, err := a.repo.InsertChat(ctx, registry.Chat{
		ID:         in.ID,
		Label:      in.Label,
		Type:       in.Type,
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
	a.log.Info("chat registered", "chat_id", in.ID, "type", in.Type)
	return chat, nil
}

// UpdateChat changes the label or state of a chat that is not deleted.
func (a *Admin) UpdateChat(ctx context.Context, id int64, in PatchChatInput) (registry.Chat, error) {
	var p httpx.Problems
	if in.Label == nil && in.AdminState == nil {
		p.Add("body", "at least one field is required")
	}
	if in.Label != nil {
		*in.Label = strings.TrimSpace(*in.Label)
		registry.ValidateText(&p, "label", *in.Label)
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
	var chatIDs []int64
	if chat, ok := a.reg.Load().Chat(id); ok {
		chatIDs = a.chatsOfBots(chat.BotIDs)
	}
	if err := a.repo.TombstoneChat(ctx, id); err != nil {
		return deleteError("chat", err)
	}
	for _, chatID := range chatIDs {
		if err := a.deriveChat(ctx, chatID); err != nil {
			return err
		}
	}
	if err := a.reload(ctx); err != nil {
		return err
	}
	a.log.Info("chat deleted", "chat_id", id)
	return nil
}

// SetChatBots replaces the bots attached to a chat. The links follow the configuration in the same transaction;
// the new links are checked at once, after the change is committed.
func (a *Admin) SetChatBots(ctx context.Context, chatID int64, in SetChatBotsInput) (ChatResult, error) {
	var p httpx.Problems
	if in.BotIDs == nil {
		p.Add("bot_ids", "required; an empty list detaches every bot")
	}
	if err := p.Err(); err != nil {
		return ChatResult{}, err
	}
	return a.reconfigure(ctx, chatID,
		func(chat registry.Chat) error {
			var p httpx.Problems
			seen := make(map[int64]bool, len(in.BotIDs))
			for _, id := range in.BotIDs {
				if seen[id] {
					p.Addf("bot_ids", "bot %d is listed twice", id)
				}
				seen[id] = true
				bot, err := a.repo.GetBot(ctx, id)
				if errors.Is(err, repo.ErrNotFound) || (err == nil && bot.DeletedAt != nil) {
					p.Addf("bot_ids", "bot %d is unknown or deleted", id)
					continue
				}
				if err != nil {
					return err
				}
			}
			return p.Err()
		},
		func() error { return a.repo.SetChatBots(ctx, chatID, in.BotIDs) })
}

// SetChatSources replaces the sources of a forward chat. The links follow the configuration in the same
// transaction; the new links are checked at once, after the change is committed.
func (a *Admin) SetChatSources(ctx context.Context, chatID int64, in SetChatSourcesInput) (ChatResult, error) {
	var p httpx.Problems
	if in.ChatIDs == nil {
		p.Add("chat_ids", "required; an empty list removes every source")
	}
	if err := p.Err(); err != nil {
		return ChatResult{}, err
	}
	return a.reconfigure(ctx, chatID,
		func(chat registry.Chat) error {
			var p httpx.Problems
			if chat.Type != registry.ChatForward {
				p.Add("chat_ids", "only a forward chat has sources")
				return p.Err()
			}
			seen := make(map[int64]bool, len(in.ChatIDs))
			for _, id := range in.ChatIDs {
				if seen[id] {
					p.Addf("chat_ids", "chat %d is listed twice", id)
				}
				seen[id] = true
				src, err := a.repo.GetChat(ctx, id)
				switch {
				case errors.Is(err, repo.ErrNotFound) || (err == nil && src.DeletedAt != nil):
					p.Addf("chat_ids", "chat %d is unknown or deleted", id)
				case err != nil:
					return err
				case src.Type != registry.ChatStorage:
					p.Addf("chat_ids", "chat %d is not a storage chat", id)
				}
			}
			return p.Err()
		},
		func() error { return a.repo.SetChatSources(ctx, chatID, in.ChatIDs) })
}

// reconfigure runs one change of the configuration of a chat. Under the writer lock it loads the chat, lets
// prepare validate the request, runs write, derives the health of every affected chat and rebuilds the view.
// Outside the lock it checks the links that the change created.
func (a *Admin) reconfigure(ctx context.Context, chatID int64, prepare func(chat registry.Chat) error, write func() error) (ChatResult, error) {
	pairs, err := a.writeConfig(ctx, chatID, prepare, write)
	if err != nil {
		return ChatResult{}, err
	}
	checked := true
	if len(pairs) > 0 {
		var err error
		if checked, err = a.links.CheckLinks(ctx, pairs); err != nil {
			a.log.Warn("check of new links failed", "chat_id", chatID, "err", err)
			checked = false
		}
	}
	chat, ok := a.reg.Load().Chat(chatID)
	if !ok {
		return ChatResult{}, httpx.NotFound("chat not found")
	}
	return ChatResult{Chat: chat, Checked: checked}, nil
}

// writeConfig is the part of reconfigure that holds the writer lock. It returns the links that did not exist
// before the change.
func (a *Admin) writeConfig(ctx context.Context, chatID int64, prepare func(chat registry.Chat) error, write func() error) ([]driver.Pair, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	chat, err := a.repo.GetChat(ctx, chatID)
	if err != nil {
		return nil, notFound("chat", err)
	}
	if chat.DeletedAt != nil {
		return nil, httpx.NotFound("chat not found")
	}
	if err := prepare(chat); err != nil {
		return nil, err
	}
	before := make(map[driver.Pair]bool)
	for _, l := range a.reg.Load().Links() {
		before[driver.Pair{BotID: l.BotID, ChatID: l.ChatID}] = true
	}
	if err := write(); err != nil {
		return nil, notFound("chat", err)
	}
	changed, err := a.repo.GetChat(ctx, chatID)
	if err != nil {
		return nil, err
	}
	affected := []int64{chatID}
	for _, id := range append(slices.Clone(chat.SourceChatIDs), changed.SourceChatIDs...) {
		if !slices.Contains(affected, id) {
			affected = append(affected, id)
		}
	}
	for _, id := range affected {
		if err := a.deriveChat(ctx, id); err != nil {
			return nil, err
		}
	}
	if err := a.reload(ctx); err != nil {
		return nil, err
	}
	var pairs []driver.Pair
	for _, l := range a.reg.Load().Links() {
		if pr := (driver.Pair{BotID: l.BotID, ChatID: l.ChatID}); !before[pr] {
			pairs = append(pairs, pr)
		}
	}
	a.log.Info("chat configuration changed", "chat_id", chatID, "bots", len(changed.BotIDs), "sources", len(changed.SourceChatIDs), "new_links", len(pairs))
	return pairs, nil
}

// chatsOfBots returns the chats that have a link to one of the bots, in id order.
func (a *Admin) chatsOfBots(botIDs []int64) []int64 {
	var out []int64
	for _, l := range a.reg.Load().Links() {
		if slices.Contains(botIDs, l.BotID) && !slices.Contains(out, l.ChatID) {
			out = append(out, l.ChatID)
		}
	}
	slices.Sort(out)
	return out
}

// CheckChatBot checks the existing link of the pair (bot, chat) at once. It answers 404 when the pair has no
// link. A check that cannot be done leaves the link with its health.
func (a *Admin) CheckChatBot(ctx context.Context, chatID, botID int64) (LinkResult, error) {
	link, ok := a.reg.Load().Link(botID, chatID)
	if !ok {
		return LinkResult{}, httpx.NotFound("link not found")
	}
	checked, err := a.links.CheckLinks(ctx, []driver.Pair{{BotID: botID, ChatID: chatID}})
	if err != nil {
		a.log.Warn("check of a link failed", "bot_id", botID, "chat_id", chatID, "err", err)
		return LinkResult{Link: link}, nil
	}
	if fresh, ok := a.reg.Load().Link(botID, chatID); ok {
		link = fresh
	}
	return LinkResult{Link: link, Checked: checked}, nil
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

// deleteError maps the outcome of a tombstone to an API error.
func deleteError(what string, err error) error {
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return httpx.NotFound(what + " not found")
	case errors.Is(err, repo.ErrConflict):
		return httpx.Conflict(what+" must be disabled or draining before it is deleted", nil)
	}
	return err
}
