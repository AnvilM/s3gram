package repo

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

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

// DeleteIntent removes a stale upload intent outside a transaction.
func (r *Repo) DeleteIntent(ctx context.Context, blobID uuid.UUID) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM upload_intents WHERE blob_id = $1`, blobID); err != nil {
		return fmt.Errorf("delete intent: %w", err)
	}
	return nil
}
