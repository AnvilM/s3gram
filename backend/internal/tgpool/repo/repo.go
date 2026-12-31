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
	// ErrNotFound reports that the bot, chat or link is not registered.
	ErrNotFound = errors.New("not found")
	// ErrExists reports that a bot or chat with the id is registered.
	ErrExists = errors.New("already exists")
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
	// pool is set on the Queries of a Repo, whose statements run outside a transaction.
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

// inTx runs a write of several statements in one transaction. On the Queries of a Repo it opens the transaction;
// inside WithTx it joins the one that is open.
func (q *Queries) inTx(ctx context.Context, write func(q *Queries) error) error {
	if q.pool == nil {
		return write(q)
	}
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := write(&Queries{db: tx}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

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
