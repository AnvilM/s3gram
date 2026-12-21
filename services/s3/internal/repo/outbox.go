package repo

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// OutboxRow is a pending cleanup. Payload holds the fields of the kind.
type OutboxRow struct {
	ID       int64
	Kind     string
	Payload  map[string]string
	Attempts int
}

// InsertIntent records that a blob with the id is about to be written. It is committed on its own.
func (r *Repo) InsertIntent(ctx context.Context, blobID uuid.UUID) error {
	if _, err := r.pool.Exec(ctx, `INSERT INTO upload_intents (blob_id) VALUES ($1)`, blobID); err != nil {
		return fmt.Errorf("insert intent: %w", err)
	}
	return nil
}

// StaleIntents returns the blob ids of up to limit intents older than age, oldest first.
func (r *Repo) StaleIntents(ctx context.Context, age time.Duration, limit int) ([]uuid.UUID, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT blob_id FROM upload_intents
		 WHERE created_at < now() - make_interval(secs => $1::double precision)
		 ORDER BY created_at LIMIT $2`, age.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("select stale intents: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan intent: %w", err)
		}
		out = append(out, uuid.UUID(id.Bytes))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read intents: %w", err)
	}
	return out, nil
}

// NextStaleIntent returns the time until the oldest intent reaches age, zero when it has already. ok is false
// when there is no intent.
func (r *Repo) NextStaleIntent(ctx context.Context, age time.Duration) (wait time.Duration, ok bool, err error) {
	return r.untilOldest(ctx,
		`SELECT EXTRACT(EPOCH FROM min(created_at) + make_interval(secs => $1::double precision) - now())::float8
		 FROM upload_intents`, age)
}

// untilOldest runs a query that yields the seconds until the oldest row of a table reaches age, or NULL for an
// empty table.
func (r *Repo) untilOldest(ctx context.Context, query string, age time.Duration) (time.Duration, bool, error) {
	var seconds *float64
	if err := r.pool.QueryRow(ctx, query, age.Seconds()).Scan(&seconds); err != nil {
		return 0, false, fmt.Errorf("select next expiry: %w", err)
	}
	if seconds == nil {
		return 0, false, nil
	}
	return max(time.Duration(*seconds*float64(time.Second)), 0), true, nil
}

// DeleteIntent removes a stale upload intent outside a transaction, with the state of its blob when nothing
// references the blob.
func (r *Repo) DeleteIntent(ctx context.Context, blobID uuid.UUID) error {
	if _, err := r.pool.Exec(ctx, `
WITH dropped AS (DELETE FROM upload_intents WHERE blob_id = $1 RETURNING blob_id)
DELETE FROM blob_states
WHERE blob_id IN (SELECT blob_id FROM dropped)
  AND NOT EXISTS (SELECT 1 FROM blob_refs WHERE blob_id = $1)`, blobID); err != nil {
		return fmt.Errorf("delete intent: %w", err)
	}
	return nil
}

// DueOutbox returns up to limit outbox rows whose next attempt time has come, oldest first.
func (r *Repo) DueOutbox(ctx context.Context, limit int) ([]OutboxRow, error) {
	return r.queryOutbox(ctx,
		`SELECT id, kind, payload, attempts FROM outbox WHERE next_attempt_at <= now() ORDER BY id LIMIT $1`, limit)
}

// NextOutbox returns the time until the earliest next attempt of a row, zero when one is due already. ok is
// false when the outbox is empty.
func (r *Repo) NextOutbox(ctx context.Context) (wait time.Duration, ok bool, err error) {
	var seconds *float64
	if err := r.pool.QueryRow(ctx,
		`SELECT EXTRACT(EPOCH FROM min(next_attempt_at) - now())::float8 FROM outbox`).Scan(&seconds); err != nil {
		return 0, false, fmt.Errorf("select next outbox row: %w", err)
	}
	if seconds == nil {
		return 0, false, nil
	}
	return max(time.Duration(*seconds*float64(time.Second)), 0), true, nil
}

// OutboxByIDs returns the outbox rows with the ids that still exist.
func (r *Repo) OutboxByIDs(ctx context.Context, ids []int64) ([]OutboxRow, error) {
	return r.queryOutbox(ctx,
		`SELECT id, kind, payload, attempts FROM outbox WHERE id = ANY($1::bigint[]) ORDER BY id`, ids)
}

func (r *Repo) queryOutbox(ctx context.Context, query string, arg any) ([]OutboxRow, error) {
	rows, err := r.pool.Query(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("select outbox: %w", err)
	}
	defer rows.Close()
	var out []OutboxRow
	for rows.Next() {
		var o OutboxRow
		if err := rows.Scan(&o.ID, &o.Kind, &o.Payload, &o.Attempts); err != nil {
			return nil, fmt.Errorf("scan outbox row: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read outbox: %w", err)
	}
	return out, nil
}

// CompleteOutbox removes a delivered outbox row.
func (r *Repo) CompleteOutbox(ctx context.Context, id int64) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM outbox WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete outbox row: %w", err)
	}
	return nil
}

// FailOutbox counts a failed attempt and postpones the next one by delay. A row that is gone was delivered.
func (r *Repo) FailOutbox(ctx context.Context, id int64, delay time.Duration) error {
	if _, err := r.pool.Exec(ctx,
		`UPDATE outbox SET attempts = attempts + 1,
		     next_attempt_at = now() + make_interval(secs => $2::double precision)
		 WHERE id = $1`, id, delay.Seconds()); err != nil {
		return fmt.Errorf("postpone outbox row: %w", err)
	}
	return nil
}
