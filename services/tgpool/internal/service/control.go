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

// LinkChecker checks links at once.
type LinkChecker interface {
	// Check asks Telegram about the links of the pairs and their bots and stores what it learns. checked is
	// false when a link got no answer.
	Check(ctx context.Context, pairs []driver.Pair) (checked bool)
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

// CheckInput is the body of a forced check. An absent or empty list does not filter.
type CheckInput struct {
	// BotIDs limit the check to the links of these bots.
	BotIDs []int64 `json:"bot_ids"`
	// ChatIDs limit the check to the links of these chats.
	ChatIDs []int64 `json:"chat_ids"`
}

// CheckResult is the answer of a forced check.
type CheckResult struct {
	// Checked is false when some link got no answer; its health is then unchanged.
	Checked bool `json:"checked"`
	// Links are the selected links after the check.
	Links []registry.Link `json:"links"`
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
	ctl.checkLinks(ctx, func(l registry.Link) bool { return l.BotID == id })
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

// UpdateBot changes the label or token of a bot and checks its links.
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

	if err := ctl.writeBot(ctx, id, in.Label, sealed, username); err != nil {
		return registry.Bot{}, err
	}
	ctl.log.Info("bot updated", "bot_id", id, "token_replaced", sealed != nil)
	ctl.checkLinks(ctx, func(l registry.Link) bool { return l.BotID == id })
	return ctl.Bot(id)
}

// writeBot is the part of UpdateBot that holds the writer lock. A nil label or sealed token stays as it is.
func (ctl *Control) writeBot(ctx context.Context, id int64, label *string, sealed []byte, username string) error {
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	bot, err := ctl.repo.GetBot(ctx, id)
	if err != nil {
		return notFound("bot", err)
	}
	if label != nil {
		bot.Label = *label
	}
	if sealed != nil {
		bot.TokenSealed = sealed
		bot.Username = username
	}
	if _, err := ctl.repo.UpdateBot(ctx, bot); err != nil {
		return notFound("bot", err)
	}
	if sealed != nil {
		// Telegram accepted the new token a moment ago, which is what a check of the bot would find.
		if _, err := ctl.repo.SetBotHealth(ctx, id, registry.HealthOK, ""); err != nil {
			return err
		}
	}
	return ctl.reload(ctx)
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
	ctl.checkLinks(ctx, func(l registry.Link) bool { return l.ChatID == in.ID })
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

// UpdateChat changes the label of a chat and checks its links.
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

	if err := ctl.writeChat(ctx, id, *in.Label); err != nil {
		return registry.Chat{}, err
	}
	ctl.log.Info("chat updated", "chat_id", id)
	ctl.checkLinks(ctx, func(l registry.Link) bool { return l.ChatID == id })
	return ctl.Chat(id)
}

// writeChat is the part of UpdateChat that holds the writer lock.
func (ctl *Control) writeChat(ctx context.Context, id int64, label string) error {
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	chat, err := ctl.repo.GetChat(ctx, id)
	if err != nil {
		return notFound("chat", err)
	}
	chat.Label = label
	if _, err := ctl.repo.UpdateChat(ctx, chat); err != nil {
		return notFound("chat", err)
	}
	return ctl.reload(ctx)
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

// checkLinks checks the links that match, outside the writer lock, after a registration or a change. A link that
// cannot be checked keeps its health; the change stands either way.
func (ctl *Control) checkLinks(ctx context.Context, match func(l registry.Link) bool) {
	if pairs := ctl.pairs(match); len(pairs) > 0 {
		ctl.links.Check(ctx, pairs)
	}
}

// pairs returns the pairs of the links that match.
func (ctl *Control) pairs(match func(l registry.Link) bool) []driver.Pair {
	var out []driver.Pair
	for _, l := range ctl.reg.Load().Links() {
		if match(l) {
			out = append(out, driver.Pair{BotID: l.BotID, ChatID: l.ChatID})
		}
	}
	return out
}

// Check checks the selected links at once. An id that is not registered is refused and nothing is checked.
func (ctl *Control) Check(ctx context.Context, in CheckInput) (CheckResult, error) {
	view := ctl.reg.Load()
	var p httpx.Problems
	for _, id := range in.BotIDs {
		if _, ok := view.Bot(id); !ok {
			p.Addf("bot_ids", "bot %d is not registered", id)
		}
	}
	for _, id := range in.ChatIDs {
		if _, ok := view.Chat(id); !ok {
			p.Addf("chat_ids", "chat %d is not registered", id)
		}
	}
	if err := p.Err(); err != nil {
		return CheckResult{}, err
	}
	match := func(l registry.Link) bool {
		return (len(in.BotIDs) == 0 || slices.Contains(in.BotIDs, l.BotID)) &&
			(len(in.ChatIDs) == 0 || slices.Contains(in.ChatIDs, l.ChatID))
	}
	out := CheckResult{Checked: ctl.links.Check(ctx, ctl.pairs(match)), Links: []registry.Link{}}
	for _, l := range ctl.reg.Load().Links() {
		if match(l) {
			out.Links = append(out.Links, l)
		}
	}
	return out, nil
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
