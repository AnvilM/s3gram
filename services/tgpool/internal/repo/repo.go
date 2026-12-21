package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound reports that the bot, chat or link does not exist, or that a bot or chat was tombstoned.
	ErrNotFound = errors.New("not found")
	// ErrExists reports that a bot or chat with the id exists, a tombstone included.
	ErrExists = errors.New("already exists")
	// ErrConflict reports that the state of the entity does not allow the change.
	ErrConflict = errors.New("state conflict")
)

// dbtx is what a statement needs: a pool or a transaction.
type dbtx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Queries holds the statements on the registry tables. On a Repo they run on
// the connection pool; inside WithTx they run on one transaction.
type Queries struct {
	db dbtx
	// pool is set on the Queries of a Repo, whose statements run outside a transaction; a write then opens one.
	pool *pgxpool.Pool
}

// Repo is the PostgreSQL access layer.
type Repo struct {
	*Queries
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo {
	return &Repo{Queries: &Queries{db: pool, pool: pool}, pool: pool}
}

// Ping checks the database connection.
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

// WithTx runs fn in one transaction and commits when fn returns nil; any other
// outcome rolls the transaction back.
func (r *Repo) WithTx(ctx context.Context, fn func(q *Queries) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(&Queries{db: tx}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}
