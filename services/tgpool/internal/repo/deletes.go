package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"project/tgpool/internal/driver"
)

// States of a pending deletion.
const (
	// DeletePending is tried when it is due.
	DeletePending = "pending"
	// DeleteParked waits for a bot that can act in the chat.
	DeleteParked = "parked"
	// DeleteFailed was refused by Telegram for good.
	DeleteFailed = "failed"
)

// PendingDelete is a claimed row of pending_deletes.
type PendingDelete struct {
	ID        int64
	BotID     int64
	ChatID    int64
	MessageID int64
	Attempts  int
}

// InsertPendingDelete records a message to delete. A message that is recorded already stays as it is.
func (r *Repo) InsertPendingDelete(ctx context.Context, botID, chatID, messageID int64) error {
	if _, err := r.db.Exec(ctx, `
INSERT INTO pending_deletes (bot_id, chat_id, message_id) VALUES ($1, $2, $3)
ON CONFLICT (chat_id, message_id) DO NOTHING`, botID, chatID, messageID); err != nil {
		return fmt.Errorf("insert pending delete: %w", err)
	}
	return nil
}

// ClaimDelete takes the pending row that has been due longest and pushes its due time forward by the lease, so
// that no transaction is open while Telegram is called. ok is false when no row is due.
func (r *Repo) ClaimDelete(ctx context.Context, lease time.Duration) (d PendingDelete, ok bool, err error) {
	err = r.db.QueryRow(ctx, `
WITH picked AS (
    SELECT id FROM pending_deletes
    WHERE state = 'pending' AND next_attempt_at <= now()
    ORDER BY next_attempt_at, id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE pending_deletes p SET next_attempt_at = now() + make_interval(secs => $1)
FROM picked
WHERE p.id = picked.id
RETURNING p.id, p.bot_id, p.chat_id, p.message_id, p.attempts`, lease.Seconds()).
		Scan(&d.ID, &d.BotID, &d.ChatID, &d.MessageID, &d.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return PendingDelete{}, false, nil
	}
	if err != nil {
		return PendingDelete{}, false, fmt.Errorf("claim pending delete: %w", err)
	}
	return d, true, nil
}

// NextDelete returns the time until the earliest pending row is due, which is not above zero when one is due
// already. ok is false when there is no pending row.
func (r *Repo) NextDelete(ctx context.Context) (wait time.Duration, ok bool, err error) {
	var seconds *float64
	if err := r.db.QueryRow(ctx, `
SELECT EXTRACT(EPOCH FROM min(next_attempt_at) - now())::float8
FROM pending_deletes WHERE state = 'pending'`).Scan(&seconds); err != nil {
		return 0, false, fmt.Errorf("select next pending delete: %w", err)
	}
	if seconds == nil {
		return 0, false, nil
	}
	return time.Duration(*seconds * float64(time.Second)), true, nil
}

// RemoveDelete removes the row of a deletion that is done.
func (r *Repo) RemoveDelete(ctx context.Context, id int64) error {
	if _, err := r.db.Exec(ctx, `DELETE FROM pending_deletes WHERE id = $1`, id); err != nil {
		return fmt.Errorf("remove pending delete: %w", err)
	}
	return nil
}

// PostponeDelete makes a row due again after wait.
func (r *Repo) PostponeDelete(ctx context.Context, id int64, wait time.Duration, attempts int, lastError string) error {
	if _, err := r.db.Exec(ctx, `
UPDATE pending_deletes SET next_attempt_at = now() + make_interval(secs => $2), attempts = $3, last_error = $4
WHERE id = $1`, id, wait.Seconds(), attempts, lastError); err != nil {
		return fmt.Errorf("postpone pending delete: %w", err)
	}
	return nil
}

