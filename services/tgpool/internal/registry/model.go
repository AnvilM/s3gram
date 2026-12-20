// Package registry holds the bots, chats and links that tgpool sends through:
// their model, the immutable view that selection reads, and the selection of a target.
package registry

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"project/tgpool/internal/platform/httpx"
)

// maxTextLen bounds the label and the domain of an entity, in characters.
const maxTextLen = 64

var roleRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// RoleControl is the reserved role of the chats that hold recovery snapshots.
const RoleControl = "control"

// Duty is what a bot may do in a chat through a link. The purpose of a send is one of the duties.
type Duty string

const (
	// DutyIngest lets the bot upload new files that come from the host into the chat.
	DutyIngest Duty = "ingest"
	// DutyReplicate lets the bot upload or forward extra copies into the chat.
	DutyReplicate Duty = "replicate"
	// DutyControl lets the bot store, pin and read recovery snapshots in the chat.
	DutyControl Duty = "control"
)

// dutyOrder is the canonical order of the duties of a link.
var dutyOrder = []Duty{DutyIngest, DutyReplicate, DutyControl}

// Administrative states, set only by the owner.
const (
	// StateActive is the normal state: new sends are allowed.
	StateActive = "active"
	// StateDisabled pauses new sends; stored files stay readable and keep counting as copies.
	StateDisabled = "disabled"
	// StateDraining evacuates the entity: no new sends, files stay readable, copies stop counting.
	StateDraining = "draining"
)

// Health values, set only by tgpool from Telegram answers and probes.
const (
	// HealthPending means the entity was not probed yet.
	HealthPending = "pending"
	// HealthOK means the last probe or call succeeded.
	HealthOK = "ok"
	// HealthDead means a permanent Telegram answer was seen and no probe has succeeded since.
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
	// Domain names the failure domain of the bot, typically the Telegram account that owns it; empty means unknown.
	Domain string `json:"domain"`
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

// Chat is a Telegram channel or group of the registry. Its role never changes.
type Chat struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Label is a free-form name for the owner, at most 64 characters.
	Label string `json:"label"`
	// Domain names the failure domain of the chat, typically the Telegram account that owns it; empty means unknown.
	Domain string `json:"domain"`
	// Role names the pool the chat belongs to; RoleControl is reserved for recovery snapshots.
	Role string `json:"role"`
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

// Link is the right of one bot to act in one chat, with duties.
type Link struct {
	// BotID is the bot of the link.
	BotID int64 `json:"bot_id"`
	// ChatID is the chat of the link.
	ChatID int64 `json:"chat_id"`
	// Duties are what the bot may do in the chat, in canonical order.
	Duties []Duty `json:"duties"`
	// AdminState is active or disabled.
	AdminState string `json:"admin_state"`
	// Health is pending, ok or dead.
	Health string `json:"health"`
	// HealthReason says why the link is dead; empty otherwise.
	HealthReason string `json:"health_reason"`
	// CanPost is the right to post, as last observed by a probe.
	CanPost bool `json:"can_post"`
	// CanDelete is the right to delete messages, as last observed by a probe.
	CanDelete bool `json:"can_delete"`
	// CanPin is the right to pin messages, as last observed by a probe.
	CanPin bool `json:"can_pin"`
	// CheckedAt is when the rights were last observed; nil when never.
	CheckedAt *time.Time `json:"checked_at"`
}

// HasDuty reports whether the link carries the duty.
func (l Link) HasDuty(d Duty) bool { return slices.Contains(l.Duties, d) }

// ValidRole reports whether role is a valid chat role.
func ValidRole(role string) bool { return roleRE.MatchString(role) }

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

// ValidateText adds a problem when a label or a domain is longer than 64 characters or holds a control character.
func ValidateText(p *httpx.Problems, field, value string) {
	if utf8.RuneCountInString(value) > maxTextLen {
		p.Addf(field, "must be at most %d characters", maxTextLen)
	}
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		p.Add(field, "must not contain control characters")
	}
}

// ValidateRole adds a problem unless role is a valid chat role.
func ValidateRole(p *httpx.Problems, field, role string) {
	if !ValidRole(role) {
		p.Add(field, "must start with a lower-case letter and hold at most 32 lower-case letters, digits and underscores")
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

// ValidateLinkState adds a problem unless state is a state of a link.
func ValidateLinkState(p *httpx.Problems, field, state string) {
	switch state {
	case StateActive, StateDisabled:
	default:
		p.Add(field, "must be active or disabled")
	}
}

// ValidateDuties adds a problem unless duties are valid for a link to a chat of the given role: a chat
// of the role control accepts exactly the duty control, any other chat a non-empty subset of ingest and replicate.
func ValidateDuties(p *httpx.Problems, field, role string, duties []Duty) {
	if len(duties) == 0 {
		p.Add(field, "must not be empty")
		return
	}
	allowed := []Duty{DutyIngest, DutyReplicate}
	if role == RoleControl {
		allowed = []Duty{DutyControl}
	}
	seen := make(map[Duty]bool, len(duties))
	for _, d := range duties {
		switch {
		case !slices.Contains(allowed, d):
			p.Addf(field, "duty %q is not allowed for a chat of role %q", string(d), role)
		case seen[d]:
			p.Addf(field, "duty %q is listed twice", string(d))
		}
		seen[d] = true
	}
	if role == RoleControl && len(duties) != 1 {
		p.Add(field, "a control chat accepts exactly the duty control")
	}
}

// SortDuties returns the duties in canonical order.
func SortDuties(duties []Duty) []Duty {
	out := slices.Clone(duties)
	slices.SortFunc(out, func(a, b Duty) int {
		return slices.Index(dutyOrder, a) - slices.Index(dutyOrder, b)
	})
	return out
}
