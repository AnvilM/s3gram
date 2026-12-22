package repo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Roles of a bot of the placement.
const (
	RoleUpload = "upload"
	RoleCopy   = "copy"
)

// Member is a bot or chat of the placement with its registration at the time it was added.
type Member struct {
	ID           int64
	Registration int64
}

// Placement is the bots and chats that serve every blob. The role of a chat is its type in the registry.
type Placement struct {
	UploadBots []Member
	CopyBots   []Member
	Chats      []Member
}

// Placement returns the members of the placement, each list in id order.
func (r *Repo) Placement(ctx context.Context) (Placement, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Placement{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	rows, err := tx.Query(ctx, `
SELECT role, bot_id, registration FROM placement_bots
UNION ALL
SELECT '', chat_id, registration FROM placement_chats
ORDER BY 1, 2`)
	if err != nil {
		return Placement{}, fmt.Errorf("select placement members: %w", err)
	}
	defer rows.Close()
	var out Placement
	for rows.Next() {
		var (
			role string
			m    Member
		)
		if err := rows.Scan(&role, &m.ID, &m.Registration); err != nil {
			return Placement{}, fmt.Errorf("scan placement member: %w", err)
		}
		switch role {
		case RoleUpload:
			out.UploadBots = append(out.UploadBots, m)
		case RoleCopy:
			out.CopyBots = append(out.CopyBots, m)
		default:
			out.Chats = append(out.Chats, m)
		}
	}
	if err := rows.Err(); err != nil {
		return Placement{}, fmt.Errorf("read placement members: %w", err)
	}
	return out, nil
}

// PutPlacement replaces the members of the placement in one transaction.
func (r *Repo) PutPlacement(ctx context.Context, p Placement) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if _, err := tx.Exec(ctx, `DELETE FROM placement_bots`); err != nil {
		return fmt.Errorf("delete placement bots: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM placement_chats`); err != nil {
		return fmt.Errorf("delete placement chats: %w", err)
	}
	for _, role := range []struct {
		name string
		bots []Member
	}{{RoleUpload, p.UploadBots}, {RoleCopy, p.CopyBots}} {
		for _, m := range role.bots {
			if _, err := tx.Exec(ctx,
				`INSERT INTO placement_bots (role, bot_id, registration) VALUES ($1, $2, $3)`,
				role.name, m.ID, m.Registration); err != nil {
				return fmt.Errorf("insert placement bot: %w", err)
			}
		}
	}
	for _, m := range p.Chats {
		if _, err := tx.Exec(ctx,
			`INSERT INTO placement_chats (chat_id, registration) VALUES ($1, $2)`,
			m.ID, m.Registration); err != nil {
			return fmt.Errorf("insert placement chat: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// PruneMembers removes from the placement the bots and chats whose (id, registration) pair is not among the
// registered ones.
func (r *Repo) PruneMembers(ctx context.Context, bots, chats []Member) error {
	for _, p := range []struct {
		query      string
		registered []Member
	}{
		{`DELETE FROM placement_bots m WHERE NOT EXISTS (
    SELECT 1 FROM unnest($1::bigint[], $2::bigint[]) AS e(id, registration)
    WHERE e.id = m.bot_id AND e.registration = m.registration)`, bots},
		{`DELETE FROM placement_chats m WHERE NOT EXISTS (
    SELECT 1 FROM unnest($1::bigint[], $2::bigint[]) AS e(id, registration)
    WHERE e.id = m.chat_id AND e.registration = m.registration)`, chats},
	} {
		ids := make([]int64, len(p.registered))
		registrations := make([]int64, len(p.registered))
		for i, m := range p.registered {
			ids[i], registrations[i] = m.ID, m.Registration
		}
		if _, err := r.pool.Exec(ctx, p.query, ids, registrations); err != nil {
			return fmt.Errorf("prune placement members: %w", err)
		}
	}
	return nil
}
