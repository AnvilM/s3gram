package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Group is a row of file_groups.
type Group struct {
	ID     int64
	Bucket string
	Size   int64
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

// ClaimRepair takes up to limit groups that are due for repair and that a live blob still refers to, and pushes
// their due time forward by the lease, so that no other worker takes them while they are repaired. A group
// that is not finished within the lease becomes due again.
func (r *Repo) ClaimRepair(ctx context.Context, limit int, lease time.Duration) ([]ClaimedGroup, error) {
	rows, err := r.pool.Query(ctx, `
WITH picked AS (
    SELECT g.id
    FROM file_groups g
    WHERE g.repair_due_at <= now()
      AND `+liveGroup+`
    ORDER BY g.repair_due_at, g.id
    LIMIT $1
    FOR UPDATE OF g SKIP LOCKED
)
UPDATE file_groups g SET repair_due_at = now() + make_interval(secs => $2)
FROM picked
WHERE g.id = picked.id
RETURNING g.id, g.bucket, g.size, g.repair_due_at`, limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("claim groups for repair: %w", err)
	}
	defer rows.Close()
	var out []ClaimedGroup
	for rows.Next() {
		var c ClaimedGroup
		if err := rows.Scan(&c.ID, &c.Bucket, &c.Size, &c.Lease); err != nil {
			return nil, fmt.Errorf("scan claimed group: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read claimed groups: %w", err)
	}
	return out, nil
}

// NextRepair returns the time until the earliest group of a live blob is due for repair, zero when one is due
// already. ok is false when none is scheduled.
func (r *Repo) NextRepair(ctx context.Context) (time.Duration, bool, error) {
	return r.untilDue(ctx, `
SELECT EXTRACT(EPOCH FROM min(g.repair_due_at) - now())::float8
FROM file_groups g
WHERE g.repair_due_at IS NOT NULL AND `+liveGroup)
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

// Requirements is what the pool health says about the registry; together with the namespaces it decides which
// copies a file group needs. A group needs a readable file in every storage chat of the namespace of its bucket.
// Every slice is non-nil.
type Requirements struct {
	// StorageChats are the registered chats of the type storage.
	StorageChats []int64
	// LiveBots and LiveChats are the registered bots and chats that are not dead.
	LiveBots  []int64
	LiveChats []int64
}

func (q Requirements) args() []any {
	return []any{q.StorageChats, q.LiveBots, q.LiveChats}
}

// namespaceOfGroup is the id of the namespace of a group g: that of its bucket, else the default one.
const namespaceOfGroup = `COALESCE((SELECT n.id FROM namespaces n WHERE n.bucket = g.bucket),
             (SELECT n.id FROM namespaces n WHERE n.bucket IS NULL))`

// liveGroup is true for a group g that a chunk of a blob that is not deleted refers to.
const liveGroup = `EXISTS (SELECT 1 FROM chunks c JOIN blobs b ON b.id = c.blob_id
                     WHERE c.group_id = g.id AND b.state <> 'deleted')`

// missingRequirement is true for a group g that misses a requirement; its parameters are Requirements.args.
const missingRequirement = `EXISTS (
    SELECT 1 FROM namespace_chats nc
    WHERE nc.namespace_id = ` + namespaceOfGroup + `
      AND nc.chat_id = ANY($1::bigint[])
      AND NOT EXISTS (
          SELECT 1 FROM stored_files s WHERE s.group_id = g.id AND s.state = 'ok' AND s.chat_id = nc.chat_id
            AND s.bot_id = ANY($2::bigint[]) AND s.chat_id = ANY($3::bigint[])))`

// UnparkGroups makes due every group that is not scheduled, that a live blob refers to and that misses a
// requirement. It returns the number of groups it made due.
func (r *Repo) UnparkGroups(ctx context.Context, need Requirements) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
UPDATE file_groups g SET repair_due_at = now()
WHERE g.repair_due_at IS NULL
  AND `+liveGroup+`
  AND `+missingRequirement, need.args()...)
	if err != nil {
		return 0, fmt.Errorf("unpark groups: %w", err)
	}
	if tag.RowsAffected() > 0 {
		r.due()
	}
	return tag.RowsAffected(), nil
}

// GroupLive reports whether a chunk of a blob that is not deleted refers to the group.
func (r *Repo) GroupLive(ctx context.Context, groupID int64) (bool, error) {
	var live bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM file_groups g WHERE g.id = $1 AND `+liveGroup+`)`,
		groupID).Scan(&live); err != nil {
		return false, fmt.Errorf("select group chunks: %w", err)
	}
	return live, nil
}

// Replica is the outcome of AddReplica.
type Replica struct {
	// OK is false when nothing was recorded, because no live blob refers to the group any more.
	OK bool
	// FileID is the id of the row of the copy.
	FileID int64
	// First marks the first copy that the group got besides the file it was created with; Lag is then the time
	// since the creation of the group.
	First bool
	Lag   time.Duration
}

// AddReplica records a new file of a group in the state ok. It records nothing when no live blob refers to the
// group any more, because its blobs may have been deleted meanwhile.
func (r *Repo) AddReplica(ctx context.Context, groupID int64, l Location) (Replica, error) {
	// now() is the time of the transaction, so first_copy_at equals it only when this statement set it.
	var first bool
	var lagSeconds float64
	var fileID int64
	err := r.pool.QueryRow(ctx, `
WITH added AS (
    INSERT INTO stored_files (group_id, bot_id, chat_id, message_id, file_id, file_unique_id, state)
    SELECT $1, $2, $3, $4, $5, $6, 'ok'
    WHERE EXISTS (SELECT 1 FROM file_groups g WHERE g.id = $1 AND `+liveGroup+`)
    RETURNING id, group_id
)
UPDATE file_groups g SET availability_dirty = true, first_copy_at = COALESCE(g.first_copy_at, now())
WHERE g.id IN (SELECT group_id FROM added)
RETURNING g.first_copy_at = now(), EXTRACT(EPOCH FROM now() - g.created_at)::float8, (SELECT id FROM added)`,
		groupID, l.BotID, l.ChatID, l.MessageID, l.FileID, l.FileUniqueID).Scan(&first, &lagSeconds, &fileID)
	if errors.Is(err, pgx.ErrNoRows) {
		r.dirty()
		return Replica{}, nil
	}
	if err != nil {
		return Replica{}, fmt.Errorf("insert replica: %w", err)
	}
	r.dirty()
	return Replica{OK: true, FileID: fileID, First: first, Lag: time.Duration(lagSeconds * float64(time.Second))}, nil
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
