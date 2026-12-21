package repo

import (
	"context"
	"fmt"
	"time"

	"project/tgpool/internal/platform/snapshot"
	"project/tgpool/internal/platform/stats"
)

// QueueAge is the size of a queue table and the age of its oldest row.
type QueueAge struct {
	Rows int64
	// OldestSeconds is nil when the table is empty.
	OldestSeconds *float64
}

// ErrorCount is how many pending deletions carry one last error.
type ErrorCount struct {
	Error string
	Count int64
}

// DeleteStats are the aggregates of pending_deletes.
type DeleteStats struct {
	// ByState counts the rows of every state that has rows.
	ByState  map[string]int64
	Age      QueueAge
	Attempts int64
	// TopErrors are the most frequent last errors, the most frequent first.
	TopErrors []ErrorCount
}

// DeleteRow is a row of pending_deletes.
type DeleteRow struct {
	ID            int64
	BotID         int64
	ChatID        int64
	MessageID     int64
	State         string
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
	CreatedAt     time.Time
}

// topErrorsLimit bounds the list of last errors of DeleteStats.
const topErrorsLimit = 20

// DeleteStats reads the aggregates of the deletion queue.
func (r *Repo) DeleteStats(ctx context.Context) (DeleteStats, error) {
	out := DeleteStats{ByState: map[string]int64{}, TopErrors: []ErrorCount{}}
	rows, err := r.db.Query(ctx, `SELECT state, count(*), coalesce(sum(attempts), 0)::bigint FROM pending_deletes GROUP BY state`)
	if err != nil {
		return DeleteStats{}, fmt.Errorf("count pending deletes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var count, attempts int64
		if err := rows.Scan(&state, &count, &attempts); err != nil {
			return DeleteStats{}, fmt.Errorf("scan count of pending deletes: %w", err)
		}
		out.ByState[state] = count
		out.Age.Rows += count
		out.Attempts += attempts
	}
	if err := rows.Err(); err != nil {
		return DeleteStats{}, fmt.Errorf("read counts of pending deletes: %w", err)
	}
	if err := r.db.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM pending_deletes`).
		Scan(&out.Age.OldestSeconds); err != nil {
		return DeleteStats{}, fmt.Errorf("select oldest pending delete: %w", err)
	}

	errorRows, err := r.db.Query(ctx, `
SELECT last_error, count(*) FROM pending_deletes WHERE last_error <> ''
GROUP BY last_error ORDER BY count(*) DESC, last_error LIMIT $1`, topErrorsLimit)
	if err != nil {
		return DeleteStats{}, fmt.Errorf("count last errors of pending deletes: %w", err)
	}
	defer errorRows.Close()
	for errorRows.Next() {
		var e ErrorCount
		if err := errorRows.Scan(&e.Error, &e.Count); err != nil {
			return DeleteStats{}, fmt.Errorf("scan last error of pending deletes: %w", err)
		}
		out.TopErrors = append(out.TopErrors, e)
	}
	if err := errorRows.Err(); err != nil {
		return DeleteStats{}, fmt.Errorf("read last errors of pending deletes: %w", err)
	}
	return out, nil
}

// ListDeletes returns up to limit rows of one state whose id is above after, in id order.
func (r *Repo) ListDeletes(ctx context.Context, state string, after int64, limit int) ([]DeleteRow, error) {
	rows, err := r.db.Query(ctx, `
SELECT id, bot_id, chat_id, message_id, state, attempts, next_attempt_at, last_error, created_at
FROM pending_deletes WHERE state = $1 AND id > $2 ORDER BY id LIMIT $3`, state, after, limit)
	if err != nil {
		return nil, fmt.Errorf("select pending deletes: %w", err)
	}
	defer rows.Close()
	var out []DeleteRow
	for rows.Next() {
		var d DeleteRow
		if err := rows.Scan(&d.ID, &d.BotID, &d.ChatID, &d.MessageID, &d.State, &d.Attempts, &d.NextAttemptAt,
			&d.LastError, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan pending delete: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read pending deletes: %w", err)
	}
	return out, nil
}

// EventOutboxStats reads the number of unsent events and the age of the oldest one.
func (r *Repo) EventOutboxStats(ctx context.Context) (QueueAge, error) {
	var out QueueAge
	if err := r.db.QueryRow(ctx, `SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM event_outbox`).
		Scan(&out.Rows, &out.OldestSeconds); err != nil {
		return QueueAge{}, fmt.Errorf("select event outbox statistics: %w", err)
	}
	return out, nil
}

// Series reads the history of one metric of the counters.
func (r *Repo) Series(ctx context.Context, metrics map[string]stats.Metric, q stats.Query) (stats.Answer, error) {
	return stats.Read(ctx, r.pool, metrics, q)
}

// Snapshots reads the history of one gauge of the samples.
func (r *Repo) Snapshots(ctx context.Context, q stats.Query) (stats.Answer, error) {
	return snapshot.Read(ctx, r.pool, q)
}
