package repo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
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

// NamespaceUsage counts the file groups of live blobs that one namespace applies to.
type NamespaceUsage struct {
	// Bucket is empty for the default namespace.
	Bucket string
	Groups int64
	// MissingCopy counts the groups that miss a requirement.
	MissingCopy int64
	// Hidden counts the groups without an ok file in a chat of the namespace.
	Hidden int64
}

// Usage is where the stored files are and how much repair is waiting.
type Usage struct {
	Files []UsageRow
	// Namespaces holds every namespace, the default one first.
	Namespaces []NamespaceUsage
	// BadFiles is the number of stored files in the state bad.
	BadFiles int64
	// GroupsPendingRepair is the number of groups with a repair schedule.
	GroupsPendingRepair int64
}

// Usage counts the ok stored files per bot and chat with their groups that miss a requirement of need, the
// groups of every namespace, the bad files and the groups waiting for repair.
func (r *Repo) Usage(ctx context.Context, need Requirements) (Usage, error) {
	rows, err := r.pool.Query(ctx, `
WITH missing AS (
    SELECT g.id
    FROM file_groups g
    WHERE `+liveGroup+`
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
	if u.Namespaces, err = r.namespaceUsage(ctx, need); err != nil {
		return Usage{}, err
	}
	if err := r.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM stored_files WHERE state = 'bad'),
       (SELECT count(*) FROM file_groups WHERE repair_due_at IS NOT NULL)`).
		Scan(&u.BadFiles, &u.GroupsPendingRepair); err != nil {
		return Usage{}, fmt.Errorf("select repair counts: %w", err)
	}
	return u, nil
}

func (r *Repo) namespaceUsage(ctx context.Context, need Requirements) ([]NamespaceUsage, error) {
	return collect(ctx, r, "namespace usage", func(rows pgx.Rows, u *NamespaceUsage) error {
		return rows.Scan(&u.Bucket, &u.Groups, &u.MissingCopy, &u.Hidden)
	}, `
WITH live AS (
    SELECT g.id, `+namespaceOfGroup+` AS namespace_id, `+missingRequirement+` AS missing
    FROM file_groups g
    WHERE `+liveGroup+`
), judged AS (
    SELECT l.id, l.namespace_id, l.missing, NOT EXISTS (
        SELECT 1 FROM stored_files s JOIN namespace_chats nc ON nc.chat_id = s.chat_id
        WHERE s.group_id = l.id AND s.state = 'ok' AND nc.namespace_id = l.namespace_id) AS hidden
    FROM live l
)
SELECT COALESCE(n.bucket, ''), count(j.id), count(*) FILTER (WHERE j.missing), count(*) FILTER (WHERE j.hidden)
FROM namespaces n LEFT JOIN judged j ON j.namespace_id = n.id
GROUP BY n.id
ORDER BY n.bucket NULLS FIRST`, need.args()...)
}
