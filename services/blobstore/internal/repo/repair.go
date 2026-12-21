package repo

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Group is a row of file_groups.
type Group struct {
	ID   int64
	Size int64
}

// GroupChunk is a chunk of a group as a resend verifies it.
type GroupChunk struct {
	BlobID           uuid.UUID
	Index            int
	Offset           int64
	Size             int64
	CiphertextSHA256 []byte
}

// ScheduleRepairOfFile makes the group of a stored file due for repair at the given time, unless it is due earlier already.
func (r *Repo) ScheduleRepairOfFile(ctx context.Context, fileID int64, due time.Time) error {
	if _, err := r.pool.Exec(ctx, `
UPDATE file_groups SET repair_due_at = LEAST(COALESCE(repair_due_at, $2), $2)
WHERE id = (SELECT group_id FROM stored_files WHERE id = $1)`, fileID, due); err != nil {
		return fmt.Errorf("schedule repair of the group of a file: %w", err)
	}
	r.due()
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

// NextRepair returns the time until the earliest group with chunks is due for repair, zero when one is due
// already. ok is false when none is scheduled.
func (r *Repo) NextRepair(ctx context.Context) (time.Duration, bool, error) {
	return r.untilDue(ctx, `
SELECT EXTRACT(EPOCH FROM min(g.repair_due_at) - now())::float8
FROM file_groups g
WHERE g.repair_due_at IS NOT NULL AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)`)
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

// UnparkGroups makes due every group that is not scheduled, that a chunk refers to and that lacks a copy for a
// slot of pools. An ok file of the pool fills a slot when its bot is not in excludedBots and its chat is not in
// excludedChats; both slices are non-nil. It returns the number of groups it made due.
func (r *Repo) UnparkGroups(ctx context.Context, pools []string, excludedBots, excludedChats []int64) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
UPDATE file_groups g SET repair_due_at = now()
WHERE g.repair_due_at IS NULL
  AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
  AND EXISTS (
      SELECT 1
      FROM (SELECT pool, count(*) AS slots FROM unnest($1::text[]) AS p(pool) GROUP BY pool) AS want
      WHERE (SELECT count(*) FROM stored_files s
             WHERE s.group_id = g.id AND s.state = 'ok' AND s.pool = want.pool
               AND s.bot_id <> ALL($2::bigint[]) AND s.chat_id <> ALL($3::bigint[])) < want.slots)`,
		pools, excludedBots, excludedChats)
	if err != nil {
		return 0, fmt.Errorf("unpark groups: %w", err)
	}
	if tag.RowsAffected() > 0 {
		r.due()
	}
	return tag.RowsAffected(), nil
}

// scheduleForEntity makes every group that has an ok file matching column and that a chunk refers to due for
// repair: at once when no ok file of the group is readable, at the given time otherwise, and never later than it
// is due already.
func (r *Repo) scheduleForEntity(ctx context.Context, column string, id int64, due time.Time, unreadableBots, unreadableChats []int64) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
WITH affected AS (
    SELECT g.id,
           CASE WHEN EXISTS (SELECT 1 FROM stored_files s
                             WHERE s.group_id = g.id AND s.state = 'ok'
                               AND s.bot_id <> ALL($3::bigint[]) AND s.chat_id <> ALL($4::bigint[]))
                THEN $2::timestamptz ELSE now() END AS due
    FROM file_groups g
    WHERE g.id IN (SELECT group_id FROM stored_files WHERE `+column+` = $1 AND state = 'ok')
      AND EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
)
UPDATE file_groups g SET repair_due_at = LEAST(COALESCE(g.repair_due_at, a.due), a.due)
FROM affected a
WHERE g.id = a.id`, id, due, unreadableBots, unreadableChats)
	if err != nil {
		return 0, fmt.Errorf("schedule repair by %s: %w", column, err)
	}
	if tag.RowsAffected() > 0 {
		r.due()
	}
	return tag.RowsAffected(), nil
}

// ScheduleRepairForBot schedules the repair of the groups that have an ok file stored by the bot. A group without
// a readable copy, judged by the non-nil sets of unreadable bots and chats, is due at once; others at due. Groups
// that no chunk refers to are left to the purge.
func (r *Repo) ScheduleRepairForBot(ctx context.Context, botID int64, due time.Time, unreadableBots, unreadableChats []int64) (int64, error) {
	return r.scheduleForEntity(ctx, "bot_id", botID, due, unreadableBots, unreadableChats)
}

// ScheduleRepairForChat is ScheduleRepairForBot for the files stored in a chat.
func (r *Repo) ScheduleRepairForChat(ctx context.Context, chatID int64, due time.Time, unreadableBots, unreadableChats []int64) (int64, error) {
	return r.scheduleForEntity(ctx, "chat_id", chatID, due, unreadableBots, unreadableChats)
}

// GroupChunks returns the chunks that refer to a group, in the order of their offsets.
func (r *Repo) GroupChunks(ctx context.Context, groupID int64) ([]GroupChunk, error) {
	rows, err := r.pool.Query(ctx, `
SELECT blob_id, idx, group_offset, stored_size, ciphertext_sha256
FROM chunks
WHERE group_id = $1
ORDER BY group_offset`, groupID)
	if err != nil {
		return nil, fmt.Errorf("select group chunks: %w", err)
	}
	defer rows.Close()
	var out []GroupChunk
	for rows.Next() {
		var c GroupChunk
		if err := rows.Scan(&c.BlobID, &c.Index, &c.Offset, &c.Size, &c.CiphertextSHA256); err != nil {
			return nil, fmt.Errorf("scan group chunk: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read group chunks: %w", err)
	}
	return out, nil
}

// AddReplica records a new file of a group in the state ok, stored for the
// given copy pool. It reports false and records nothing when no chunk refers
// to the group any more, because the purge may have removed it meanwhile.
func (r *Repo) AddReplica(ctx context.Context, groupID int64, pool string, l Location) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
WITH added AS (
    INSERT INTO stored_files (group_id, bot_id, chat_id, message_id, file_id, file_unique_id, pool, state)
    SELECT $1, $2, $3, $4, $5, $6, $7, 'ok'
    WHERE EXISTS (SELECT 1 FROM chunks WHERE group_id = $1)
    RETURNING group_id
)
UPDATE file_groups SET availability_dirty = true WHERE id IN (SELECT group_id FROM added)`,
		groupID, l.BotID, l.ChatID, l.MessageID, l.FileID, l.FileUniqueID, pool)
	if err != nil {
		return false, fmt.Errorf("insert replica: %w", err)
	}
	r.dirty()
	return tag.RowsAffected() == 1, nil
}

// DeleteStoredFile removes the row of one stored file.
func (r *Repo) DeleteStoredFile(ctx context.Context, fileID int64) error {
	if _, err := r.pool.Exec(ctx, `
WITH removed AS (DELETE FROM stored_files WHERE id = $1 RETURNING group_id)
UPDATE file_groups SET availability_dirty = true WHERE id IN (SELECT group_id FROM removed)`, fileID); err != nil {
		return fmt.Errorf("delete stored file: %w", err)
	}
	r.dirty()
	return nil
}
