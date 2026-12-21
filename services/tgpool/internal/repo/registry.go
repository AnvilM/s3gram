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
	botColumns  = `id, label, username, token_sealed, health, health_reason, health_since, created_at, updated_at, registration`
	chatColumns = `id, label, type, health, health_reason, health_since, created_at, updated_at, registration`
	linkColumns = `bot_id, chat_id, health, health_reason, can_post, can_delete, checked_at`
)

// scanner is a pgx.Row or a pgx.Rows positioned on a row.
type scanner interface {
	Scan(dest ...any) error
}

func scanBot(s scanner) (registry.Bot, error) {
	var b registry.Bot
	err := s.Scan(&b.ID, &b.Label, &b.Username, &b.TokenSealed, &b.Health,
		&b.HealthReason, &b.HealthSince, &b.CreatedAt, &b.UpdatedAt, &b.Registration)
	return b, err
}

func scanChat(s scanner) (registry.Chat, error) {
	var c registry.Chat
	err := s.Scan(&c.ID, &c.Label, &c.Type, &c.Health,
		&c.HealthReason, &c.HealthSince, &c.CreatedAt, &c.UpdatedAt, &c.Registration)
	return c, err
}

func scanLink(s scanner) (registry.Link, error) {
	var l registry.Link
	err := s.Scan(&l.BotID, &l.ChatID, &l.Health, &l.HealthReason, &l.CanPost, &l.CanDelete, &l.CheckedAt)
	return l, err
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ListBots returns every bot.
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

// ListChats returns every chat.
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

// GetBot returns a bot. It answers ErrNotFound for an id that is not registered.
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

// GetChat returns a chat. It answers ErrNotFound for an id that is not registered.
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

// InsertBot adds a bot with the id, label, username, sealed token and health of b, links it to every chat and
// returns the stored row. It answers ErrExists when the id is registered.
func (q *Queries) InsertBot(ctx context.Context, b registry.Bot) (registry.Bot, error) {
	var out registry.Bot
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanBot(q.db.QueryRow(ctx, `
INSERT INTO bots (id, label, username, token_sealed, health, health_reason)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING `+botColumns,
			b.ID, b.Label, b.Username, b.TokenSealed, b.Health, b.HealthReason))
		if isUniqueViolation(err) {
			return false, ErrExists
		}
		if err != nil {
			return false, fmt.Errorf("insert bot %d: %w", b.ID, err)
		}
		// INV TGP-21: the links of a new bot are inserted in the transaction of the bot.
		if _, err := q.db.Exec(ctx, `INSERT INTO links (bot_id, chat_id) SELECT $1, id FROM chats`, b.ID); err != nil {
			return false, fmt.Errorf("insert links of bot %d: %w", b.ID, err)
		}
		return true, nil
	})
	return out, err
}

// UpdateBot writes the label, username and sealed token of a bot and returns the stored row. Health is not
// touched. It answers ErrNotFound for a bot that is not registered.
func (q *Queries) UpdateBot(ctx context.Context, b registry.Bot) (registry.Bot, error) {
	var out registry.Bot
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanBot(q.db.QueryRow(ctx, `
UPDATE bots
SET label = $2, username = $3, token_sealed = $4, updated_at = now()
WHERE id = $1
RETURNING `+botColumns,
			b.ID, b.Label, b.Username, b.TokenSealed))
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

// DeleteBot removes the row of a bot; its links go with it. It answers ErrNotFound for a bot that is not
// registered.
func (q *Queries) DeleteBot(ctx context.Context, id int64) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-22: the row of a deleted entity is removed and its links with it (BD-0019).
		tag, err := q.db.Exec(ctx, `DELETE FROM bots WHERE id = $1`, id)
		if err != nil {
			return false, fmt.Errorf("delete bot %d: %w", id, err)
		}
		if tag.RowsAffected() == 0 {
			return false, ErrNotFound
		}
		return true, nil
	})
}

