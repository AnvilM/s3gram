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
	botColumns  = `id, label, username, token_sealed, admin_state, health, health_reason, health_since, created_at, updated_at, deleted_at`
	chatColumns = `id, label, type, admin_state, health, health_reason, health_since, created_at, updated_at, deleted_at`
	linkColumns = `bot_id, chat_id, health, health_reason, can_post, can_delete, checked_at`
)

// scanner is a pgx.Row or a pgx.Rows positioned on a row.
type scanner interface {
	Scan(dest ...any) error
}

func scanBot(s scanner) (registry.Bot, error) {
	var b registry.Bot
	err := s.Scan(&b.ID, &b.Label, &b.Username, &b.TokenSealed, &b.AdminState, &b.Health,
		&b.HealthReason, &b.HealthSince, &b.CreatedAt, &b.UpdatedAt, &b.DeletedAt)
	return b, err
}

// scanChat reads the columns of a chat row. The bots and the sources are not in the row; see fillChats.
func scanChat(s scanner) (registry.Chat, error) {
	var c registry.Chat
	err := s.Scan(&c.ID, &c.Label, &c.Type, &c.AdminState, &c.Health,
		&c.HealthReason, &c.HealthSince, &c.CreatedAt, &c.UpdatedAt, &c.DeletedAt)
	c.BotIDs, c.SourceChatIDs = []int64{}, []int64{}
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
	rows.Close()
	if err := q.fillChats(ctx, out); err != nil {
		return nil, err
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
	if err := q.fillChat(ctx, &c); err != nil {
		return registry.Chat{}, err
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

// InsertBot adds a bot with the id, label, username, sealed token, state and health of b and returns the stored row.
// It answers ErrExists when the id is taken, a tombstone included.
func (q *Queries) InsertBot(ctx context.Context, b registry.Bot) (registry.Bot, error) {
	var out registry.Bot
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanBot(q.db.QueryRow(ctx, `
INSERT INTO bots (id, label, username, token_sealed, admin_state, health, health_reason)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+botColumns,
			b.ID, b.Label, b.Username, b.TokenSealed, b.AdminState, b.Health, b.HealthReason))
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

// UpdateBot writes the label, username, sealed token and state of a bot that is not deleted and returns
// the stored row. Health is not touched. It answers ErrNotFound for a missing or deleted bot.
func (q *Queries) UpdateBot(ctx context.Context, b registry.Bot) (registry.Bot, error) {
	var out registry.Bot
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanBot(q.db.QueryRow(ctx, `
UPDATE bots
SET label = $2, username = $3, token_sealed = $4, admin_state = $5, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+botColumns,
			b.ID, b.Label, b.Username, b.TokenSealed, b.AdminState))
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

// InsertChat adds a chat with the id, label, type, state and health of c, with no bots and no sources, and returns
// the stored row. It answers ErrExists when the id is taken, a tombstone included.
func (q *Queries) InsertChat(ctx context.Context, c registry.Chat) (registry.Chat, error) {
	var out registry.Chat
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanChat(q.db.QueryRow(ctx, `
INSERT INTO chats (id, label, type, admin_state, health, health_reason)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING `+chatColumns,
			c.ID, c.Label, c.Type, c.AdminState, c.Health, c.HealthReason))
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

// UpdateChat writes the label and state of a chat that is not deleted and returns the stored row.
// The type, the bots, the sources and the health are not touched. It answers ErrNotFound for a missing or deleted chat.
func (q *Queries) UpdateChat(ctx context.Context, c registry.Chat) (registry.Chat, error) {
	var out registry.Chat
	err := q.inTx(ctx, func(q *Queries) (bool, error) {
		var err error
		out, err = scanChat(q.db.QueryRow(ctx, `
UPDATE chats
SET label = $2, admin_state = $3, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+chatColumns,
			c.ID, c.Label, c.AdminState))
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		if err != nil {
			return false, fmt.Errorf("update chat %d: %w", c.ID, err)
		}
		if err := q.fillChat(ctx, &out); err != nil {
			return false, err
		}
		return true, nil
	})
	return out, err
}

// ListChatBots returns the bots attached to every chat, in (chat id, bot id) order.
func (q *Queries) ListChatBots(ctx context.Context) ([]registry.ChatBot, error) {
	rows, err := q.db.Query(ctx, `SELECT chat_id, bot_id FROM chat_bots ORDER BY chat_id, bot_id`)
	if err != nil {
		return nil, fmt.Errorf("list chat bots: %w", err)
	}
	defer rows.Close()
	var out []registry.ChatBot
	for rows.Next() {
		var cb registry.ChatBot
		if err := rows.Scan(&cb.ChatID, &cb.BotID); err != nil {
			return nil, fmt.Errorf("scan chat bot: %w", err)
		}
		out = append(out, cb)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list chat bots: %w", err)
	}
	return out, nil
}

// ListChatSources returns the sources of every chat, in (chat id, source chat id) order.
func (q *Queries) ListChatSources(ctx context.Context) ([]registry.ChatSource, error) {
	rows, err := q.db.Query(ctx, `SELECT chat_id, source_chat_id FROM chat_sources ORDER BY chat_id, source_chat_id`)
	if err != nil {
		return nil, fmt.Errorf("list chat sources: %w", err)
	}
	defer rows.Close()
	var out []registry.ChatSource
	for rows.Next() {
		var cs registry.ChatSource
		if err := rows.Scan(&cs.ChatID, &cs.SourceChatID); err != nil {
			return nil, fmt.Errorf("scan chat source: %w", err)
		}
		out = append(out, cs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list chat sources: %w", err)
	}
	return out, nil
}

// fillChats sets the bots and the sources of chats, which must be in id order as ListChats returns them.
func (q *Queries) fillChats(ctx context.Context, chats []registry.Chat) error {
	bots, err := q.ListChatBots(ctx)
	if err != nil {
		return err
	}
	sources, err := q.ListChatSources(ctx)
	if err != nil {
		return err
	}
	index := make(map[int64]int, len(chats))
	for i, c := range chats {
		index[c.ID] = i
	}
	for _, cb := range bots {
		if i, ok := index[cb.ChatID]; ok {
			chats[i].BotIDs = append(chats[i].BotIDs, cb.BotID)
		}
	}
	for _, cs := range sources {
		if i, ok := index[cs.ChatID]; ok {
			chats[i].SourceChatIDs = append(chats[i].SourceChatIDs, cs.SourceChatID)
		}
	}
	return nil
}

// fillChat sets the bots and the sources of one chat.
func (q *Queries) fillChat(ctx context.Context, c *registry.Chat) error {
	var err error
	if c.BotIDs, err = q.int64s(ctx, `SELECT bot_id FROM chat_bots WHERE chat_id = $1 ORDER BY bot_id`, c.ID); err != nil {
		return fmt.Errorf("list bots of chat %d: %w", c.ID, err)
	}
	if c.SourceChatIDs, err = q.int64s(ctx, `SELECT source_chat_id FROM chat_sources WHERE chat_id = $1 ORDER BY source_chat_id`, c.ID); err != nil {
		return fmt.Errorf("list sources of chat %d: %w", c.ID, err)
	}
	return nil
}

// int64s runs a query of one bigint column and returns its values; the result is never nil.
func (q *Queries) int64s(ctx context.Context, sql string, args ...any) ([]int64, error) {
	rows, err := q.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SetChatBots replaces the bots attached to a chat that is not deleted and brings the links in line with the new
// configuration, in one transaction. It answers ErrNotFound for a missing or deleted chat. The bots must exist and
// not be deleted; the caller checks that.
func (q *Queries) SetChatBots(ctx context.Context, chatID int64, botIDs []int64) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		if err := q.lockLiveChat(ctx, chatID); err != nil {
			return false, err
		}
		removed, err := q.db.Exec(ctx, `DELETE FROM chat_bots WHERE chat_id = $1 AND bot_id <> ALL($2::bigint[])`, chatID, botIDs)
		if err != nil {
			return false, fmt.Errorf("remove bots of chat %d: %w", chatID, err)
		}
		added, err := q.db.Exec(ctx, `
INSERT INTO chat_bots (chat_id, bot_id) SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING`, chatID, botIDs)
		if err != nil {
			return false, fmt.Errorf("add bots of chat %d: %w", chatID, err)
		}
		synced, err := q.SyncLinks(ctx)
		if err != nil {
			return false, err
		}
		return removed.RowsAffected() > 0 || added.RowsAffected() > 0 || synced, nil
	})
}

// SetChatSources replaces the sources of a chat that is not deleted and brings the links in line with the new
// configuration, in one transaction. It answers ErrNotFound for a missing or deleted chat. The caller checks that
// the chat is a forward chat and that every source is a storage chat that is not deleted.
func (q *Queries) SetChatSources(ctx context.Context, chatID int64, sourceIDs []int64) error {
	return q.inTx(ctx, func(q *Queries) (bool, error) {
		if err := q.lockLiveChat(ctx, chatID); err != nil {
			return false, err
		}
		removed, err := q.db.Exec(ctx, `DELETE FROM chat_sources WHERE chat_id = $1 AND source_chat_id <> ALL($2::bigint[])`, chatID, sourceIDs)
		if err != nil {
			return false, fmt.Errorf("remove sources of chat %d: %w", chatID, err)
		}
		added, err := q.db.Exec(ctx, `
INSERT INTO chat_sources (chat_id, source_chat_id) SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING`, chatID, sourceIDs)
		if err != nil {
			return false, fmt.Errorf("add sources of chat %d: %w", chatID, err)
		}
		synced, err := q.SyncLinks(ctx)
		if err != nil {
			return false, err
		}
		return removed.RowsAffected() > 0 || added.RowsAffected() > 0 || synced, nil
	})
}

// lockLiveChat locks the row of a chat that is not deleted. It answers ErrNotFound for a missing or deleted chat.
func (q *Queries) lockLiveChat(ctx context.Context, chatID int64) error {
	var id int64
	err := q.db.QueryRow(ctx, `SELECT id FROM chats WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, chatID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock chat %d: %w", chatID, err)
	}
	return nil
}

// SyncLinks makes the link rows exactly the wanted pairs: every (bot, chat) attached in chat_bots and every
// (bot, source chat) for each bot of a forward chat. It deletes the rows outside that set and inserts the missing
// ones as pending; the rows that stay keep their health and rights. It reports whether any row changed.
// Every change of the configuration calls it in its own transaction; it writes no pool event itself.
func (q *Queries) SyncLinks(ctx context.Context) (bool, error) {
	// INV TGP-17: the link rows are exactly the pairs derived from the chat configuration.
	var deleted, inserted int64
	err := q.db.QueryRow(ctx, `
WITH wanted AS (
    SELECT bot_id, chat_id FROM chat_bots
    UNION
    SELECT cb.bot_id, cs.source_chat_id FROM chat_bots cb JOIN chat_sources cs ON cs.chat_id = cb.chat_id
), gone AS (
    DELETE FROM links l
    WHERE NOT EXISTS (SELECT 1 FROM wanted w WHERE w.bot_id = l.bot_id AND w.chat_id = l.chat_id)
    RETURNING 1
), added AS (
    INSERT INTO links (bot_id, chat_id)
    SELECT bot_id, chat_id FROM wanted
    ON CONFLICT (bot_id, chat_id) DO NOTHING
    RETURNING 1
)
SELECT (SELECT count(*) FROM gone), (SELECT count(*) FROM added)`).Scan(&deleted, &inserted)
	if err != nil {
		return false, fmt.Errorf("sync links: %w", err)
	}
	return deleted > 0 || inserted > 0, nil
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
		// INV TGP-13: only the health columns are written.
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
		// INV TGP-13: only the health columns and the observed rights are written.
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
