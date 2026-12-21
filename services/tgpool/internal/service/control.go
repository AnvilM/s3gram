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

// Control changes the registry on behalf of the owner. Every change is written to
// the database first and then becomes visible by a rebuild of the registry view.
type Control struct {
	*Writer
	checker BotChecker
	links   LinkChecker
	log     *slog.Logger
}

// NewControl creates a Control on the writer of the registry.
func NewControl(w *Writer, checker BotChecker, links LinkChecker, log *slog.Logger) *Control {
	return &Control{Writer: w, checker: checker, links: links, log: log}
}

// LinkResult is the answer to checking a link.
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
}

// PatchBotInput is the body that changes a bot. Absent fields stay as they are; at least one field is required.
type PatchBotInput struct {
	// Label replaces the label.
	Label *string `json:"label"`
	// Token replaces the token; it must belong to the same bot id and is validated with Telegram.
	Token *string `json:"token"`
}

// CreateChatInput is the body that registers a chat.
type CreateChatInput struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Type is inbox or storage; it never changes.
	Type string `json:"type"`
	// Label is an optional free-form name, at most 64 characters.
	Label string `json:"label"`
}

// PatchChatInput is the body that changes a chat.
type PatchChatInput struct {
	// Label replaces the label; it is required.
	Label *string `json:"label"`
}

// Overview returns the registry with its warnings.
func (ctl *Control) Overview(ctx context.Context) (Overview, error) {
	failed, err := ctl.repo.CountFailedDeletes(ctx)
	if err != nil {
		return Overview{}, err
	}
	view := ctl.reg.Load()
	out := Overview{
		Bots:          append([]registry.Bot{}, view.Bots()...),
		Chats:         append([]registry.Chat{}, view.Chats()...),
		Links:         append([]registry.Link{}, view.Links()...),
		Warnings:      append([]string{}, view.Warnings()...),
		FailedDeletes: failed,
	}
	if failed > 0 {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%d accepted deletions were refused by Telegram and will not be retried", failed))
	}
	return out, nil
}

// PoolHealth returns the registered bots, chats and links with their health.
func (ctl *Control) PoolHealth() registry.PoolHealth {
	return ctl.reg.Load().PoolHealth()
}

// Capacity answers how long until an upload through the lists finds a free send slot.
func (ctl *Control) Capacity(to driver.Lists) (time.Duration, error) {
	wait, err := ctl.reg.Capacity(to.BotIDs, to.ChatIDs)
	if errors.Is(err, registry.ErrNoTarget) {
		return 0, httpx.NoTarget(noTargetRetryAfter)
	}
	return wait, err
}

// Bot returns one bot.
func (ctl *Control) Bot(id int64) (registry.Bot, error) {
	b, ok := ctl.reg.Load().Bot(id)
	if !ok {
		return registry.Bot{}, httpx.NotFound("bot not found")
	}
	return b, nil
}

// Chat returns one chat.
func (ctl *Control) Chat(id int64) (registry.Chat, error) {
	c, ok := ctl.reg.Load().Chat(id)
	if !ok {
		return registry.Chat{}, httpx.NotFound("chat not found")
	}
	return c, nil
}

// CreateBot validates the token with Telegram, registers the bot and checks its links to the registered chats.
func (ctl *Control) CreateBot(ctx context.Context, in CreateBotInput) (registry.Bot, error) {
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
	info, err := ctl.checkToken(ctx, in.Token, id)
	if err != nil {
		return registry.Bot{}, err
	}
	sealed, err := ctl.sealer.Seal(id, in.Token)
	if err != nil {
		return registry.Bot{}, fmt.Errorf("seal token of bot %d: %w", id, err)
	}

	if err := ctl.insertBot(ctx, registry.Bot{
		ID:          id,
		Label:       in.Label,
		Username:    info.Username,
		TokenSealed: sealed,
		Health:      registry.HealthOK,
	}); err != nil {
		return registry.Bot{}, err
	}
	ctl.log.Info("bot registered", "bot_id", id, "username", info.Username)
	ctl.checkNewLinks(ctx, func(l registry.Link) bool { return l.BotID == id })
	return ctl.Bot(id)
}

