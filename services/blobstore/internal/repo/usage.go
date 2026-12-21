package repo

import (
	"context"
	"fmt"
)

// UsageRow counts the ok stored files of one bot and chat.
type UsageRow struct {
	BotID  int64
	ChatID int64
	Files  int64
	// Bytes is the sum of the sizes of the groups of these files.
	Bytes int64
	// PendingGroups is the number of groups of these files that miss a requirement.
	PendingGroups int64
}

// Usage is where the stored files are and how much repair is waiting.
type Usage struct {
	Files []UsageRow
	// BadFiles is the number of stored files in the state bad.
	BadFiles int64
	// GroupsPendingRepair is the number of groups with a repair schedule.
	GroupsPendingRepair int64
}

// Usage counts the ok stored files per bot and chat with their groups that miss a requirement of need, the bad
// files and the groups waiting for repair.
func (r *Repo) Usage(ctx context.Context, need Requirements) (Usage, error) {
	rows, err := r.pool.Query(ctx, `
WITH missing AS (
    SELECT g.id
    FROM file_groups g
    WHERE EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
      AND `+missingRequirement+`
)
SELECT s.bot_id, s.chat_id, count(*), COALESCE(sum(g.size), 0)::bigint, count(DISTINCT m.id)
FROM stored_files s
JOIN file_groups g ON g.id = s.group_id
LEFT JOIN missing m ON m.id = g.id
WHERE s.state = 'ok'
GROUP BY s.bot_id, s.chat_id
ORDER BY s.bot_id, s.chat_id`, need.args()...)
	if err != nil {
		return Usage{}, fmt.Errorf("select usage: %w", err)
	}
	defer rows.Close()
	u := Usage{Files: []UsageRow{}}
	for rows.Next() {
		var row UsageRow
		if err := rows.Scan(&row.BotID, &row.ChatID, &row.Files, &row.Bytes, &row.PendingGroups); err != nil {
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
