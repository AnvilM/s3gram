package repo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// BlobCount counts the blobs of one state and availability.
type BlobCount struct {
	State        string
	Availability string
	Count        int64
	// Bytes is the sum of the plaintext sizes; a blob without a size adds nothing.
	Bytes int64
}

// FileCount counts the stored files of one bot, chat and state.
type FileCount struct {
	BotID  int64
	ChatID int64
	State  string
	Count  int64
	// Bytes is the sum of the sizes of the groups of these files.
	Bytes int64
}

// CopyCounts counts the groups that a live blob refers to by the number of chats that hold a usable file of them.
type CopyCounts struct {
	Zero, One, Two, More int64
}

// ChatCopies describes what one storage chat of the placement holds and misses.
type ChatCopies struct {
	ChatID int64
	// Bytes is the sum of the sizes of the groups with an ok file in the chat.
	Bytes int64
	// MissingGroups counts the groups of live blobs without a usable file in the chat.
	MissingGroups int64
}

// RepairCounts describes the repair schedule of the groups that a chunk refers to.
type RepairCounts struct {
	DueNow    int64
	Scheduled int64
	// OldestDueSeconds is how long the longest due group has been due; nil when none is due.
	OldestDueSeconds *float64
}

// PurgeCounts describes the groups that no chunk refers to.
type PurgeCounts struct {
	Waiting int64
	Failed  int64
}

// PackCounts describes the packs that a chunk of a blob that is not deleted refers to.
type PackCounts struct {
	Packs  int64
	Chunks int64
	// Bytes is the sum of the sizes of the packs, LiveBytes the part that such chunks take.
	Bytes     int64
	LiveBytes int64
}

// ByteTotals are the sizes of the data that is kept.
type ByteTotals struct {
	// Plaintext and Stored are sums over the chunks.
	Plaintext int64
	Stored    int64
	// Physical is the sum over the groups of the group size times its number of stored files.
	Physical int64
}

// QueueAge is the size of a queue table and the age of its oldest row.
type QueueAge struct {
	Rows int64
	// OldestSeconds is nil when the table is empty.
	OldestSeconds *float64
}