// insertBot is the part of CreateBot that holds the writer lock.
func (ctl *Control) insertBot(ctx context.Context, bot registry.Bot) error {
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	_, err := ctl.repo.InsertBot(ctx, bot)
	if errors.Is(err, repo.ErrExists) {
		return httpx.Conflict("bot is already registered", nil)
	}
	if err != nil {
		return err
	}
	if err := ctl.deriveChats(ctx); err != nil {
		return err
	}
	return ctl.reload(ctx)
}

// UpdateBot changes the label or token of a bot.
func (ctl *Control) UpdateBot(ctx context.Context, id int64, in PatchBotInput) (registry.Bot, error) {
	var p httpx.Problems
	if in.Label == nil && in.Token == nil {
		p.Add("body", "at least one field is required")
	}
	if in.Label != nil {
		*in.Label = strings.TrimSpace(*in.Label)
		registry.ValidateText(&p, "label", *in.Label)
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
		info, err := ctl.checkToken(ctx, *in.Token, id)
		if err != nil {
			return registry.Bot{}, err
		}
		username = info.Username
		if sealed, err = ctl.sealer.Seal(id, *in.Token); err != nil {
			return registry.Bot{}, fmt.Errorf("seal token of bot %d: %w", id, err)
		}
	}

	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	bot, err := ctl.repo.GetBot(ctx, id)
	if err != nil {
		return registry.Bot{}, notFound("bot", err)
	}
	if in.Label != nil {
		bot.Label = *in.Label
	}
	if sealed != nil {
		bot.TokenSealed = sealed
		bot.Username = username
	}
	out, err := ctl.repo.UpdateBot(ctx, bot)
	if err != nil {
		return registry.Bot{}, notFound("bot", err)
	}
	if sealed != nil {
		// Telegram accepted the new token a moment ago, which is what a check of the bot would find.
		if _, err := ctl.repo.SetBotHealth(ctx, id, registry.HealthOK, ""); err != nil {
			return registry.Bot{}, err
		}
	}
	if err := ctl.reload(ctx); err != nil {
		return registry.Bot{}, err
	}
	if sealed != nil {
		out, _ = ctl.reg.Load().Bot(id)
	}
	ctl.log.Info("bot updated", "bot_id", id, "token_replaced", sealed != nil)
	return out, nil
}

// DeleteBot removes a bot and its links.
func (ctl *Control) DeleteBot(ctx context.Context, id int64) error {
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	if err := ctl.repo.DeleteBot(ctx, id); err != nil {
		return notFound("bot", err)
	}
	if err := ctl.deriveChats(ctx); err != nil {
		return err
	}
	if err := ctl.reload(ctx); err != nil {
		return err
	}
	ctl.log.Info("bot deleted", "bot_id", id)
	return nil
}

// CreateChat registers a chat and checks its links to the registered bots.
func (ctl *Control) CreateChat(ctx context.Context, in CreateChatInput) (registry.Chat, error) {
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

	if err := ctl.insertChat(ctx, registry.Chat{
		ID:     in.ID,
		Label:  in.Label,
		Type:   in.Type,
		Health: registry.HealthPending,
	}); err != nil {
		return registry.Chat{}, err
	}
	ctl.log.Info("chat registered", "chat_id", in.ID, "type", in.Type)
	ctl.checkNewLinks(ctx, func(l registry.Link) bool { return l.ChatID == in.ID })
	return ctl.Chat(in.ID)
}

