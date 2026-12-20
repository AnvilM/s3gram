package repo

import (
	"context"
	"fmt"
)

// UsageRow counts the ok stored files of one bot, chat and copy pool.
type UsageRow struct {
	BotID  int64
	ChatID int64
	Pool   string
	Files  int64
	// Bytes is the sum of the sizes of the groups of these files.
	Bytes int64
}

// Usage is where the stored files are and how much repair is waiting.
type Usage struct {
	Files []UsageRow
	// BadFiles is the number of stored files in the state bad.
	BadFiles int64
	// GroupsPendingRepair is the number of groups with a repair schedule.
	GroupsPendingRepair int64
}

// Usage counts the ok stored files per bot, chat and pool, the bad files and the groups waiting for repair.
func (r *Repo) Usage(ctx context.Context) (Usage, error) {
	rows, err := r.pool.Query(ctx, `
SELECT s.bot_id, s.chat_id, s.pool, count(*), COALESCE(sum(g.size), 0)::bigint
FROM stored_files s
JOIN file_groups g ON g.id = s.group_id
WHERE s.state = 'ok'
GROUP BY s.bot_id, s.chat_id, s.pool
ORDER BY s.bot_id, s.chat_id, s.pool`)
	if err != nil {
		return Usage{}, fmt.Errorf("select usage: %w", err)
	}
	defer rows.Close()
	u := Usage{Files: []UsageRow{}}
	for rows.Next() {
		var row UsageRow
		if err := rows.Scan(&row.BotID, &row.ChatID, &row.Pool, &row.Files, &row.Bytes); err != nil {
			return Usage{}, fmt.Errorf("scan usage: %w", err)
		}
		u.Files = append(u.Files, row)
	}
	if err := rows.Err(); err != nil {
		return Usage{}, fmt.Errorf("read usage: %w", err)
	}
	rows.Close()
	if err := r.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM stored_files WHERE state = 'bad'),
       (SELECT count(*) FROM file_groups WHERE repair_due_at IS NOT NULL)`).
		Scan(&u.BadFiles, &u.GroupsPendingRepair); err != nil {
		return Usage{}, fmt.Errorf("select repair counts: %w", err)
	}
	return u, nil
}