// InsertChat adds a chat with the id, label, type and health of c, links every bot to it and returns the stored
// row. It answers ErrExists when the id is registered.
func (q *Queries) InsertChat(ctx context.Context, c registry.Chat) (registry.Chat, error) {
	var out registry.Chat
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanChat(q.db.QueryRow(ctx, `
INSERT INTO chats (id, label, type, health, health_reason)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+chatColumns,
			c.ID, c.Label, c.Type, c.Health, c.HealthReason))
		if isUniqueViolation(err) {
			return false, ErrExists
		}
		if err != nil {
			return false, fmt.Errorf("insert chat %d: %w", c.ID, err)
		}
		// INV TGP-21: the links of a new chat are inserted in the transaction of the chat.
		if _, err := q.db.Exec(ctx, `INSERT INTO links (bot_id, chat_id) SELECT id, $1 FROM bots`, c.ID); err != nil {
			return false, fmt.Errorf("insert links of chat %d: %w", c.ID, err)
		}
		return true, nil
	})
	return out, err
}

// UpdateChat writes the label of a chat and returns the stored row. The type and the health are not touched.
// It answers ErrNotFound for a chat that is not registered.
func (q *Queries) UpdateChat(ctx context.Context, c registry.Chat) (registry.Chat, error) {
	var out registry.Chat
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanChat(q.db.QueryRow(ctx, `
UPDATE chats
SET label = $2, updated_at = now()
WHERE id = $1
RETURNING `+chatColumns,
			c.ID, c.Label))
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

// DeleteChat removes the row of a chat; its links go with it. It answers ErrNotFound for a chat that is not
// registered.
func (q *Queries) DeleteChat(ctx context.Context, id int64) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-22: the row of a deleted entity is removed and its links with it (BD-0019).
		tag, err := q.db.Exec(ctx, `DELETE FROM chats WHERE id = $1`, id)
		if err != nil {
			return false, fmt.Errorf("delete chat %d: %w", id, err)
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

// SetBotHealth writes the health and its reason of a bot and reports whether anything
// changed. The time of the change moves only when the health value changes. A bot that is not registered changes nothing.
func (q *Queries) SetBotHealth(ctx context.Context, id int64, health, reason string) (bool, error) {
	var changed bool
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-20: only the health columns are written, and only from what Telegram answered.
		tag, err := q.db.Exec(ctx, `
UPDATE bots
SET health = $2, health_reason = $3,
    health_since = CASE WHEN health = $2 THEN health_since ELSE now() END,
    updated_at = now()
WHERE id = $1 AND (health <> $2 OR health_reason <> $3)`, id, health, reason)
		if err != nil {
			return false, fmt.Errorf("set health of bot %d: %w", id, err)
		}
		changed = tag.RowsAffected() > 0
		return changed, nil
	})
	return changed, err
}

// SetChatHealth writes the health and its reason of a chat and reports whether anything
// changed. The time of the change moves only when the health value changes. A chat that is not registered changes nothing.
func (q *Queries) SetChatHealth(ctx context.Context, id int64, health, reason string) (bool, error) {
	var changed bool
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-20: only the health columns are written, and only from what Telegram answered.
		tag, err := q.db.Exec(ctx, `
UPDATE chats
SET health = $2, health_reason = $3,
    health_since = CASE WHEN health = $2 THEN health_since ELSE now() END,
    updated_at = now()
WHERE id = $1 AND (health <> $2 OR health_reason <> $3)`, id, health, reason)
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
		// INV TGP-20: only the health columns are written.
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

// ObserveBot writes what a check learned about a bot: its health, the reason of it and,
// when the check got one, its username. A row that would not change is left alone.
func (q *Queries) ObserveBot(ctx context.Context, o registry.BotObservation) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		// INV TGP-20: only the health columns and the username are written.
		tag, err := q.db.Exec(ctx, `
UPDATE bots
SET health = $2, health_reason = $3,
    health_since = CASE WHEN health = $2 THEN health_since ELSE now() END,
    username = CASE WHEN $4 = '' THEN username ELSE $4 END,
    updated_at = now()
WHERE id = $1
  AND (health <> $2 OR health_reason <> $3 OR ($4 <> '' AND username <> $4))`,
			o.BotID, o.Health, o.Reason, o.Username)
		if err != nil {
			return false, fmt.Errorf("observe bot %d: %w", o.BotID, err)
		}
		return tag.RowsAffected() > 0, nil
	})
}

// ObserveLink writes what a check learned about a link: its health, the reason of it and the observed rights, and
// the time of the observation. A link that is gone meanwhile is left alone.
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
		// INV TGP-20: only the health columns and the observed rights are written.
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
