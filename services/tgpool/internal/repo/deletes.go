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

// CountFailedDeletes returns the number of failed rows.
func (r *Repo) CountFailedDeletes(ctx context.Context) (int64, error) {
	var n int64
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM pending_deletes WHERE state = 'failed'`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count failed deletes: %w", err)
	}
	return n, nil
}
