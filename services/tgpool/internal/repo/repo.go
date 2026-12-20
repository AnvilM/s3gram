package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"project/tgpool/internal/registry"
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
}

// Repo is the PostgreSQL access layer.
type Repo struct {
	*Queries
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo {
	return &Repo{Queries: &Queries{db: pool}, pool: pool}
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

// SeedIfEmpty inserts the bots, chats and links in one transaction when the
// registry holds no bot and no chat row, a tombstone included. It reports
// whether it inserted them. The rows carry their own state and health.
func (r *Repo) SeedIfEmpty(ctx context.Context, bots []registry.Bot, chats []registry.Chat, links []registry.Link) (bool, error) {
	seeded := false
	err := r.WithTx(ctx, func(q *Queries) error {
		var n int64
		if err := q.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM bots) + (SELECT count(*) FROM chats)`).Scan(&n); err != nil {
			return fmt.Errorf("count registry rows: %w", err)
		}
		if n > 0 {
			return nil
		}
		for _, b := range bots {
			if _, err := q.InsertBot(ctx, b); err != nil {
				return fmt.Errorf("seed bot %d: %w", b.ID, err)
			}
		}
		for _, c := range chats {
			if _, err := q.InsertChat(ctx, c); err != nil {
				return fmt.Errorf("seed chat %d: %w", c.ID, err)
			}
		}
		for _, l := range links {
			if _, err := q.UpsertLink(ctx, l); err != nil {
				return fmt.Errorf("seed link %d:%d: %w", l.BotID, l.ChatID, err)
			}
		}
		seeded = true
		return nil
	})
	return seeded, err
}
