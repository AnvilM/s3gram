package repo

import (
	"context"
	"fmt"
	"time"
)

// ScheduleRepair makes the group due for repair at the given time, unless it is due earlier already.
func (r *Repo) ScheduleRepair(ctx context.Context, groupID int64, due time.Time) error {
	if _, err := r.pool.Exec(ctx, `
UPDATE file_groups SET repair_due_at = LEAST(COALESCE(repair_due_at, $2), $2)
WHERE id = $1`, groupID, due); err != nil {
		return fmt.Errorf("schedule repair of group: %w", err)
	}
	return nil
}

// ScheduleRepairOfFile makes the group of a stored file due for repair, as ScheduleRepair does.
func (r *Repo) ScheduleRepairOfFile(ctx context.Context, fileID int64, due time.Time) error {
	if _, err := r.pool.Exec(ctx, `
UPDATE file_groups SET repair_due_at = LEAST(COALESCE(repair_due_at, $2), $2)
WHERE id = (SELECT group_id FROM stored_files WHERE id = $1)`, fileID, due); err != nil {
		return fmt.Errorf("schedule repair of the group of a file: %w", err)
	}
	return nil
}

// ClaimedGroup is a group that the replicator took for repair. Lease is the due time that the claim set; it
// tells the claim apart from a schedule that someone made meanwhile.
type ClaimedGroup struct {
	Group
	Lease time.Time
}

// ClaimRepair takes up to limit groups that are due for repair and that a chunk still refers to, and pushes
// their due time forward by the lease, so that no other worker takes them while they are repaired. A group
// that is not finished within the lease becomes due again.
func (r *Repo) ClaimRepair(ctx context.Context, limit int, lease time.Duration) ([]ClaimedGroup, error) {
	rows, err := r.pool.Query(ctx, `
WITH picked AS (
    SELECT g.id
    FROM file_groups g
    WHERE g.repair_due_at <= now()
      AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
    ORDER BY g.repair_due_at, g.id
    LIMIT $1
    FOR UPDATE OF g SKIP LOCKED
)
UPDATE file_groups g SET repair_due_at = now() + make_interval(secs => $2)
FROM picked
WHERE g.id = picked.id
RETURNING g.id, g.size, g.repair_due_at`, limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("claim groups for repair: %w", err)
	}
	defer rows.Close()
	var out []ClaimedGroup
	for rows.Next() {
		var c ClaimedGroup
		if err := rows.Scan(&c.ID, &c.Size, &c.Lease); err != nil {
			return nil, fmt.Errorf("scan claimed group: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read claimed groups: %w", err)
	}
	return out, nil
}

// FinishRepair ends a claim: the group becomes due at the given time, or not due at all when due is nil.
// It changes nothing when the due time is no longer the lease, because someone scheduled the group
// meanwhile and that schedule must stay.
func (r *Repo) FinishRepair(ctx context.Context, c ClaimedGroup, due *time.Time) error {
	if _, err := r.pool.Exec(ctx, `
UPDATE file_groups SET repair_due_at = $3 WHERE id = $1 AND repair_due_at = $2`, c.ID, c.Lease, due); err != nil {
		return fmt.Errorf("finish repair of group: %w", err)
	}
	return nil
}

// ScheduleUnderReplicated makes due every group that a chunk refers to and that has fewer ok files than slots
// and is not due already. It returns the number of groups it scheduled.
func (r *Repo) ScheduleUnderReplicated(ctx context.Context, slots int) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
UPDATE file_groups g SET repair_due_at = now()
WHERE g.repair_due_at IS NULL
  AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
  AND (SELECT count(*) FROM stored_files s WHERE s.group_id = g.id AND s.state = 'ok') < $1`, slots)
	if err != nil {
		return 0, fmt.Errorf("schedule under-replicated groups: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ScheduleRepairForBot makes every group that has an ok file stored by the bot due for repair at the given
// time, unless it is due earlier already. Groups that no chunk refers to are left to the purge.
func (r *Repo) ScheduleRepairForBot(ctx context.Context, botID int64, due time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
UPDATE file_groups SET repair_due_at = LEAST(COALESCE(repair_due_at, $2), $2)
WHERE id IN (SELECT group_id FROM stored_files WHERE bot_id = $1 AND state = 'ok')
  AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = file_groups.id)`, botID, due)
	if err != nil {
		return 0, fmt.Errorf("schedule repair for bot: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ScheduleRepairForChat is ScheduleRepairForBot for the files stored in a chat.
func (r *Repo) ScheduleRepairForChat(ctx context.Context, chatID int64, due time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
UPDATE file_groups SET repair_due_at = LEAST(COALESCE(repair_due_at, $2), $2)
WHERE id IN (SELECT group_id FROM stored_files WHERE chat_id = $1 AND state = 'ok')
  AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = file_groups.id)`, chatID, due)
	if err != nil {
		return 0, fmt.Errorf("schedule repair for chat: %w", err)
	}
	return tag.RowsAffected(), nil
}
