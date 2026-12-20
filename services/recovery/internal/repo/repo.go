// Package repo is the PostgreSQL access layer of the recovery service.
package repo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Trigger values of a snapshot taken by the service.
const (
	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
	TriggerShutdown = "shutdown"
)

var (
	// ErrNotFound is returned when no snapshot matches.
	ErrNotFound = errors.New("snapshot not found")
	// ErrBusy is returned when a snapshot is already running.
	ErrBusy = errors.New("a snapshot is running")
)

// Snapshot is one snapshot attempt. The JSON columns are kept as raw documents; their shape is owned by the service.
type Snapshot struct {
	ID         string
	StartedAt  time.Time
	FinishedAt *time.Time
	Status     string
	Trigger    string
	// Databases holds the names and schema versions of the dumped databases.
	Databases json.RawMessage
	// Parts holds the locations of every uploaded part, one record per part per control target.
	Parts json.RawMessage
	// ManifestLocations holds the tgpool location of the pinned manifest of every control target
	// that stores the snapshot; it is empty until the snapshot succeeded.
	ManifestLocations json.RawMessage
	Error             string
	Purged            bool
}

// Repo is the PostgreSQL access layer.
type Repo struct {
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// Ping checks the database connection.
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

const columns = `id::text, started_at, finished_at, status, trigger, databases, parts, manifest_locations, error, purged`

func scan(row pgx.Row) (Snapshot, error) {
	var s Snapshot
	err := row.Scan(&s.ID, &s.StartedAt, &s.FinishedAt, &s.Status, &s.Trigger,
		&s.Databases, &s.Parts, &s.ManifestLocations, &s.Error, &s.Purged)
	if errors.Is(err, pgx.ErrNoRows) {
		return Snapshot{}, ErrNotFound
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("scan snapshot: %w", err)
	}
	return s, nil
}

func collect(rows pgx.Rows) ([]Snapshot, error) {
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read snapshots: %w", err)
	}
	return out, nil
}

// StartSnapshot inserts a running snapshot and returns its start time, read from the database clock.
// A running snapshot that already exists is ErrBusy.
func (r *Repo) StartSnapshot(ctx context.Context, id, trigger string) (time.Time, error) {
	var started time.Time
	err := r.pool.QueryRow(ctx,
		`INSERT INTO snapshots (id, started_at, status, trigger) VALUES ($1::uuid, now(), 'running', $2) RETURNING started_at`,
		id, trigger).Scan(&started)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return time.Time{}, ErrBusy
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("insert snapshot: %w", err)
	}
	return started, nil
}

// FailRunning marks every running snapshot failed; it runs at start, when no snapshot can be running.
func (r *Repo) FailRunning(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE snapshots SET status = 'failed', finished_at = now(), error = 'interrupted by a restart' WHERE status = 'running'`)
	if err != nil {
		return 0, fmt.Errorf("fail running snapshots: %w", err)
	}
	return tag.RowsAffected(), nil
}

// MarkSucceeded records the result of a snapshot that holds a pinned manifest in at least one control target.
func (r *Repo) MarkSucceeded(ctx context.Context, id string, databases, parts, manifestLocations json.RawMessage) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE snapshots SET status = 'succeeded', finished_at = now(), databases = $2, parts = $3, manifest_locations = $4, error = ''
		 WHERE id = $1::uuid AND status = 'running'`,
		id, []byte(databases), []byte(parts), []byte(manifestLocations))
	if err != nil {
		return fmt.Errorf("mark snapshot succeeded: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}

// MarkFailed records the failure of a snapshot; the message holds no secret.
func (r *Repo) MarkFailed(ctx context.Context, id, message string) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE snapshots SET status = 'failed', finished_at = now(), error = $2 WHERE id = $1::uuid AND status = 'running'`,
		id, message)
	if err != nil {
		return fmt.Errorf("mark snapshot failed: %w", err)
	}
	return nil
}

// LastSucceeded returns the newest succeeded snapshot, ErrNotFound when there is none.
func (r *Repo) LastSucceeded(ctx context.Context) (Snapshot, error) {
	return scan(r.pool.QueryRow(ctx,
		`SELECT `+columns+` FROM snapshots WHERE status = 'succeeded' ORDER BY started_at DESC LIMIT 1`))
}

// LastSuccess returns the start time of the newest succeeded snapshot, ErrNotFound when there is none.
func (r *Repo) LastSuccess(ctx context.Context) (time.Time, error) {
	s, err := r.LastSucceeded(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return s.StartedAt, nil
}

// Running returns the running snapshot, ErrNotFound when none runs.
func (r *Repo) Running(ctx context.Context) (Snapshot, error) {
	return scan(r.pool.QueryRow(ctx, `SELECT `+columns+` FROM snapshots WHERE status = 'running'`))
}

// List returns the newest snapshots first.
func (r *Repo) List(ctx context.Context, limit int) ([]Snapshot, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+columns+` FROM snapshots ORDER BY started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	return collect(rows)
}

// Expired returns the succeeded snapshots that are not purged yet and are older than the newest keep succeeded ones.
func (r *Repo) Expired(ctx context.Context, keep int) ([]Snapshot, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+columns+` FROM snapshots WHERE status = 'succeeded' ORDER BY started_at DESC OFFSET $1`, keep)
	if err != nil {
		return nil, fmt.Errorf("list expired snapshots: %w", err)
	}
	all, err := collect(rows)
	if err != nil {
		return nil, err
	}
	var out []Snapshot
	for _, s := range all {
		if !s.Purged {
			out = append(out, s)
		}
	}
	return out, nil
}

// MarkPurged records that retention removed a snapshot from Telegram.
func (r *Repo) MarkPurged(ctx context.Context, id string) error {
	if _, err := r.pool.Exec(ctx, `UPDATE snapshots SET purged = true WHERE id = $1::uuid`, id); err != nil {
		return fmt.Errorf("mark snapshot purged: %w", err)
	}
	return nil
}

// UpsertRestored stores the restored snapshot as succeeded with its times and the locations of its manifests.
func (r *Repo) UpsertRestored(ctx context.Context, s Snapshot) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO snapshots (id, started_at, finished_at, status, trigger, databases, parts, manifest_locations)
		 VALUES ($1::uuid, $2, $3, 'succeeded', 'restore', $4, $5, $6)
		 ON CONFLICT (id) DO UPDATE SET started_at = EXCLUDED.started_at, finished_at = EXCLUDED.finished_at,
		   status = 'succeeded', trigger = 'restore', databases = EXCLUDED.databases, parts = EXCLUDED.parts,
		   manifest_locations = EXCLUDED.manifest_locations, error = '', purged = false`,
		s.ID, s.StartedAt, s.FinishedAt, []byte(s.Databases), []byte(s.Parts), []byte(s.ManifestLocations))
	if err != nil {
		return fmt.Errorf("upsert restored snapshot: %w", err)
	}
	return nil
}
