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
	// TokenSealed is the token sealed with the master key. It is never shown.
	TokenSealed []byte `json:"-"`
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
	// Registration differs for every registration of the same id.
	Registration int64 `json:"registration"`
}

// Chat types. The type of a chat never changes.
const (
	// ChatInbox is a chat that receives uploads; nothing is forwarded into it.
	ChatInbox = "inbox"
	// ChatStorage is a chat that receives forwarded copies; nothing is uploaded into it.
	ChatStorage = "storage"
)

// Chat is a Telegram channel or group of the registry. Its type never changes.
type Chat struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Label is a free-form name for the owner, at most 64 characters.
	Label string `json:"label"`
	// Type is inbox or storage.
	Type string `json:"type"`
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
	// Registration differs for every registration of the same id.
	Registration int64 `json:"registration"`
}

// Link is the observed state of one (bot, chat) pair. Every registered bot has a link to every registered chat.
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

// ValidateChatType adds a problem unless chatType is a chat type: inbox or storage.
func ValidateChatType(p *httpx.Problems, field, chatType string) {
	switch chatType {
	case ChatInbox, ChatStorage:
	default:
		p.Add(field, "must be inbox or storage")
	}
}
