package registry

import (
	"time"

	"project/tgpool/internal/platform/httpx"
)

// FormatVersion is the version of the registry document that Export writes and Validate accepts.
const FormatVersion = 1

// Document is the registry as it travels in a recovery snapshot: every bot, chat and link, tombstones
// included. It carries no health and no observed rights, because those are learned again by a probe.
type Document struct {
	// FormatVersion is the version of the document format.
	FormatVersion int `json:"format_version"`
	// Bots are all bots, tombstones included.
	Bots []DocumentBot `json:"bots"`
	// Chats are all chats, tombstones included.
	Chats []DocumentChat `json:"chats"`
	// Links are all links.
	Links []DocumentLink `json:"links"`
}

// DocumentBot is a bot in a registry document.
type DocumentBot struct {
	// ID is the bot id.
	ID int64 `json:"id"`
	// Label is the free-form name of the bot.
	Label string `json:"label"`
	// Domain is the failure domain of the bot.
	Domain string `json:"domain"`
	// Username is the name Telegram reported for the bot, as last known.
	Username string `json:"username"`
	// TokenSealed is the token exactly as it is stored: sealed with the master key. It is nil for a tombstone
	// and never a plain token.
	TokenSealed []byte `json:"token_sealed"`
	// AdminState is active, disabled or draining.
	AdminState string `json:"admin_state"`
	// DeletedAt is set for a tombstone.
	DeletedAt *time.Time `json:"deleted_at"`
}

// DocumentChat is a chat in a registry document.
type DocumentChat struct {
	// ID is the Telegram chat id.
	ID int64 `json:"id"`
	// Label is the free-form name of the chat.
	Label string `json:"label"`
	// Domain is the failure domain of the chat.
	Domain string `json:"domain"`
	// Role is the pool of the chat.
	Role string `json:"role"`
	// AdminState is active, disabled or draining.
	AdminState string `json:"admin_state"`
	// DeletedAt is set for a tombstone.
	DeletedAt *time.Time `json:"deleted_at"`
}

// DocumentLink is a link in a registry document.
type DocumentLink struct {
	// BotID is the bot of the link.
	BotID int64 `json:"bot_id"`
	// ChatID is the chat of the link.
	ChatID int64 `json:"chat_id"`
	// Duties are what the bot may do in the chat.
	Duties []Duty `json:"duties"`
	// AdminState is active or disabled.
	AdminState string `json:"admin_state"`
}

// Export writes the registry of a snapshot as a document. No token is opened: the sealed bytes of every bot
// are copied as they are stored.
func Export(s *Snapshot) Document {
	doc := Document{
		FormatVersion: FormatVersion,
		Bots:          make([]DocumentBot, 0, len(s.botList)),
		Chats:         make([]DocumentChat, 0, len(s.chatList)),
		Links:         make([]DocumentLink, 0, len(s.linkList)),
	}
	for _, b := range s.botList {
		// INV TGP-15: the document carries a token only as the sealed bytes that are stored.
		doc.Bots = append(doc.Bots, DocumentBot{
			ID: b.ID, Label: b.Label, Domain: b.Domain, Username: b.Username,
			TokenSealed: b.TokenSealed, AdminState: b.AdminState, DeletedAt: b.DeletedAt,
		})
	}
	for _, c := range s.chatList {
		doc.Chats = append(doc.Chats, DocumentChat{
			ID: c.ID, Label: c.Label, Domain: c.Domain, Role: c.Role, AdminState: c.AdminState, DeletedAt: c.DeletedAt,
		})
	}
	for _, l := range s.linkList {
		doc.Links = append(doc.Links, DocumentLink{BotID: l.BotID, ChatID: l.ChatID, Duties: l.Duties, AdminState: l.AdminState})
	}
	return doc
}

// Validate checks the shape of a document: the format version, ids, texts, states, roles, duties, the
// tokens of live bots and the references of links. It does not open any token.
func (d Document) Validate() httpx.Problems {
	var p httpx.Problems
	if d.FormatVersion != FormatVersion {
		p.Addf("format_version", "must be %d", FormatVersion)
	}
	bots := make(map[int64]bool, len(d.Bots))
	for i, b := range d.Bots {
		if b.ID <= 0 {
			p.Addf("bots", "entry %d: id must be positive", i)
		}
		if bots[b.ID] {
			p.Addf("bots", "entry %d: bot %d is listed twice", i, b.ID)
		}
		bots[b.ID] = true
		ValidateText(&p, "bots.label", b.Label)
		ValidateText(&p, "bots.domain", b.Domain)
		ValidateEntityState(&p, "bots.admin_state", b.AdminState)
		if (b.DeletedAt == nil) == (len(b.TokenSealed) == 0) {
			p.Addf("bots", "entry %d: a bot has a sealed token exactly when it is not deleted", i)
		}
	}
	roles := make(map[int64]string, len(d.Chats))
	chats := make(map[int64]bool, len(d.Chats))
	for i, c := range d.Chats {
		if c.ID == 0 {
			p.Addf("chats", "entry %d: id must not be zero", i)
		}
		if chats[c.ID] {
			p.Addf("chats", "entry %d: chat %d is listed twice", i, c.ID)
		}
		chats[c.ID] = true
		roles[c.ID] = c.Role
		ValidateRole(&p, "chats.role", c.Role)
		ValidateText(&p, "chats.label", c.Label)
		ValidateText(&p, "chats.domain", c.Domain)
		ValidateEntityState(&p, "chats.admin_state", c.AdminState)
	}
	pairs := make(map[[2]int64]bool, len(d.Links))
	for i, l := range d.Links {
		if !bots[l.BotID] || !chats[l.ChatID] {
			p.Addf("links", "entry %d: bot %d and chat %d must be listed in the document", i, l.BotID, l.ChatID)
			continue
		}
		key := [2]int64{l.BotID, l.ChatID}
		if pairs[key] {
			p.Addf("links", "entry %d: link %d:%d is listed twice", i, l.BotID, l.ChatID)
		}
		pairs[key] = true
		ValidateDuties(&p, "links.duties", roles[l.ChatID], l.Duties)
		ValidateLinkState(&p, "links.admin_state", l.AdminState)
	}
	return p
}
