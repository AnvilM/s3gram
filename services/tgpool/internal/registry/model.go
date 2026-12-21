// Package registry holds the bots, chats and links that tgpool sends through:
// their model, the immutable view that selection reads, and the selection of a target.
package registry

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"project/tgpool/internal/platform/httpx"
)

// maxTextLen bounds the label of an entity, in characters.
const maxTextLen = 64

// Administrative states, set only by the owner.
const (
	// StateActive is the normal state: new sends are allowed.
	StateActive = "active"
	// StateDisabled pauses new sends; stored files stay readable and keep counting as copies.
	StateDisabled = "disabled"
	// StateDraining evacuates the entity: no new sends, files stay readable, copies stop counting.
	StateDraining = "draining"
)

// Health values, set only by tgpool from Telegram answers and link checks.
const (
	// HealthPending means the entity was not checked yet.
	HealthPending = "pending"
	// HealthOK means the last check succeeded.
	HealthOK = "ok"
	// HealthDead means a permanent Telegram answer was seen and no check has succeeded since.
	HealthDead = "dead"
)

// Reasons that a dead entity carries in HealthReason.
const (
	// ReasonUnauthorized is the reason of a bot whose token Telegram refuses.
	ReasonUnauthorized = "unauthorized"
	// ReasonForbidden is the reason of a link whose bot may not act in the chat.
	ReasonForbidden = "forbidden"
	// ReasonChatNotFound is the reason of a link for which Telegram does not know the chat.
	ReasonChatNotFound = "chat_not_found"
	// ReasonNoPostRight is the reason of a link whose bot is an administrator without the right to post.
	ReasonNoPostRight = "no_post_right"
)

// Bot is a Telegram bot of the registry. Its identity is the numeric id of its token.
type Bot struct {
	// ID is the bot id: the digits before the first colon of the token.
	ID int64 `json:"id"`
	// Label is a free-form name for the owner, at most 64 characters.
	Label string `json:"label"`
	// Username is the name Telegram reported for the bot; empty until the first successful getMe.
	Username string `json:"username"`
	// TokenSealed is the token sealed with the master key; nil for a deleted bot. It is never shown.
	TokenSealed []byte `json:"-"`
	// AdminState is active, disabled or draining.
	AdminState string `json:"admin_state"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
	// HealthReason says why the bot is dead; empty otherwise.
	HealthReason string `json:"health_reason"`
	// HealthSince is when Health last changed.
	HealthSince time.Time `json:"health_since"`
	// CreatedAt is when the bot was registered.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when the row last changed.
	UpdatedAt time.Time `json:"updated_at"`
	// DeletedAt is set when the bot was tombstoned; the row stays and the token is wiped.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// Chat types. The type of a chat never changes.
const (
	// ChatStorage is a chat that bots upload new files into.
	ChatStorage = "storage"
	// ChatForward is a chat that receives forwarded copies of the files of its source chats.
	ChatForward = "forward"
)

// Chat is a Telegram channel or group of the registry. Its type never changes.
type Chat struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Label is a free-form name for the owner, at most 64 characters.
	Label string `json:"label"`
	// Type is storage or forward.
	Type string `json:"type"`
	// BotIDs are the bots attached to the chat, in id order; never nil.
	BotIDs []int64 `json:"bot_ids"`
	// SourceChatIDs are the storage chats whose files the chat holds copies of, in id order; never nil.
	// Only a forward chat has sources.
	SourceChatIDs []int64 `json:"source_chat_ids"`
	// AdminState is active, disabled or draining.
	AdminState string `json:"admin_state"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
	// HealthReason says why the chat is dead; empty otherwise.
	HealthReason string `json:"health_reason"`
	// HealthSince is when Health last changed.
	HealthSince time.Time `json:"health_since"`
	// CreatedAt is when the chat was registered.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when the row last changed.
	UpdatedAt time.Time `json:"updated_at"`
	// DeletedAt is set when the chat was tombstoned; the row stays.
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// ChatBot attaches a bot to a chat.
type ChatBot struct {
	// ChatID is the chat the bot is attached to.
	ChatID int64
	// BotID is the attached bot.
	BotID int64
}

// ChatSource makes a storage chat a source of a forward chat.
type ChatSource struct {
	// ChatID is the forward chat.
	ChatID int64
	// SourceChatID is the storage chat whose files the forward chat holds copies of.
	SourceChatID int64
}

// Link is the observed state of one (bot, chat) pair: the bot is attached to the chat, or it is attached to a
// forward chat that has the chat as a source.
type Link struct {
	// BotID is the bot of the link.
	BotID int64 `json:"bot_id"`
	// ChatID is the chat of the link.
	ChatID int64 `json:"chat_id"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
	// HealthReason says why the link is dead; empty otherwise.
	HealthReason string `json:"health_reason"`
	// CanPost is the right to post, as last observed by a check.
	CanPost bool `json:"can_post"`
	// CanDelete is the right to delete messages, as last observed by a check.
	CanDelete bool `json:"can_delete"`
	// CheckedAt is when the rights were last observed; nil when never.
	CheckedAt *time.Time `json:"checked_at"`
}

// BotID returns the bot id of a token: the digits before the first colon. The secret after the colon must not be empty.
func BotID(token string) (int64, bool) {
	head, secret, ok := strings.Cut(token, ":")
	if !ok || head == "" || secret == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(head, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// ValidateText adds a problem when a label is longer than 64 characters or holds a control character.
func ValidateText(p *httpx.Problems, field, value string) {
	if utf8.RuneCountInString(value) > maxTextLen {
		p.Addf(field, "must be at most %d characters", maxTextLen)
	}
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		p.Add(field, "must not contain control characters")
	}
}

// ValidateChatType adds a problem unless chatType is a chat type: storage or forward.
func ValidateChatType(p *httpx.Problems, field, chatType string) {
	switch chatType {
	case ChatStorage, ChatForward:
	default:
		p.Add(field, "must be storage or forward")
	}
}

// ValidateEntityState adds a problem unless state is a state of a bot or a chat.
func ValidateEntityState(p *httpx.Problems, field, state string) {
	switch state {
	case StateActive, StateDisabled, StateDraining:
	default:
		p.Add(field, "must be active, disabled or draining")
	}
}
