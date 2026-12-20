// Package repo is the PostgreSQL access layer of the iam service.
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Status and mode values of an access key.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
	ModeReadOnly   = "read-only"
	ModeReadWrite  = "read-write"
)

var (
	// ErrNotFound is returned when an access key does not exist.
	ErrNotFound = errors.New("access key not found")
	// ErrExists is returned when an access key id is already taken.
	ErrExists = errors.New("access key exists")
)

// Key is an access key. Buckets is meaningful when AllBuckets is false.
type Key struct {
	ID         string
	Name       string
	SecretEnc  []byte
	Status     string
	Mode       string
	AllBuckets bool
	Buckets    []string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Update lists the changes of a PATCH; a nil field is left as it is.
// Buckets replaces the list when AllBuckets or Buckets is set.
type Update struct {
	Name       *string
	Status     *string
	Mode       *string
	AllBuckets *bool
	Buckets    *[]string
}

// Repo is the PostgreSQL access layer.
type Repo struct {
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// Ping checks the database connection.
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

const keyColumns = `id, name, secret_enc, status, mode, all_buckets, created_at, updated_at`

func scanKey(row pgx.Row) (Key, error) {
	var k Key
	err := row.Scan(&k.ID, &k.Name, &k.SecretEnc, &k.Status, &k.Mode, &k.AllBuckets, &k.CreatedAt, &k.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, fmt.Errorf("scan access key: %w", err)
	}
	return k, nil
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadBuckets(ctx context.Context, q querier, ids ...string) (map[string][]string, error) {
	rows, err := q.Query(ctx, `SELECT key_id, bucket FROM access_key_buckets WHERE key_id = ANY($1) ORDER BY key_id, bucket`, ids)
	if err != nil {
		return nil, fmt.Errorf("query key buckets: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, bucket string
		if err := rows.Scan(&id, &bucket); err != nil {
			return nil, fmt.Errorf("scan key bucket: %w", err)
		}
		out[id] = append(out[id], bucket)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read key buckets: %w", err)
	}
	return out, nil
}

// InsertKey stores a new key. A taken id is ErrExists.
func (r *Repo) InsertKey(ctx context.Context, k Key) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`INSERT INTO access_keys (id, name, secret_enc, status, mode, all_buckets) VALUES ($1, $2, $3, $4, $5, $6)`,
		k.ID, k.Name, k.SecretEnc, k.Status, k.Mode, k.AllBuckets); err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return ErrExists
		}
		return fmt.Errorf("insert access key: %w", err)
	}
	if err := insertBuckets(ctx, tx, k.ID, k.Buckets); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// InsertKeyIfAbsent stores k unless a key with its id exists; it reports whether it was stored.
// An existing key is never changed.
func (r *Repo) InsertKeyIfAbsent(ctx context.Context, k Key) (bool, error) {
	err := r.InsertKey(ctx, k)
	if errors.Is(err, ErrExists) {
		return false, nil
	}
	return err == nil, err
}

func insertBuckets(ctx context.Context, tx pgx.Tx, id string, buckets []string) error {
	for _, b := range buckets {
		if _, err := tx.Exec(ctx, `INSERT INTO access_key_buckets (key_id, bucket) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, b); err != nil {
			return fmt.Errorf("insert key bucket: %w", err)
		}
	}
	return nil
}

// GetKey returns a key with its buckets.
func (r *Repo) GetKey(ctx context.Context, id string) (Key, error) {
	k, err := scanKey(r.pool.QueryRow(ctx, `SELECT `+keyColumns+` FROM access_keys WHERE id = $1`, id))
	if err != nil {
		return Key{}, err
	}
	b, err := loadBuckets(ctx, r.pool, id)
	if err != nil {
		return Key{}, err
	}
	k.Buckets = b[id]
	return k, nil
}

// ListKeys returns every key with its buckets, oldest first.
func (r *Repo) ListKeys(ctx context.Context) ([]Key, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+keyColumns+` FROM access_keys ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("query access keys: %w", err)
	}
	var keys []Key
	var ids []string
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		keys = append(keys, k)
		ids = append(ids, k.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read access keys: %w", err)
	}
	b, err := loadBuckets(ctx, r.pool, ids...)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		keys[i].Buckets = b[keys[i].ID]
	}
	return keys, nil
}

// UpdateKey applies u to a key in one transaction and returns the result.
func (r *Repo) UpdateKey(ctx context.Context, id string, u Update) (Key, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Key{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := scanKey(tx.QueryRow(ctx, `SELECT `+keyColumns+` FROM access_keys WHERE id = $1 FOR UPDATE`, id)); err != nil {
		return Key{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE access_keys SET
		name = COALESCE($2, name), status = COALESCE($3, status), mode = COALESCE($4, mode),
		all_buckets = COALESCE($5, all_buckets), updated_at = now() WHERE id = $1`,
		id, u.Name, u.Status, u.Mode, u.AllBuckets); err != nil {
		return Key{}, fmt.Errorf("update access key: %w", err)
	}
	if u.Buckets != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM access_key_buckets WHERE key_id = $1`, id); err != nil {
			return Key{}, fmt.Errorf("clear key buckets: %w", err)
		}
		if err := insertBuckets(ctx, tx, id, *u.Buckets); err != nil {
			return Key{}, err
		}
	}
	k, err := scanKey(tx.QueryRow(ctx, `SELECT `+keyColumns+` FROM access_keys WHERE id = $1`, id))
	if err != nil {
		return Key{}, err
	}
	b, err := loadBuckets(ctx, tx, id)
	if err != nil {
		return Key{}, err
	}
	k.Buckets = b[id]
	if err := tx.Commit(ctx); err != nil {
		return Key{}, fmt.Errorf("commit: %w", err)
	}
	return k, nil
}

// DeleteKey removes a key; a missing key is ErrNotFound.
func (r *Repo) DeleteKey(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM access_keys WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete access key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