// StopDelete sets a row parked or failed; it is not tried while it stays so.
func (r *Repo) StopDelete(ctx context.Context, id int64, state, lastError string) error {
	if _, err := r.db.Exec(ctx, `UPDATE pending_deletes SET state = $2, last_error = $3 WHERE id = $1`,
		id, state, lastError); err != nil {
		return fmt.Errorf("stop pending delete: %w", err)
	}
	return nil
}

// ParkedPairs returns the (bot, chat) pairs that have parked rows.
func (r *Repo) ParkedPairs(ctx context.Context) ([]driver.Pair, error) {
	rows, err := r.db.Query(ctx, `SELECT DISTINCT bot_id, chat_id FROM pending_deletes WHERE state = 'parked'`)
	if err != nil {
		return nil, fmt.Errorf("select parked deletes: %w", err)
	}
	defer rows.Close()
	var out []driver.Pair
	for rows.Next() {
		var p driver.Pair
		if err := rows.Scan(&p.BotID, &p.ChatID); err != nil {
			return nil, fmt.Errorf("scan parked delete: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read parked deletes: %w", err)
	}
	return out, nil
}

// UnparkDeletes makes the parked rows of a pair pending and due now.
func (r *Repo) UnparkDeletes(ctx context.Context, p driver.Pair) error {
	if _, err := r.db.Exec(ctx, `
UPDATE pending_deletes SET state = 'pending', next_attempt_at = now()
WHERE state = 'parked' AND bot_id = $1 AND chat_id = $2`, p.BotID, p.ChatID); err != nil {
		return fmt.Errorf("unpark deletes: %w", err)
	}
	return nil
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

// ErrorCount is how many failed rows of the deletion queue carry one last error.
type ErrorCount struct {
	Error string
	Count int64
}

// topErrorsLimit bounds the list of TopDeleteErrors.
const topErrorsLimit = 20

// CountDeletes returns the number of rows of every state that has rows.
func (r *Repo) CountDeletes(ctx context.Context) (map[string]int64, error) {
	rows, err := r.db.Query(ctx, `SELECT state, count(*) FROM pending_deletes GROUP BY state`)
	if err != nil {
		return nil, fmt.Errorf("count pending deletes: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var state string
		var count int64
		if err := rows.Scan(&state, &count); err != nil {
			return nil, fmt.Errorf("scan count of pending deletes: %w", err)
		}
		out[state] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read counts of pending deletes: %w", err)
	}
	return out, nil
}

// TopDeleteErrors returns the most frequent last errors of failed rows, the most frequent first.
func (r *Repo) TopDeleteErrors(ctx context.Context) ([]ErrorCount, error) {
	rows, err := r.db.Query(ctx, `
SELECT last_error, count(*) FROM pending_deletes WHERE state = 'failed' AND last_error <> ''
GROUP BY last_error ORDER BY count(*) DESC, last_error LIMIT $1`, topErrorsLimit)
	if err != nil {
		return nil, fmt.Errorf("count last errors of pending deletes: %w", err)
	}
	defer rows.Close()
	var out []ErrorCount
	for rows.Next() {
		var e ErrorCount
		if err := rows.Scan(&e.Error, &e.Count); err != nil {
			return nil, fmt.Errorf("scan last error of pending deletes: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read last errors of pending deletes: %w", err)
	}
	return out, nil
}

// DeleteQueue returns the age of the oldest row that is still waiting, that is not failed, nil when no row is
// waiting, and the attempts of all rows of the deletion queue.
func (r *Repo) DeleteQueue(ctx context.Context) (oldestSeconds *float64, attempts int64, err error) {
	if err := r.db.QueryRow(ctx, `
SELECT EXTRACT(EPOCH FROM now() - min(created_at) FILTER (WHERE state <> 'failed'))::float8,
       coalesce(sum(attempts), 0)::bigint
FROM pending_deletes`).
		Scan(&oldestSeconds, &attempts); err != nil {
		return nil, 0, fmt.Errorf("select the deletion queue: %w", err)
	}
	return oldestSeconds, attempts, nil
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
