package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"project/tgpool/internal/registry"
)

const (
	botColumns  = `id, label, domain, username, token_sealed, admin_state, health, health_reason, health_since, created_at, updated_at, deleted_at`
	chatColumns = `id, label, domain, role, admin_state, health, health_reason, health_since, created_at, updated_at, deleted_at`
	linkColumns = `bot_id, chat_id, duties, admin_state, health, health_reason, can_post, can_delete, checked_at`
)

// scanner is a pgx.Row or a pgx.Rows positioned on a row.
type scanner interface {
	Scan(dest ...any) error
}

func scanBot(s scanner) (registry.Bot, error) {
	var b registry.Bot
	err := s.Scan(&b.ID, &b.Label, &b.Domain, &b.Username, &b.TokenSealed, &b.AdminState, &b.Health,
		&b.HealthReason, &b.HealthSince, &b.CreatedAt, &b.UpdatedAt, &b.DeletedAt)
	return b, err
}

func scanChat(s scanner) (registry.Chat, error) {
	var c registry.Chat
	err := s.Scan(&c.ID, &c.Label, &c.Domain, &c.Role, &c.AdminState, &c.Health,
		&c.HealthReason, &c.HealthSince, &c.CreatedAt, &c.UpdatedAt, &c.DeletedAt)
	return c, err
}

func scanLink(s scanner) (registry.Link, error) {
	var l registry.Link
	var duties []string
	err := s.Scan(&l.BotID, &l.ChatID, &duties, &l.AdminState, &l.Health, &l.HealthReason,
		&l.CanPost, &l.CanDelete, &l.CheckedAt)
	if err != nil {
		return l, err
	}
	l.Duties = make([]registry.Duty, len(duties))
	for i, d := range duties {
		l.Duties[i] = registry.Duty(d)
	}
	return l, nil
}

func dutyStrings(duties []registry.Duty) []string {
	out := make([]string, len(duties))
	for i, d := range duties {
		out[i] = string(d)
	}
	return out
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ListBots returns every bot, tombstones included.
func (q *Queries) ListBots(ctx context.Context) ([]registry.Bot, error) {
	rows, err := q.db.Query(ctx, `SELECT `+botColumns+` FROM bots ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list bots: %w", err)
	}
	defer rows.Close()
	var out []registry.Bot
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, fmt.Errorf("scan bot: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list bots: %w", err)
	}
	return out, nil
}

// ListChats returns every chat, tombstones included.
func (q *Queries) ListChats(ctx context.Context) ([]registry.Chat, error) {
	rows, err := q.db.Query(ctx, `SELECT `+chatColumns+` FROM chats ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	defer rows.Close()
	var out []registry.Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	return out, nil
}

// ListLinks returns every link.
func (q *Queries) ListLinks(ctx context.Context) ([]registry.Link, error) {
	rows, err := q.db.Query(ctx, `SELECT `+linkColumns+` FROM links ORDER BY bot_id, chat_id`)
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	defer rows.Close()
	var out []registry.Link
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("scan link: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	return out, nil
}

// GetBot returns a bot, a tombstone included. It answers ErrNotFound for an id that was never registered.
func (q *Queries) GetBot(ctx context.Context, id int64) (registry.Bot, error) {
	b, err := scanBot(q.db.QueryRow(ctx, `SELECT `+botColumns+` FROM bots WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.Bot{}, ErrNotFound
	}
	if err != nil {
		return registry.Bot{}, fmt.Errorf("get bot %d: %w", id, err)
	}
	return b, nil
}

// GetChat returns a chat, a tombstone included. It answers ErrNotFound for an id that was never registered.
func (q *Queries) GetChat(ctx context.Context, id int64) (registry.Chat, error) {
	c, err := scanChat(q.db.QueryRow(ctx, `SELECT `+chatColumns+` FROM chats WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.Chat{}, ErrNotFound
	}
	if err != nil {
		return registry.Chat{}, fmt.Errorf("get chat %d: %w", id, err)
	}
	return c, nil
}

// GetLink returns the link of a pair.
func (q *Queries) GetLink(ctx context.Context, botID, chatID int64) (registry.Link, error) {
	l, err := scanLink(q.db.QueryRow(ctx, `SELECT `+linkColumns+` FROM links WHERE bot_id = $1 AND chat_id = $2`, botID, chatID))
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.Link{}, ErrNotFound
	}
	if err != nil {
		return registry.Link{}, fmt.Errorf("get link %d:%d: %w", botID, chatID, err)
	}
	return l, nil
}

// InsertBot adds a bot with the id, label, domain, username, sealed token, state and health of b and returns the stored row.
// It answers ErrExists when the id is taken, a tombstone included.
func (q *Queries) InsertBot(ctx context.Context, b registry.Bot) (registry.Bot, error) {
	var out registry.Bot
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanBot(q.db.QueryRow(ctx, `
INSERT INTO bots (id, label, domain, username, token_sealed, admin_state, health, health_reason)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING `+botColumns,
			b.ID, b.Label, b.Domain, b.Username, b.TokenSealed, b.AdminState, b.Health, b.HealthReason))
		if isUniqueViolation(err) {
			return false, ErrExists
		}
		if err != nil {
			return false, fmt.Errorf("insert bot %d: %w", b.ID, err)
		}
		return true, nil
	})
	return out, err
}

// UpdateBot writes the label, domain, username, sealed token and state of a bot that is not deleted and returns
// the stored row. Health is not touched. It answers ErrNotFound for a missing or deleted bot.
func (q *Queries) UpdateBot(ctx context.Context, b registry.Bot) (registry.Bot, error) {
	var out registry.Bot
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanBot(q.db.QueryRow(ctx, `
UPDATE bots
SET label = $2, domain = $3, username = $4, token_sealed = $5, admin_state = $6, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+botColumns,
			b.ID, b.Label, b.Domain, b.Username, b.TokenSealed, b.AdminState))
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		if err != nil {
			return false, fmt.Errorf("update bot %d: %w", b.ID, err)
		}
		return true, nil
	})
	return out, err
}

// InsertChat adds a chat with the id, label, domain, role, state and health of c and returns the stored row.
// It answers ErrExists when the id is taken, a tombstone included.
func (q *Queries) InsertChat(ctx context.Context, c registry.Chat) (registry.Chat, error) {
	var out registry.Chat
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanChat(q.db.QueryRow(ctx, `
INSERT INTO chats (id, label, domain, role, admin_state, health, health_reason)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+chatColumns,
			c.ID, c.Label, c.Domain, c.Role, c.AdminState, c.Health, c.HealthReason))
		if isUniqueViolation(err) {
			return false, ErrExists
		}
		if err != nil {
			return false, fmt.Errorf("insert chat %d: %w", c.ID, err)
		}
		return true, nil
	})
	return out, err
}

