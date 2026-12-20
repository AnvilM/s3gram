package repo

import (
	"context"
	"errors"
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

// DeleteIntent removes an upload intent outside a transaction.
func (r *Repo) DeleteIntent(ctx context.Context, blobID uuid.UUID) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM upload_intents WHERE blob_id = $1`, blobID); err != nil {
		return fmt.Errorf("delete intent: %w", err)
	}
	return nil
}

// DueOutbox returns up to limit outbox rows whose next attempt time has come, oldest first.
func (r *Repo) DueOutbox(ctx context.Context, limit int) ([]OutboxRow, error) {
	return r.queryOutbox(ctx,
		`SELECT id, kind, payload, attempts FROM outbox WHERE next_attempt_at <= now() ORDER BY id LIMIT $1`, limit)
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

// FailOutbox counts a failed attempt and postpones the next one by delay.
func (r *Repo) FailOutbox(ctx context.Context, id int64, delay time.Duration) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE outbox SET attempts = attempts + 1,
		     next_attempt_at = now() + make_interval(secs => $2::double precision)
		 WHERE id = $1`, id, delay.Seconds())
	if err != nil {
		return fmt.Errorf("postpone outbox row: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errors.New("outbox row is gone")
	}
	return nil
}
