package repo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"project/s3/internal/platform/snapshot"
	"project/s3/internal/platform/stats"
)

// BucketStats sums up one bucket.
type BucketStats struct {
	Name    string
	Objects int64
	Bytes   int64
	// LastModified is nil when the bucket holds no object.
	LastModified *time.Time
	Uploads      int64
}

// SizeClass counts the objects of one size class.
type SizeClass struct {
	// Index is the number of bounds that the sizes of the class are above.
	Index   int
	Objects int64
	Bytes   int64
}

// ContentTypeStats sums up the objects of one content type.
type ContentTypeStats struct {
	ContentType string
	Objects     int64
	Bytes       int64
}

// LargeObject is one of the largest objects.
type LargeObject struct {
	Bucket       string
	Key          []byte
	Size         int64
	LastModified time.Time
}

// DedupStats compares the blobs of the objects with the bytes the objects show.
type DedupStats struct {
	// UniqueBytes counts every blob of a manifest once.
	UniqueBytes int64
	// SharedBytes is what the further uses of a blob would take if it were not shared.
	SharedBytes int64
}

// MultipartStats sums up the unfinished uploads.
type MultipartStats struct {
	Uploads int64
	Parts   int64
	Bytes   int64
	// OldestSeconds is nil when there is no upload.
	OldestSeconds *float64
}

// QueueAge is the size of a queue table and the age of its oldest row.
type QueueAge struct {
	Rows int64
	// OldestSeconds is nil when the table is empty.
	OldestSeconds *float64
}

// AvailabilityStats counts the blobs that are not ok and the objects that hold one.
type AvailabilityStats struct {
	UnavailableBlobs int64
	HiddenBlobs      int64
	AffectedObjects  int64
}

// DamagedObject is an object with a blob that is not ok.
type DamagedObject struct {
	ID           int64
	Bucket       string
	Key          []byte
	Size         int64
	LastModified time.Time
	// State is the worst availability of the blobs of the object.
	State string
}

