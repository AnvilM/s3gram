package registry

import (
	"cmp"

	"project/tgpool/internal/driver"
)

// DeriveChatHealth returns the health of a chat and its reason from its links.
// The chat is dead when it has links and every one of them is dead because
// Telegram does not know the chat. It is ok when some link is ok. Otherwise it is pending.
func DeriveChatHealth(links []Link) (health, reason string) {
	if len(links) == 0 {
		return HealthPending, ""
	}
	gone := true
	for _, l := range links {
		if l.Health == HealthOK {
			return HealthOK, ""
		}
		if l.Health != HealthDead || l.HealthReason != ReasonChatNotFound {
			gone = false
		}
	}
	if gone {
		return HealthDead, ReasonChatNotFound
	}
	return HealthPending, ""
}

// BotObservation is what a check learned about a bot.
type BotObservation struct {
	// BotID is the bot that was checked.
	BotID int64
	// Health is ok when Telegram accepted the token and dead when it refused it.
	Health string
	// Reason says why the bot is dead; empty otherwise.
	Reason string
	// Username is the name Telegram reported; empty when the check did not get one.
	Username string
}

// LinkObservation is what a check learned about a link.
type LinkObservation struct {
	// BotID is the bot of the link.
	BotID int64
	// ChatID is the chat of the link.
	ChatID int64
	// Health is ok when the bot may post in the chat and dead otherwise.
	Health string
	// Reason says why the link is dead; empty otherwise.
	Reason string
	// CanPost is the observed right to post.
	CanPost bool
	// CanDelete is the observed right to delete messages.
	CanDelete bool
}

// Observation is the outcome of one check. A call that failed for a
// transient reason has no entry: it proves nothing.
type Observation struct {
	// Bots are the bots whose token Telegram accepted or refused.
	Bots []BotObservation
	// Links are the links for which Telegram answered.
	Links []LinkObservation
}

// ObserveMember judges the membership of a bot in a chat: an administrator or the creator that may post is
// healthy, an administrator that may not post and any other status make the link dead.
func ObserveMember(pr driver.Pair, m driver.Member) LinkObservation {
	o := LinkObservation{BotID: pr.BotID, ChatID: pr.ChatID, CanPost: m.CanPost, CanDelete: m.CanDelete}
	switch {
	case m.Status != "creator" && m.Status != "administrator":
		o.Health, o.Reason = HealthDead, cmp.Or(m.Status, "unknown_status")
		o.CanPost, o.CanDelete = false, false
	case !m.CanPost:
		o.Health, o.Reason = HealthDead, ReasonNoPostRight
	default:
		o.Health = HealthOK
	}
	return o
}
