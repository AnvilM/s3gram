package repo

import (
	"context"
	"fmt"

	"project/tgpool/internal/platform/events"
)

// PoolEvents is the stream of changes of the registry and of its health.
const PoolEvents = "pool.events"

// inTx runs a write and, when it changed something, records a pool event in the same transaction. On the
// Queries of a Repo it opens the transaction; inside WithTx it joins the one that is open.
func (q *Queries) inTx(ctx context.Context, write func(q *Queries) (changed bool, err error)) error {
	if q.pool == nil {
		changed, err := write(q)
		if err != nil || !changed {
			return err
		}
		return q.emitPoolEvent(ctx)
	}
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	tq := &Queries{db: tx}
	changed, err := write(tq)
	if err != nil {
		return err
	}
	if changed {
		if err := tq.emitPoolEvent(ctx); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// emitPoolEvent adds a pool event whose revision is its own id.
func (q *Queries) emitPoolEvent(ctx context.Context) error {
	if _, err := q.db.Exec(ctx, `
WITH n AS (SELECT nextval(pg_get_serial_sequence('event_outbox', 'id')) AS id)
INSERT INTO event_outbox (id, stream, payload)
SELECT id, $1, jsonb_build_object('revision', id) FROM n`, PoolEvents); err != nil {
		return fmt.Errorf("insert pool event: %w", err)
	}
	return nil
}

// EventRevision returns the id of the last event that was written, sent or not; 0 when none was.
func (q *Queries) EventRevision(ctx context.Context) (int64, error) {
	var rev int64
	if err := q.db.QueryRow(ctx, `
SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM event_outbox_id_seq`).Scan(&rev); err != nil {
		return 0, fmt.Errorf("select event revision: %w", err)
	}
	return rev, nil
}

// EventSource returns the outbox as a source for the event relay.
func (r *Repo) EventSource() events.Source { return outbox{r.pool} }

type outbox struct{ db dbtx }

func (o outbox) Pending(ctx context.Context, limit int) ([]events.Row, error) {
	rows, err := o.db.Query(ctx, `SELECT id, stream, payload FROM event_outbox ORDER BY id LIMIT $1`, limit)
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
	if _, err := o.db.Exec(ctx, `DELETE FROM event_outbox WHERE id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("remove events: %w", err)
	}
	return nil
}

// EventOutboxSize returns the number of unsent events and the age of the oldest one, nil when there is none.
func (r *Repo) EventOutboxSize(ctx context.Context) (rows int64, oldestSeconds *float64, err error) {
	if err := r.db.QueryRow(ctx, `SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM event_outbox`).
		Scan(&rows, &oldestSeconds); err != nil {
		return 0, nil, fmt.Errorf("select the size of the event outbox: %w", err)
	}
	return rows, oldestSeconds, nil
}