// collect runs a query and reads every row with scan.
func collect[T any](ctx context.Context, r *Repo, what string, scan func(pgx.Rows, *T) error, query string, args ...any) ([]T, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("select %s: %w", what, err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var item T
		if err := scan(rows, &item); err != nil {
			return nil, fmt.Errorf("scan %s: %w", what, err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	return out, nil
}

// BucketStats sums up every bucket, in name order.
func (r *Repo) BucketStats(ctx context.Context) ([]BucketStats, error) {
	return collect(ctx, r, "bucket statistics", func(rows pgx.Rows, b *BucketStats) error {
		return rows.Scan(&b.Name, &b.Objects, &b.Bytes, &b.LastModified, &b.Uploads)
	}, `
SELECT b.name, COALESCE(o.objects, 0), COALESCE(o.bytes, 0), o.last_modified, COALESCE(u.uploads, 0)
FROM buckets b
LEFT JOIN (
    SELECT bucket_id, count(*) AS objects, sum(size)::bigint AS bytes, max(last_modified) AS last_modified
    FROM objects GROUP BY bucket_id
) o ON o.bucket_id = b.id
LEFT JOIN (SELECT bucket_id, count(*) AS uploads FROM multipart_uploads GROUP BY bucket_id) u ON u.bucket_id = b.id
ORDER BY b.name`)
}

// SizeClasses counts the objects by size. bounds are ascending; a size equal to a bound belongs to its class.
func (r *Repo) SizeClasses(ctx context.Context, bounds []int64) ([]SizeClass, error) {
	return collect(ctx, r, "size classes", func(rows pgx.Rows, c *SizeClass) error {
		return rows.Scan(&c.Index, &c.Objects, &c.Bytes)
	}, `
SELECT (SELECT count(*) FROM unnest($1::bigint[]) AS bound WHERE objects.size > bound)::integer AS class,
       count(*), COALESCE(sum(size), 0)::bigint
FROM objects GROUP BY class ORDER BY class`, bounds)
}

// ContentTypes sums up the objects of the limit most frequent content types.
func (r *Repo) ContentTypes(ctx context.Context, limit int) ([]ContentTypeStats, error) {
	return collect(ctx, r, "content types", func(rows pgx.Rows, c *ContentTypeStats) error {
		return rows.Scan(&c.ContentType, &c.Objects, &c.Bytes)
	}, `
SELECT content_type, count(*), COALESCE(sum(size), 0)::bigint
FROM objects GROUP BY content_type ORDER BY count(*) DESC, content_type LIMIT $1`, limit)
}

// LargestObjects returns the limit largest objects, the largest first.
func (r *Repo) LargestObjects(ctx context.Context, limit int) ([]LargeObject, error) {
	return collect(ctx, r, "largest objects", func(rows pgx.Rows, o *LargeObject) error {
		return rows.Scan(&o.Bucket, &o.Key, &o.Size, &o.LastModified)
	}, `
SELECT b.name, o.key, o.size, o.last_modified
FROM objects o JOIN buckets b ON b.id = o.bucket_id
ORDER BY o.size DESC, o.id LIMIT $1`, limit)
}

// DedupStats sums up the blobs of the manifests.
func (r *Repo) DedupStats(ctx context.Context) (DedupStats, error) {
	var d DedupStats
	err := r.pool.QueryRow(ctx, `
SELECT COALESCE(sum(size), 0)::bigint, COALESCE(sum(size * (uses - 1)), 0)::bigint
FROM (SELECT max(size) AS size, count(*) AS uses FROM manifest_entries GROUP BY blob_id) blobs`).
		Scan(&d.UniqueBytes, &d.SharedBytes)
	if err != nil {
		return DedupStats{}, fmt.Errorf("sum up shared blobs: %w", err)
	}
	return d, nil
}

// MultipartStats sums up the unfinished uploads.
func (r *Repo) MultipartStats(ctx context.Context) (MultipartStats, error) {
	var m MultipartStats
	err := r.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM multipart_uploads),
       (SELECT count(*) FROM multipart_parts),
       (SELECT COALESCE(sum(size), 0)::bigint FROM multipart_parts),
       (SELECT EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM multipart_uploads)`).
		Scan(&m.Uploads, &m.Parts, &m.Bytes, &m.OldestSeconds)
	if err != nil {
		return MultipartStats{}, fmt.Errorf("sum up multipart uploads: %w", err)
	}
	return m, nil
}

// IntentStats reads the number of upload intents and the age of the oldest one.
func (r *Repo) IntentStats(ctx context.Context) (QueueAge, error) {
	var q QueueAge
	err := r.pool.QueryRow(ctx, `SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM upload_intents`).
		Scan(&q.Rows, &q.OldestSeconds)
	if err != nil {
		return QueueAge{}, fmt.Errorf("select intent statistics: %w", err)
	}
	return q, nil
}

// OutboxStats reads the number of outbox rows, their failed attempts and the age of the oldest one.
func (r *Repo) OutboxStats(ctx context.Context) (q QueueAge, attempts int64, err error) {
	err = r.pool.QueryRow(ctx, `
SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8, COALESCE(sum(attempts), 0)::bigint FROM outbox`).
		Scan(&q.Rows, &q.OldestSeconds, &attempts)
	if err != nil {
		return QueueAge{}, 0, fmt.Errorf("select outbox statistics: %w", err)
	}
	return q, attempts, nil
}

// AvailabilityStats counts the blobs that are not ok and the objects that hold one.
func (r *Repo) AvailabilityStats(ctx context.Context) (AvailabilityStats, error) {
	var a AvailabilityStats
	err := r.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM blob_states WHERE state = 'unavailable'),
       (SELECT count(*) FROM blob_states WHERE state = 'hidden'),
       (SELECT count(DISTINCT m.object_id) FROM manifest_entries m
        JOIN blob_states s ON s.blob_id = m.blob_id AND s.state <> 'ok')`).
		Scan(&a.UnavailableBlobs, &a.HiddenBlobs, &a.AffectedObjects)
	if err != nil {
		return AvailabilityStats{}, fmt.Errorf("select availability statistics: %w", err)
	}
	return a, nil
}

// DamagedObjects returns up to limit objects with a blob that is not ok whose id is above after, in id order.
func (r *Repo) DamagedObjects(ctx context.Context, after int64, limit int) ([]DamagedObject, error) {
	return collect(ctx, r, "damaged objects", func(rows pgx.Rows, o *DamagedObject) error {
		return rows.Scan(&o.ID, &o.Bucket, &o.Key, &o.Size, &o.LastModified, &o.State)
	}, `
SELECT o.id, b.name, o.key, o.size, o.last_modified,
       CASE WHEN bool_or(s.state = 'hidden') THEN 'hidden' ELSE 'unavailable' END
FROM objects o
JOIN buckets b ON b.id = o.bucket_id
JOIN manifest_entries m ON m.object_id = o.id
JOIN blob_states s ON s.blob_id = m.blob_id AND s.state <> 'ok'
WHERE o.id > $1
GROUP BY o.id, b.name
ORDER BY o.id LIMIT $2`, after, limit)
}

// KeyUse is the latest counted request of an access key.
type KeyUse struct {
	KeyID string
	At    time.Time
}

// KeysLastUsed returns the start of the latest counted bucket of time of every access key, in key order.
func (r *Repo) KeysLastUsed(ctx context.Context) ([]KeyUse, error) {
	return collect(ctx, r, "key use", func(rows pgx.Rows, k *KeyUse) error {
		return rows.Scan(&k.KeyID, &k.At)
	}, `SELECT key_id, max(ts) FROM s3_stats WHERE key_id <> '' GROUP BY key_id ORDER BY key_id`)
}

// Series reads the history of one metric of the counters.
func (r *Repo) Series(ctx context.Context, metrics map[string]stats.Metric, q stats.Query) (stats.Answer, error) {
	return stats.Read(ctx, r.pool, metrics, q)
}

// Snapshots reads the history of one gauge of the samples.
func (r *Repo) Snapshots(ctx context.Context, q stats.Query) (stats.Answer, error) {
	return snapshot.Read(ctx, r.pool, q)
}
