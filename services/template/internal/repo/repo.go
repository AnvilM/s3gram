// Package repo is the PostgreSQL access layer of the template service.
package repo

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Repo is the PostgreSQL access layer.
type Repo struct {
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// Ping checks the database connection.
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }
