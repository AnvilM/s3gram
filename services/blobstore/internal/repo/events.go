package repo

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"project/blobstore/internal/platform/events"
)

// BlobEvents is the stream of changes of the availability of blobs.
const BlobEvents = "blob.events"

// EventSource returns the outbox as a source for the event relay.
func (r *Repo) EventSource() events.Source { return outbox{r.pool} }

type outbox struct{ pool *pgxpool.Pool }

func (o outbox) Pending(ctx context.Context, limit int) ([]events.Row, error) {
	rows, err := o.pool.Query(ctx, `SELECT id, stream, payload FROM event_outbox ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("select events: %w", err)
	}
	defer rows.Close()
	var out []events.Row
	for rows.Next() {
		var r events.Row
		if err := rows.Scan(&r.ID, &r.Stream, &r.Payload); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	return out, nil
}

func (o outbox) Remove(ctx context.Context, ids []int64) error {
	if _, err := o.pool.Exec(ctx, `DELETE FROM event_outbox WHERE id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("remove events: %w", err)
	}
	return nil
}