// UpdateChat writes the label, domain and state of a chat that is not deleted and returns the stored row.
// The role and the health are not touched. It answers ErrNotFound for a missing or deleted chat.
func (q *Queries) UpdateChat(ctx context.Context, c registry.Chat) (registry.Chat, error) {
	var out registry.Chat
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanChat(q.db.QueryRow(ctx, `
UPDATE chats
SET label = $2, domain = $3, admin_state = $4, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+chatColumns,
			c.ID, c.Label, c.Domain, c.AdminState))
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		if err != nil {
			return false, fmt.Errorf("update chat %d: %w", c.ID, err)
		}
		return true, nil
	})
	return out, err
}

// UpsertLink creates the link of a pair with the duties, state and health of l, or, when the pair has one, changes
// its duties and state and keeps its health and rights. It returns the stored row.
func (q *Queries) UpsertLink(ctx context.Context, l registry.Link) (registry.Link, error) {
	var out registry.Link
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanLink(q.db.QueryRow(ctx, `
INSERT INTO links (bot_id, chat_id, duties, admin_state, health, health_reason)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (bot_id, chat_id) DO UPDATE
SET duties = EXCLUDED.duties, admin_state = EXCLUDED.admin_state, updated_at = now()
RETURNING `+linkColumns,
			l.BotID, l.ChatID, dutyStrings(l.Duties), l.AdminState, l.Health, l.HealthReason))
		if err != nil {
			return false, fmt.Errorf("upsert link %d:%d: %w", l.BotID, l.ChatID, err)
		}
		return true, nil
	})
	return out, err
}

// DeleteLink removes the link of a pair. It answers ErrNotFound when the pair has none.
func (q *Queries) DeleteLink(ctx context.Context, botID, chatID int64) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		tag, err := q.db.Exec(ctx, `DELETE FROM links WHERE bot_id = $1 AND chat_id = $2`, botID, chatID)
		if err != nil {
			return false, fmt.Errorf("delete link %d:%d: %w", botID, chatID, err)
		}
		if tag.RowsAffected() == 0 {
			return false, ErrNotFound
		}
		return true, nil
	})
}

// ListChatLinks returns the links of one chat.
func (q *Queries) ListChatLinks(ctx context.Context, chatID int64) ([]registry.Link, error) {
	rows, err := q.db.Query(ctx, `SELECT `+linkColumns+` FROM links WHERE chat_id = $1 ORDER BY bot_id`, chatID)
	if err != nil {
		return nil, fmt.Errorf("list links of chat %d: %w", chatID, err)
	}
	defer rows.Close()
	var out []registry.Link
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("scan link: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list links of chat %d: %w", chatID, err)
	}
	return out, nil
}

// SetBotHealth writes the health and its reason of a bot that is not deleted and reports whether anything
// changed. The time of the change moves only when the health value changes. A missing or deleted bot changes nothing.
func (q *Queries) SetBotHealth(ctx context.Context, id int64, health, reason string) (bool, error) {
	var changed bool
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-13: only the health columns are written; admin_state is never touched.
		tag, err := q.db.Exec(ctx, `
UPDATE bots
SET health = $2, health_reason = $3,
    health_since = CASE WHEN health = $2 THEN health_since ELSE now() END,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL AND (health <> $2 OR health_reason <> $3)`, id, health, reason)
		if err != nil {
			return false, fmt.Errorf("set health of bot %d: %w", id, err)
		}
		changed = tag.RowsAffected() > 0
		return changed, nil
	})
	return changed, err
}

// SetChatHealth writes the health and its reason of a chat that is not deleted and reports whether anything
// changed. The time of the change moves only when the health value changes. A missing or deleted chat changes nothing.
func (q *Queries) SetChatHealth(ctx context.Context, id int64, health, reason string) (bool, error) {
	var changed bool
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-13: only the health columns are written; admin_state is never touched.
		tag, err := q.db.Exec(ctx, `
UPDATE chats
SET health = $2, health_reason = $3,
    health_since = CASE WHEN health = $2 THEN health_since ELSE now() END,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL AND (health <> $2 OR health_reason <> $3)`, id, health, reason)
		if err != nil {
			return false, fmt.Errorf("set health of chat %d: %w", id, err)
		}
		changed = tag.RowsAffected() > 0
		return changed, nil
	})
	return changed, err
}

// SetLinkHealth writes the health and its reason of a link and reports whether anything changed. The time of
// the change moves only when the health value changes. A missing link changes nothing.
func (q *Queries) SetLinkHealth(ctx context.Context, botID, chatID int64, health, reason string) (bool, error) {
	var changed bool
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-13: only the health columns are written; admin_state is never touched.
		tag, err := q.db.Exec(ctx, `
UPDATE links
SET health = $3, health_reason = $4,
    health_since = CASE WHEN health = $3 THEN health_since ELSE now() END,
    updated_at = now()
WHERE bot_id = $1 AND chat_id = $2 AND (health <> $3 OR health_reason <> $4)`, botID, chatID, health, reason)
		if err != nil {
			return false, fmt.Errorf("set health of link %d:%d: %w", botID, chatID, err)
		}
		changed = tag.RowsAffected() > 0
		return changed, nil
	})
	return changed, err
}

// ObserveBot writes what a check learned about a bot that is not deleted: its health, the reason of it and,
// when the check got one, its username. A row that would not change is left alone. The administrative state is not touched.
func (q *Queries) ObserveBot(ctx context.Context, o registry.BotObservation) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-13: only the health columns and the username are written; admin_state is never touched.
		tag, err := q.db.Exec(ctx, `
UPDATE bots
SET health = $2, health_reason = $3,
    health_since = CASE WHEN health = $2 THEN health_since ELSE now() END,
    username = CASE WHEN $4 = '' THEN username ELSE $4 END,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
  AND (health <> $2 OR health_reason <> $3 OR ($4 <> '' AND username <> $4))`,
			o.BotID, o.Health, o.Reason, o.Username)
		if err != nil {
			return false, fmt.Errorf("observe bot %d: %w", o.BotID, err)
		}
		return tag.RowsAffected() > 0, nil
	})
}

// ObserveLink writes what a check learned about a link: its health, the reason of it and the observed rights, and
// the time of the observation. A link that was removed meanwhile is left alone. The administrative state is not touched.
func (q *Queries) ObserveLink(ctx context.Context, o registry.LinkObservation) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		var health, reason string
		var canPost, canDelete bool
		err := q.db.QueryRow(ctx, `
SELECT health, health_reason, can_post, can_delete FROM links WHERE bot_id = $1 AND chat_id = $2 FOR UPDATE`,
			o.BotID, o.ChatID).Scan(&health, &reason, &canPost, &canDelete)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("lock link %d:%d: %w", o.BotID, o.ChatID, err)
		}
		// INV TGP-13: only the health columns and the observed rights are written; admin_state is never touched.
		if _, err := q.db.Exec(ctx, `
UPDATE links
SET health = $3, health_reason = $4,
    health_since = CASE WHEN health = $3 THEN health_since ELSE now() END,
    updated_at = CASE WHEN health = $3 AND health_reason = $4 AND can_post = $5 AND can_delete = $6
                      THEN updated_at ELSE now() END,
    can_post = $5, can_delete = $6,
    checked_at = now()
WHERE bot_id = $1 AND chat_id = $2`,
			o.BotID, o.ChatID, o.Health, o.Reason, o.CanPost, o.CanDelete); err != nil {
			return false, fmt.Errorf("observe link %d:%d: %w", o.BotID, o.ChatID, err)
		}
		return health != o.Health || reason != o.Reason || canPost != o.CanPost || canDelete != o.CanDelete, nil
	})
}