// collect runs a query and reads every row with scan.
func collect[T any](ctx context.Context, r *Repo, what string, scan func(pgx.Rows, *T) error, query string, args ...any) ([]T, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("select %s: %w", what, err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var item T
		if err := scan(rows, &item); err != nil {
			return nil, fmt.Errorf("scan %s: %w", what, err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	return out, nil
}

// BlobCounts counts the blobs by state and availability.
func (r *Repo) BlobCounts(ctx context.Context) ([]BlobCount, error) {
	return collect(ctx, r, "blob counts", func(rows pgx.Rows, c *BlobCount) error {
		return rows.Scan(&c.State, &c.Availability, &c.Count, &c.Bytes)
	}, `
SELECT state, availability, count(*), COALESCE(sum(plaintext_size), 0)::bigint
FROM blobs GROUP BY state, availability ORDER BY state, availability`)
}

// FileFilter narrows a count of stored files; a nil id and an empty state match everything.
type FileFilter struct {
	BotID  *int64
	ChatID *int64
	State  string
}

// FileCounts counts the stored files that match the filter by bot, chat and state.
func (r *Repo) FileCounts(ctx context.Context, f FileFilter) ([]FileCount, error) {
	return collect(ctx, r, "file counts", func(rows pgx.Rows, c *FileCount) error {
		return rows.Scan(&c.BotID, &c.ChatID, &c.State, &c.Count, &c.Bytes)
	}, `
SELECT s.bot_id, s.chat_id, s.state, count(*), COALESCE(sum(g.size), 0)::bigint
FROM stored_files s JOIN file_groups g ON g.id = s.group_id
WHERE ($1::bigint IS NULL OR s.bot_id = $1) AND ($2::bigint IS NULL OR s.chat_id = $2) AND ($3::text = '' OR s.state = $3)
GROUP BY s.bot_id, s.chat_id, s.state ORDER BY s.bot_id, s.chat_id, s.state`, f.BotID, f.ChatID, f.State)
}

// CopyCounts counts the groups that a live blob refers to by the number of chats that hold a usable file of them.
// A nil need means the pool health is not known: every ok file in a chat of the placement is usable.
func (r *Repo) CopyCounts(ctx context.Context, need *Requirements) (CopyCounts, error) {
	var bots, chats []int64
	if need != nil {
		bots, chats = need.LiveBots, need.LiveChats
	}
	var c CopyCounts
	// INV BLB-20
	err := r.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE copies = 0), count(*) FILTER (WHERE copies = 1),
       count(*) FILTER (WHERE copies = 2), count(*) FILTER (WHERE copies >= 3)
FROM (
    SELECT (SELECT count(DISTINCT s.chat_id) FROM stored_files s
            WHERE s.group_id = g.id AND s.state = 'ok'
              AND s.chat_id IN (SELECT chat_id FROM placement_chats)
              AND ($1::bigint[] IS NULL OR s.bot_id = ANY($1))
              AND ($2::bigint[] IS NULL OR s.chat_id = ANY($2))) AS copies
    FROM file_groups g
    WHERE `+liveGroup+`
) counted`, bots, chats).Scan(&c.Zero, &c.One, &c.Two, &c.More)
	if err != nil {
		return CopyCounts{}, fmt.Errorf("count copies of groups: %w", err)
	}
	return c, nil
}

// ChatCopies sums up every storage chat of need, ordered by chat id.
func (r *Repo) ChatCopies(ctx context.Context, need Requirements) ([]ChatCopies, error) {
	return collect(ctx, r, "chat copies", func(rows pgx.Rows, c *ChatCopies) error {
		return rows.Scan(&c.ChatID, &c.Bytes, &c.MissingGroups)
	}, `
WITH live AS (SELECT g.id FROM file_groups g WHERE `+liveGroup+`)
SELECT pc.chat_id,
       (SELECT COALESCE(sum(g.size), 0)::bigint FROM file_groups g
        WHERE EXISTS (SELECT 1 FROM stored_files s
                      WHERE s.group_id = g.id AND s.chat_id = pc.chat_id AND s.state = 'ok')),
       (SELECT count(*) FROM live l
        WHERE NOT EXISTS (SELECT 1 FROM stored_files s
                          WHERE s.group_id = l.id AND s.chat_id = pc.chat_id AND s.state = 'ok'
                            AND s.bot_id = ANY($2::bigint[]) AND s.chat_id = ANY($3::bigint[])))
FROM unnest($1::bigint[]) AS pc(chat_id)
ORDER BY pc.chat_id`, need.args()...)
}

// MissingGroups counts the groups that a live blob refers to and that miss a requirement of need: all of them, and
// those among them that are not scheduled for repair.
func (r *Repo) MissingGroups(ctx context.Context, need Requirements) (missing, parked int64, err error) {
	err = r.pool.QueryRow(ctx, `
SELECT count(*), count(*) FILTER (WHERE g.repair_due_at IS NULL)
FROM file_groups g
WHERE `+liveGroup+`
  AND `+missingRequirement, need.args()...).Scan(&missing, &parked)
	if err != nil {
		return 0, 0, fmt.Errorf("count groups that miss a requirement: %w", err)
	}
	return missing, parked, nil
}

// RepairCounts counts the groups that are due for repair and those scheduled for later.
func (r *Repo) RepairCounts(ctx context.Context) (RepairCounts, error) {
	var c RepairCounts
	err := r.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE g.repair_due_at <= now()), count(*) FILTER (WHERE g.repair_due_at > now()),
       EXTRACT(EPOCH FROM now() - min(g.repair_due_at) FILTER (WHERE g.repair_due_at <= now()))::float8
FROM file_groups g
WHERE g.repair_due_at IS NOT NULL AND `+liveGroup).
		Scan(&c.DueNow, &c.Scheduled, &c.OldestDueSeconds)
	if err != nil {
		return RepairCounts{}, fmt.Errorf("count groups of the repair schedule: %w", err)
	}
	return c, nil
}

// PurgeCounts counts the groups that wait for the purge and those among them whose purge failed.
func (r *Repo) PurgeCounts(ctx context.Context) (PurgeCounts, error) {
	var c PurgeCounts
	err := r.pool.QueryRow(ctx, `
SELECT count(*), count(*) FILTER (WHERE g.purge_attempts > 0)
FROM file_groups g
WHERE NOT EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)`).Scan(&c.Waiting, &c.Failed)
	if err != nil {
		return PurgeCounts{}, fmt.Errorf("count groups of the purge: %w", err)
	}
	return c, nil
}

// PackCounts sums up the live packs.
func (r *Repo) PackCounts(ctx context.Context) (PackCounts, error) {
	var c PackCounts
	err := r.pool.QueryRow(ctx, `
SELECT count(*), COALESCE(sum(live.chunks), 0)::bigint, COALESCE(sum(g.size), 0)::bigint,
       COALESCE(sum(live.bytes), 0)::bigint
FROM file_groups g
JOIN (
    SELECT c.group_id, count(*) AS chunks, sum(c.stored_size) AS bytes
    FROM chunks c JOIN blobs b ON b.id = c.blob_id
    WHERE b.state <> 'deleted'
    GROUP BY c.group_id
) live ON live.group_id = g.id
WHERE g.packed`).Scan(&c.Packs, &c.Chunks, &c.Bytes, &c.LiveBytes)
	if err != nil {
		return PackCounts{}, fmt.Errorf("sum up packs: %w", err)
	}
	return c, nil
}

// ByteTotals sums up the sizes of the data that is kept.
func (r *Repo) ByteTotals(ctx context.Context) (ByteTotals, error) {
	var t ByteTotals
	err := r.pool.QueryRow(ctx, `
SELECT (SELECT COALESCE(sum(plaintext_size), 0)::bigint FROM chunks),
       (SELECT COALESCE(sum(stored_size), 0)::bigint FROM chunks),
       (SELECT COALESCE(sum(g.size), 0)::bigint FROM stored_files s JOIN file_groups g ON g.id = s.group_id)`).
		Scan(&t.Plaintext, &t.Stored, &t.Physical)
	if err != nil {
		return ByteTotals{}, fmt.Errorf("sum up bytes: %w", err)
	}
	return t, nil
}

// EventOutbox reads the number of unsent events and the age of the oldest one.
func (r *Repo) EventOutbox(ctx context.Context) (QueueAge, error) {
	var out QueueAge
	if err := r.pool.QueryRow(ctx, `SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM event_outbox`).
		Scan(&out.Rows, &out.OldestSeconds); err != nil {
		return QueueAge{}, fmt.Errorf("select event outbox: %w", err)
	}
	return out, nil
}

// PendingGroups counts, for the ok stored files of one bot and chat, the groups that miss a requirement.
type PendingGroups struct {
	BotID         int64
	ChatID        int64
	PendingGroups int64
}

// PendingGroups counts per bot and chat with an ok file the groups of these files that miss a requirement of need.
func (r *Repo) PendingGroups(ctx context.Context, need Requirements) ([]PendingGroups, error) {
	return collect(ctx, r, "pending groups", func(rows pgx.Rows, p *PendingGroups) error {
		return rows.Scan(&p.BotID, &p.ChatID, &p.PendingGroups)
	}, `
WITH missing AS (
    SELECT g.id
    FROM file_groups g
    WHERE `+liveGroup+`
      AND `+missingRequirement+`
)
SELECT s.bot_id, s.chat_id, count(DISTINCT m.id)
FROM stored_files s
LEFT JOIN missing m ON m.id = s.group_id
WHERE s.state = 'ok'
GROUP BY s.bot_id, s.chat_id
ORDER BY s.bot_id, s.chat_id`, need.args()...)
}
