package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// BucketSummary sums up one bucket.
type BucketSummary struct {
	Name    string
	Objects int64
	Bytes   int64
	// LastModified is nil when the bucket holds no object.
	LastModified *time.Time
	Uploads      int64
	// DamagedObjects counts the objects of the bucket that hold a blob that is not ok.
	DamagedObjects int64
}

// SizeClass counts the objects of one size class.
type SizeClass struct {
	// Index is the number of bounds that the sizes of the class are above.
	Index   int
	Objects int64
	Bytes   int64
}

// ContentType sums up the objects of one content type.
type ContentType struct {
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

// Dedup compares the blobs of the objects with the bytes the objects show.
type Dedup struct {
	// UniqueBytes counts every blob of a manifest once.
	UniqueBytes int64
	// SharedBytes is what the further uses of a blob would take if it were not shared.
	SharedBytes int64
}

// Multipart sums up the unfinished uploads.
type Multipart struct {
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

// Availability counts the blobs that are not ok and the objects that hold one.
type Availability struct {
	UnavailableBlobs int64
	HiddenBlobs      int64
	// UnavailableObjects and HiddenObjects split the objects as DamagedObject.State does.
	UnavailableObjects int64
	HiddenObjects      int64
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

// BucketSummaries sums up every bucket, in name order.
func (r *Repo) BucketSummaries(ctx context.Context) ([]BucketSummary, error) {
	return collect(ctx, r, "bucket summaries", func(rows pgx.Rows, b *BucketSummary) error {
		return rows.Scan(&b.Name, &b.Objects, &b.Bytes, &b.LastModified, &b.Uploads, &b.DamagedObjects)
	}, `
SELECT b.name, COALESCE(o.objects, 0), COALESCE(o.bytes, 0), o.last_modified, COALESCE(u.uploads, 0),
       COALESCE(d.damaged, 0)
FROM buckets b
LEFT JOIN (
    SELECT bucket_id, count(*) AS objects, sum(size)::bigint AS bytes, max(last_modified) AS last_modified
    FROM objects GROUP BY bucket_id
) o ON o.bucket_id = b.id
LEFT JOIN (SELECT bucket_id, count(*) AS uploads FROM multipart_uploads GROUP BY bucket_id) u ON u.bucket_id = b.id
LEFT JOIN (
    SELECT o.bucket_id, count(DISTINCT o.id) AS damaged
    FROM blob_states s
    JOIN manifest_entries m ON m.blob_id = s.blob_id
    JOIN objects o ON o.id = m.object_id
    WHERE s.state <> 'ok'
    GROUP BY o.bucket_id
) d ON d.bucket_id = b.id
ORDER BY b.name`)
}

// BucketSummary sums up one bucket; ErrBucketNotFound when there is none of that name.
func (r *Repo) BucketSummary(ctx context.Context, name string) (BucketSummary, error) {
	var b BucketSummary
	err := r.pool.QueryRow(ctx, `
SELECT b.name, o.objects, o.bytes, o.last_modified, u.uploads, d.damaged
FROM buckets b
CROSS JOIN LATERAL (
    SELECT count(*) AS objects, COALESCE(sum(size), 0)::bigint AS bytes, max(last_modified) AS last_modified
    FROM objects WHERE bucket_id = b.id
) o
CROSS JOIN LATERAL (SELECT count(*) AS uploads FROM multipart_uploads WHERE bucket_id = b.id) u
CROSS JOIN LATERAL (
    SELECT count(DISTINCT o.id) AS damaged
    FROM blob_states s
    JOIN manifest_entries m ON m.blob_id = s.blob_id
    JOIN objects o ON o.id = m.object_id
    WHERE s.state <> 'ok' AND o.bucket_id = b.id
) d
WHERE b.name = $1`, name).Scan(&b.Name, &b.Objects, &b.Bytes, &b.LastModified, &b.Uploads, &b.DamagedObjects)
	if errors.Is(err, pgx.ErrNoRows) {
		return BucketSummary{}, ErrBucketNotFound
	}
	if err != nil {
		return BucketSummary{}, fmt.Errorf("select bucket summary: %w", err)
	}
	return b, nil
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
func (r *Repo) ContentTypes(ctx context.Context, limit int) ([]ContentType, error) {
	return collect(ctx, r, "content types", func(rows pgx.Rows, c *ContentType) error {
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

// Dedup sums up the blobs of the manifests.
func (r *Repo) Dedup(ctx context.Context) (Dedup, error) {
	var d Dedup
	err := r.pool.QueryRow(ctx, `
SELECT COALESCE(sum(size), 0)::bigint, COALESCE(sum(size * (uses - 1)), 0)::bigint
FROM (SELECT max(size) AS size, count(*) AS uses FROM manifest_entries GROUP BY blob_id) blobs`).
		Scan(&d.UniqueBytes, &d.SharedBytes)
	if err != nil {
		return Dedup{}, fmt.Errorf("sum up shared blobs: %w", err)
	}
	return d, nil
}

// Multipart sums up the unfinished uploads.
func (r *Repo) Multipart(ctx context.Context) (Multipart, error) {
	var m Multipart
	err := r.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM multipart_uploads),
       (SELECT count(*) FROM multipart_parts),
       (SELECT COALESCE(sum(size), 0)::bigint FROM multipart_parts),
       (SELECT EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM multipart_uploads)`).
		Scan(&m.Uploads, &m.Parts, &m.Bytes, &m.OldestSeconds)
	if err != nil {
		return Multipart{}, fmt.Errorf("sum up multipart uploads: %w", err)
	}
	return m, nil
}

// IntentQueue reads the number of upload intents and the age of the oldest one.
func (r *Repo) IntentQueue(ctx context.Context) (QueueAge, error) {
	var q QueueAge
	err := r.pool.QueryRow(ctx, `SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8 FROM upload_intents`).
		Scan(&q.Rows, &q.OldestSeconds)
	if err != nil {
		return QueueAge{}, fmt.Errorf("select intent queue: %w", err)
	}
	return q, nil
}

// OutboxQueue reads the number of outbox rows, their failed attempts and the age of the oldest one.
func (r *Repo) OutboxQueue(ctx context.Context) (q QueueAge, attempts int64, err error) {
	err = r.pool.QueryRow(ctx, `
SELECT count(*), EXTRACT(EPOCH FROM now() - min(created_at))::float8, COALESCE(sum(attempts), 0)::bigint FROM outbox`).
		Scan(&q.Rows, &q.OldestSeconds, &attempts)
	if err != nil {
		return QueueAge{}, 0, fmt.Errorf("select outbox queue: %w", err)
	}
	return q, attempts, nil
}

// Availability counts the blobs that are not ok and the objects that hold one.
func (r *Repo) Availability(ctx context.Context) (Availability, error) {
	var a Availability
	err := r.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM blob_states WHERE state = 'unavailable'),
       (SELECT count(*) FROM blob_states WHERE state = 'hidden'),
       (SELECT count(*) FROM (
            SELECT m.object_id FROM manifest_entries m
            JOIN blob_states s ON s.blob_id = m.blob_id AND s.state <> 'ok'
            GROUP BY m.object_id HAVING NOT bool_or(s.state = 'hidden')) unavailable),
       (SELECT count(*) FROM (
            SELECT m.object_id FROM manifest_entries m
            JOIN blob_states s ON s.blob_id = m.blob_id AND s.state <> 'ok'
            GROUP BY m.object_id HAVING bool_or(s.state = 'hidden')) hidden)`).
		Scan(&a.UnavailableBlobs, &a.HiddenBlobs, &a.UnavailableObjects, &a.HiddenObjects)
	if err != nil {
		return Availability{}, fmt.Errorf("select availability: %w", err)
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