// insertChat is the part of CreateChat that holds the writer lock.
func (ctl *Control) insertChat(ctx context.Context, chat registry.Chat) error {
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	_, err := ctl.repo.InsertChat(ctx, chat)
	if errors.Is(err, repo.ErrExists) {
		return httpx.Conflict("chat is already registered", nil)
	}
	if err != nil {
		return err
	}
	return ctl.reload(ctx)
}

// UpdateChat changes the label of a chat.
func (ctl *Control) UpdateChat(ctx context.Context, id int64, in PatchChatInput) (registry.Chat, error) {
	var p httpx.Problems
	if in.Label == nil {
		p.Add("label", "required")
	} else {
		*in.Label = strings.TrimSpace(*in.Label)
		registry.ValidateText(&p, "label", *in.Label)
	}
	if err := p.Err(); err != nil {
		return registry.Chat{}, err
	}

	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	chat, err := ctl.repo.GetChat(ctx, id)
	if err != nil {
		return registry.Chat{}, notFound("chat", err)
	}
	chat.Label = *in.Label
	out, err := ctl.repo.UpdateChat(ctx, chat)
	if err != nil {
		return registry.Chat{}, notFound("chat", err)
	}
	if err := ctl.reload(ctx); err != nil {
		return registry.Chat{}, err
	}
	ctl.log.Info("chat updated", "chat_id", id)
	return out, nil
}

// DeleteChat removes a chat and its links.
func (ctl *Control) DeleteChat(ctx context.Context, id int64) error {
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	if err := ctl.repo.DeleteChat(ctx, id); err != nil {
		return notFound("chat", err)
	}
	if err := ctl.reload(ctx); err != nil {
		return err
	}
	ctl.log.Info("chat deleted", "chat_id", id)
	return nil
}

// deriveChats writes the health of every chat after the set of bots changed; the caller holds mu and rebuilds
// the view afterwards.
func (ctl *Control) deriveChats(ctx context.Context) error {
	chats, err := ctl.repo.ListChats(ctx)
	if err != nil {
		return err
	}
	for _, c := range chats {
		if err := ctl.deriveChat(ctx, c.ID); err != nil {
			return err
		}
	}
	return nil
}

// checkNewLinks checks the links of a new registration, outside the writer lock. A link that cannot be checked
// stays pending; the registration stands either way.
func (ctl *Control) checkNewLinks(ctx context.Context, isNew func(l registry.Link) bool) {
	var pairs []driver.Pair
	for _, l := range ctl.reg.Load().Links() {
		if isNew(l) {
			pairs = append(pairs, driver.Pair{BotID: l.BotID, ChatID: l.ChatID})
		}
	}
	if len(pairs) == 0 {
		return
	}
	if _, err := ctl.links.CheckLinks(ctx, pairs); err != nil {
		ctl.log.Warn("check of new links failed", "links", len(pairs), "err", err)
	}
}

// CheckLink checks the link of the pair (bot, chat) at once. It answers 404 when the pair has no
// link. A check that cannot be done leaves the link with its health.
func (ctl *Control) CheckLink(ctx context.Context, chatID, botID int64) (LinkResult, error) {
	link, ok := ctl.reg.Load().Link(botID, chatID)
	if !ok {
		return LinkResult{}, httpx.NotFound("link not found")
	}
	checked, err := ctl.links.CheckLinks(ctx, []driver.Pair{{BotID: botID, ChatID: chatID}})
	if err != nil {
		ctl.log.Warn("check of a link failed", "bot_id", botID, "chat_id", chatID, "err", err)
		return LinkResult{Link: link}, nil
	}
	if fresh, ok := ctl.reg.Load().Link(botID, chatID); ok {
		link = fresh
	}
	return LinkResult{Link: link, Checked: checked}, nil
}

// checkToken asks Telegram who owns token and requires that it is the bot with the given id.
func (ctl *Control) checkToken(ctx context.Context, token string, id int64) (driver.BotInfo, error) {
	info, err := ctl.checker.GetMe(ctx, token)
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
