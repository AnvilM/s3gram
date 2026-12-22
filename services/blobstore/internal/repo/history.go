package repo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// HistoryBucket is what happened to the blobs with a plaintext size in one bucket of time.
type HistoryBucket struct {
	Start        time.Time
	WrittenBlobs int64
	WrittenBytes int64
	DeletedBlobs int64
	DeletedBytes int64
}

// BlobHistory returns the buckets of [from, to) in which a blob was created or deleted. unit is hour or day; from
// is the start of a bucket.
func (r *Repo) BlobHistory(ctx context.Context, unit string, from, to time.Time) ([]HistoryBucket, error) {
	return collect(ctx, r, "blob history", func(rows pgx.Rows, b *HistoryBucket) error {
		return rows.Scan(&b.Start, &b.WrittenBlobs, &b.WrittenBytes, &b.DeletedBlobs, &b.DeletedBytes)
	}, `
WITH changes AS (
    SELECT date_trunc($1, created_at, 'UTC') AS start, 1 AS written, plaintext_size AS written_bytes,
           0 AS deleted, 0::bigint AS deleted_bytes
    FROM blobs WHERE plaintext_size IS NOT NULL AND created_at >= $2 AND created_at < $3
    UNION ALL
    SELECT date_trunc($1, deleted_at, 'UTC'), 0, 0::bigint, 1, plaintext_size
    FROM blobs WHERE plaintext_size IS NOT NULL AND deleted_at >= $2 AND deleted_at < $3
)
SELECT start, sum(written)::bigint, sum(written_bytes)::bigint, sum(deleted)::bigint, sum(deleted_bytes)::bigint
FROM changes GROUP BY start ORDER BY start`, unit, from, to)
}

// LiveBytesAt returns the plaintext bytes of the blobs that existed just before at.
func (r *Repo) LiveBytesAt(ctx context.Context, at time.Time) (int64, error) {
	var n int64
	err := r.pool.QueryRow(ctx, `
SELECT COALESCE(sum(plaintext_size), 0)::bigint
FROM blobs WHERE plaintext_size IS NOT NULL AND created_at < $1 AND (deleted_at IS NULL OR deleted_at >= $1)`, at).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sum up live bytes: %w", err)
	}
	return n, nil
}
