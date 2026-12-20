package repo

import (
	"context"
	"fmt"

	"project/tgpool/internal/registry"
)

// ImportRegistry applies a registry document in one transaction: an upsert by id.
//
// An entity of the document overwrites the label, domain, role, duties and state of the local row, gets health
// pending and, for a bot, the sealed token of the document. An entity that exists only locally stays. A
// tombstone of the document is carried to the local row; a local tombstone is never revived.
func (r *Repo) ImportRegistry(ctx context.Context, doc registry.Document) error {
	return r.WithTx(ctx, func(q *Queries) error {
		for _, b := range doc.Bots {
			if err := q.importBot(ctx, b); err != nil {
				return err
			}
		}
		for _, c := range doc.Chats {
			if err := q.importChat(ctx, c); err != nil {
				return err
			}
		}
		for _, l := range doc.Links {
			if err := q.importLink(ctx, l); err != nil {
				return err
			}
		}
		return nil
	})
}

func (q *Queries) importBot(ctx context.Context, b registry.DocumentBot) error {
	if b.DeletedAt != nil {
		// INV TGP-11: a tombstone of the document wipes the token; the row stays.
		if _, err := q.db.Exec(ctx, `
INSERT INTO bots (id, label, domain, username, token_sealed, admin_state, deleted_at)
VALUES ($1, $2, $3, $4, NULL, $5, $6)
ON CONFLICT (id) DO UPDATE
SET deleted_at = COALESCE(bots.deleted_at, EXCLUDED.deleted_at), token_sealed = NULL, updated_at = now()`,
			b.ID, b.Label, b.Domain, b.Username, b.AdminState, b.DeletedAt); err != nil {
			return fmt.Errorf("import tombstone of bot %d: %w", b.ID, err)
		}
		if _, err := q.db.Exec(ctx, `DELETE FROM links WHERE bot_id = $1`, b.ID); err != nil {
			return fmt.Errorf("remove links of bot %d: %w", b.ID, err)
		}
		return nil
	}
	// INV TGP-15: the update applies only to a row that is not a tombstone, so an import never revives one.
	if _, err := q.db.Exec(ctx, `
INSERT INTO bots (id, label, domain, username, token_sealed, admin_state)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (id) DO UPDATE
SET label = EXCLUDED.label, domain = EXCLUDED.domain, username = EXCLUDED.username,
    token_sealed = EXCLUDED.token_sealed, admin_state = EXCLUDED.admin_state,
    health = 'pending', health_reason = '', health_since = now(), updated_at = now()
WHERE bots.deleted_at IS NULL`,
		b.ID, b.Label, b.Domain, b.Username, b.TokenSealed, b.AdminState); err != nil {
		return fmt.Errorf("import bot %d: %w", b.ID, err)
	}
	return nil
}

func (q *Queries) importChat(ctx context.Context, c registry.DocumentChat) error {
	if c.DeletedAt != nil {
		if _, err := q.db.Exec(ctx, `
INSERT INTO chats (id, label, domain, role, admin_state, deleted_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (id) DO UPDATE
SET deleted_at = COALESCE(chats.deleted_at, EXCLUDED.deleted_at), updated_at = now()`,
			c.ID, c.Label, c.Domain, c.Role, c.AdminState, c.DeletedAt); err != nil {
			return fmt.Errorf("import tombstone of chat %d: %w", c.ID, err)
		}
		if _, err := q.db.Exec(ctx, `DELETE FROM links WHERE chat_id = $1`, c.ID); err != nil {
			return fmt.Errorf("remove links of chat %d: %w", c.ID, err)
		}
		return nil
	}
	// INV TGP-15: the update applies only to a row that is not a tombstone, so an import never revives one.
	if _, err := q.db.Exec(ctx, `
INSERT INTO chats (id, label, domain, role, admin_state)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE
SET label = EXCLUDED.label, domain = EXCLUDED.domain, role = EXCLUDED.role, admin_state = EXCLUDED.admin_state,
    health = 'pending', health_reason = '', health_since = now(), updated_at = now()
WHERE chats.deleted_at IS NULL`,
		c.ID, c.Label, c.Domain, c.Role, c.AdminState); err != nil {
		return fmt.Errorf("import chat %d: %w", c.ID, err)
	}
	return nil
}

// importLink stores a link only when its bot and its chat are both live after the import.
func (q *Queries) importLink(ctx context.Context, l registry.DocumentLink) error {
	if _, err := q.db.Exec(ctx, `
INSERT INTO links (bot_id, chat_id, duties, admin_state)
SELECT $1::bigint, $2::bigint, $3::text[], $4::text
WHERE EXISTS (SELECT 1 FROM bots WHERE id = $1 AND deleted_at IS NULL)
  AND EXISTS (SELECT 1 FROM chats WHERE id = $2 AND deleted_at IS NULL)
ON CONFLICT (bot_id, chat_id) DO UPDATE
SET duties = EXCLUDED.duties, admin_state = EXCLUDED.admin_state,
    health = 'pending', health_reason = '', health_since = now(), updated_at = now()`,
		l.BotID, l.ChatID, dutyStrings(l.Duties), l.AdminState); err != nil {
		return fmt.Errorf("import link %d:%d: %w", l.BotID, l.ChatID, err)
	}
	return nil
}
