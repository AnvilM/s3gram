package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"project/tgpool/internal/registry"
)

// tombstoneSQL are the statements that tombstone one kind of entity.
type tombstoneSQL struct {
	// lock reads the state and the deletion time of the entity and locks its row.
	lock string
	// mark sets deleted_at and wipes what must not survive the entity.
	mark string
	// memberships removes the rows of chat_bots and chat_sources that name the entity.
	memberships []string
}

var (
	botTombstone = tombstoneSQL{
		lock:        `SELECT admin_state, deleted_at FROM bots WHERE id = $1 FOR UPDATE`,
		mark:        `UPDATE bots SET deleted_at = now(), token_sealed = NULL, updated_at = now() WHERE id = $1`,
		memberships: []string{`DELETE FROM chat_bots WHERE bot_id = $1`},
	}
	chatTombstone = tombstoneSQL{
		lock: `SELECT admin_state, deleted_at FROM chats WHERE id = $1 FOR UPDATE`,
		mark: `UPDATE chats SET deleted_at = now(), updated_at = now() WHERE id = $1`,
		memberships: []string{
			`DELETE FROM chat_bots WHERE chat_id = $1`,
			`DELETE FROM chat_sources WHERE chat_id = $1 OR source_chat_id = $1`,
		},
	}
)

// TombstoneBot marks a bot deleted, wipes its sealed token, removes its chat attachments and brings the links in
// line with the remaining configuration, in one transaction.
// It answers ErrNotFound for a missing or already deleted bot and ErrConflict unless the bot is disabled or draining.
func (r *Repo) TombstoneBot(ctx context.Context, id int64) error {
	return r.tombstone(ctx, botTombstone, id)
}

// TombstoneChat marks a chat deleted, removes its bots and its sources, removes it from the sources of other chats
// and brings the links in line with the remaining configuration, in one transaction.
// It answers ErrNotFound for a missing or already deleted chat and ErrConflict unless the chat is disabled or draining.
func (r *Repo) TombstoneChat(ctx context.Context, id int64) error {
	return r.tombstone(ctx, chatTombstone, id)
}

func (r *Repo) tombstone(ctx context.Context, s tombstoneSQL, id int64) error {
	return r.WithTx(ctx, func(q *Queries) error {
		var state string
		var deletedAt *time.Time
		err := q.db.QueryRow(ctx, s.lock, id).Scan(&state, &deletedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock entity %d: %w", id, err)
		}
		if deletedAt != nil {
			return ErrNotFound
		}
		if state == registry.StateActive {
			return ErrConflict
		}
		// INV TGP-11: an entity is never removed; the row stays with deleted_at set and the token wiped.
		if _, err := q.db.Exec(ctx, s.mark, id); err != nil {
			return fmt.Errorf("tombstone entity %d: %w", id, err)
		}
		for _, stmt := range s.memberships {
			if _, err := q.db.Exec(ctx, stmt, id); err != nil {
				return fmt.Errorf("remove memberships of entity %d: %w", id, err)
			}
		}
		if _, err := q.SyncLinks(ctx); err != nil {
			return err
		}
		return q.emitPoolEvent(ctx)
	})
}
