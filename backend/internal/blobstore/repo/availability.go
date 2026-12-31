package repo

import (
	"context"
	"fmt"
)

// saveStates derives the availability of the stored blobs selected by the CTE "targets" and updates the blobs
// that changed. Its first two parameters are the live bots and the live chats.
//
// A file is present when it is ok and its chat is in the placement, and readable when
// it is present and its bot and chat are live. A group is ok with a readable file, unavailable with present files
// only, and hidden without a present file. A blob takes the worst state of the groups of its chunks. A group
// without an ok file joins one row of nulls, which is not present.
//
// INV BLB-21: availability never changes the state of a stored file.
// INV BLB-22: availability is derived here and only the differences are saved, in one statement.
const saveStates = `,
involved AS (
    SELECT DISTINCT c.group_id
    FROM chunks c
    WHERE c.blob_id IN (SELECT id FROM targets)
), group_rank AS (
    SELECT i.group_id,
           CASE
               WHEN bool_or(pc.chat_id IS NOT NULL AND s.bot_id = ANY($1::bigint[]) AND s.chat_id = ANY($2::bigint[])) THEN 0
               WHEN bool_or(pc.chat_id IS NOT NULL) THEN 1
               ELSE 2
           END AS rank
    FROM involved i
    LEFT JOIN stored_files s ON s.group_id = i.group_id AND s.state = 'ok'
    LEFT JOIN placement_chats pc ON pc.chat_id = s.chat_id
    GROUP BY i.group_id
), blob_rank AS (
    SELECT c.blob_id, max(g.rank) AS rank
    FROM chunks c
    JOIN group_rank g ON g.group_id = c.group_id
    WHERE c.blob_id IN (SELECT id FROM targets)
    GROUP BY c.blob_id
), diff AS (
    SELECT b.id, (ARRAY['ok', 'unavailable', 'hidden'])[r.rank + 1] AS state
    FROM blob_rank r
    JOIN blobs b ON b.id = r.blob_id
    WHERE b.availability <> (ARRAY['ok', 'unavailable', 'hidden'])[r.rank + 1]
)
UPDATE blobs b SET availability = d.state
FROM diff d
WHERE b.id = d.id AND b.state = 'stored'`

// RecomputeAll derives the availability of every stored blob. It returns the number of blobs that changed.
func (r *Repo) RecomputeAll(ctx context.Context, need Requirements) (int64, error) {
	tag, err := r.pool.Exec(ctx, `WITH targets AS (SELECT id FROM blobs WHERE state = 'stored')`+saveStates,
		need.LiveBots, need.LiveChats)
	if err != nil {
		return 0, fmt.Errorf("recompute availability: %w", err)
	}
	return tag.RowsAffected(), nil
}

// RecomputeDirty derives the availability of the stored blobs that have a chunk in a dirty group and clears the
// flags in the same transaction. It returns the number of blobs that changed.
func (r *Repo) RecomputeDirty(ctx context.Context, need Requirements) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// The flags are cleared first: a change that commits later waits for this transaction and sets its flag again.
	rows, err := tx.Query(ctx, `UPDATE file_groups SET availability_dirty = false WHERE availability_dirty RETURNING id`)
	if err != nil {
		return 0, fmt.Errorf("take dirty groups: %w", err)
	}
	var groups []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan dirty group: %w", err)
		}
		groups = append(groups, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("read dirty groups: %w", err)
	}
	if len(groups) == 0 {
		return 0, nil
	}
	tag, err := tx.Exec(ctx, `
WITH targets AS (
    SELECT DISTINCT b.id
    FROM chunks c
    JOIN blobs b ON b.id = c.blob_id
    WHERE c.group_id = ANY($3) AND b.state = 'stored'
)`+saveStates, need.LiveBots, need.LiveChats, groups)
	if err != nil {
		return 0, fmt.Errorf("recompute availability: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return tag.RowsAffected(), nil
}
