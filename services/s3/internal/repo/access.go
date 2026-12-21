package repo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AccessDelta is what the downloads of one version of an object add to its access row. LastModified tells the
// version.
type AccessDelta struct {
	ObjectID     int64
	LastModified time.Time
	Downloads    int64
	BytesOut     int64
	At           time.Time
}

// AddAccess adds the deltas in one transaction. The delta of a version that was deleted or overwritten is
// dropped; the lock on the object row keeps an overwrite from slipping between the check and the write.
func (r *Repo) AddAccess(ctx context.Context, deltas []AccessDelta) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		for _, d := range deltas {
			batch.Queue(`
INSERT INTO object_access AS t (object_id, downloads, bytes_out, last_accessed_at)
SELECT id, $3::bigint, $4::bigint, $5::timestamptz FROM objects WHERE id = $1 AND last_modified = $2 FOR SHARE
ON CONFLICT (object_id) DO UPDATE SET
    downloads = t.downloads + excluded.downloads,
    bytes_out = t.bytes_out + excluded.bytes_out,
    last_accessed_at = GREATEST(t.last_accessed_at, excluded.last_accessed_at)`,
				d.ObjectID, d.LastModified, d.Downloads, d.BytesOut, d.At)
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("add object access: %w", err)
		}
		return nil
	})
}

// The orders of the list of object access.
const (
	OrderDownloads    = "downloads"
	OrderBytesOut     = "bytes_out"
	OrderLastAccessed = "last_accessed"
)

// ObjectAccess is an object with its downloads.
type ObjectAccess struct {
	ID        int64
	Bucket    string
	Key       []byte
	Size      int64
	Downloads int64
	BytesOut  int64
	// LastAccessedAt is nil for an object that was never downloaded.
	LastAccessedAt *time.Time
	// SortValue is the value the list is ordered by; a time is in Unix microseconds.
	SortValue int64
}

// AccessCursor is the last row of a page of the list of object access.
type AccessCursor struct {
	SortValue int64
	ID        int64
}

// accessQueries are the lists by order. $1 is true for the first page, $2 and $3 are the cursor, $4 is the limit.
var accessQueries = map[string]string{
	OrderDownloads: accessByCounter("downloads"),
	OrderBytesOut:  accessByCounter("bytes_out"),
	// An object that was never downloaded counts as unaccessed since its last modification.
	OrderLastAccessed: `
SELECT o.id, b.name, o.key, o.size, COALESCE(a.downloads, 0), COALESCE(a.bytes_out, 0), a.last_accessed_at,
       (EXTRACT(EPOCH FROM COALESCE(a.last_accessed_at, o.last_modified)) * 1000000)::bigint
FROM objects o
JOIN buckets b ON b.id = o.bucket_id
LEFT JOIN object_access a ON a.object_id = o.id
WHERE $1 OR (COALESCE(a.last_accessed_at, o.last_modified), o.id) >
    (TIMESTAMPTZ 'epoch' + $2::bigint * INTERVAL '1 microsecond', $3::bigint)
ORDER BY COALESCE(a.last_accessed_at, o.last_modified), o.id
LIMIT $4`,
}

// accessByCounter lists the downloaded objects by a counter, the highest first.
func accessByCounter(column string) string {
	return `
SELECT o.id, b.name, o.key, o.size, a.downloads, a.bytes_out, a.last_accessed_at, a.` + column + `
FROM object_access a
JOIN objects o ON o.id = a.object_id
JOIN buckets b ON b.id = o.bucket_id
WHERE $1 OR (a.` + column + `, a.object_id) < ($2::bigint, $3::bigint)
ORDER BY a.` + column + ` DESC, a.object_id DESC
LIMIT $4`
}

// ListObjectAccess returns up to limit objects in an order that follow the cursor; a nil cursor starts the list.
func (r *Repo) ListObjectAccess(ctx context.Context, order string, after *AccessCursor, limit int) ([]ObjectAccess, error) {
	query, ok := accessQueries[order]
	if !ok {
		return nil, fmt.Errorf("unknown order of object access: %q", order)
	}
	var cursor AccessCursor
	if after != nil {
		cursor = *after
	}
	return collect(ctx, r, "object access", func(rows pgx.Rows, o *ObjectAccess) error {
		return rows.Scan(&o.ID, &o.Bucket, &o.Key, &o.Size, &o.Downloads, &o.BytesOut, &o.LastAccessedAt, &o.SortValue)
	}, query, after == nil, cursor.SortValue, cursor.ID, limit)
}
