// Package repo is the PostgreSQL access layer of the s3 service.
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrBucketNotFound reports that a bucket does not exist.
	ErrBucketNotFound = errors.New("bucket not found")
	// ErrObjectNotFound reports that an object does not exist.
	ErrObjectNotFound = errors.New("object not found")
	// ErrBucketExists reports that a bucket with the name exists.
	ErrBucketExists = errors.New("bucket already exists")
	// ErrBucketNotEmpty reports that a bucket still holds objects.
	ErrBucketNotEmpty = errors.New("bucket is not empty")
	// ErrBlobErased reports that blobstore erased a blob before the catalog committed it.
	ErrBlobErased = errors.New("blob was erased")
)

// Repo is the PostgreSQL access layer.
type Repo struct {
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// Ping checks the database connection.
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

// Bucket is a row of buckets.
type Bucket struct {
	ID        int64
	Name      string
	CreatedAt time.Time
}

// Attrs are the stored attributes of an object that are not its data.
type Attrs struct {
	ContentType string
	// Headers holds cache-control, content-disposition, content-encoding, content-language and expires.
	Headers map[string]string
	// Metadata is the user metadata with lower-case names.
	Metadata map[string]string
}

// Object is a row of objects.
type Object struct {
	ID           int64
	BucketID     int64
	Key          []byte
	Size         int64
	ETag         string
	Attrs        Attrs
	LastModified time.Time
	// State is the worst availability of the blobs of the manifest; only ReadObject sets it.
	State string
}

// hiddenObject selects, for a row of objects, whether a blob of its manifest is hidden.
//
// INV OBJ-20: only hidden hides an object; an unavailable one stays visible, so that it is not overwritten.
const hiddenObject = `EXISTS (SELECT 1 FROM manifest_entries m
    JOIN blob_states s ON s.blob_id = m.blob_id AND s.state = 'hidden'
    WHERE m.object_id = objects.id)`

// ManifestEntry is one blob of an object's manifest.
type ManifestEntry struct {
	BlobID uuid.UUID
	Size   int64
}

// Buckets returns every bucket ordered by name.
func (r *Repo) Buckets(ctx context.Context) ([]Bucket, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, created_at FROM buckets ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("select buckets: %w", err)
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.ID, &b.Name, &b.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan bucket: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read buckets: %w", err)
	}
	return out, nil
}

// Bucket returns a bucket by name, or ErrBucketNotFound.
func (r *Repo) Bucket(ctx context.Context, name string) (Bucket, error) {
	var b Bucket
	err := r.pool.QueryRow(ctx, `SELECT id, name, created_at FROM buckets WHERE name = $1`, name).
		Scan(&b.ID, &b.Name, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bucket{}, ErrBucketNotFound
	}
	if err != nil {
		return Bucket{}, fmt.Errorf("select bucket: %w", err)
	}
	return b, nil
}

// CreateBucket inserts a bucket. It returns ErrBucketExists when the name is taken.
func (r *Repo) CreateBucket(ctx context.Context, name string) (Bucket, error) {
	var b Bucket
	err := r.pool.QueryRow(ctx,
		`INSERT INTO buckets (name) VALUES ($1) ON CONFLICT (name) DO NOTHING RETURNING id, name, created_at`,
		name).Scan(&b.ID, &b.Name, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bucket{}, ErrBucketExists
	}
	if err != nil {
		return Bucket{}, fmt.Errorf("insert bucket: %w", err)
	}
	return b, nil
}

// ReadObject returns an object of a bucket and, when withManifest is set, its
// manifest in order. Both come from one snapshot, so the manifest belongs to
// the returned row. It returns ErrBucketNotFound or ErrObjectNotFound.
func (r *Repo) ReadObject(ctx context.Context, bucket string, key []byte, withManifest bool) (Object, []ManifestEntry, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Object{}, nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var bucketID int64
	err = tx.QueryRow(ctx, `SELECT id FROM buckets WHERE name = $1`, bucket).Scan(&bucketID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Object{}, nil, ErrBucketNotFound
	}
	if err != nil {
		return Object{}, nil, fmt.Errorf("select bucket: %w", err)
	}
	o := Object{BucketID: bucketID, Key: key}
	err = tx.QueryRow(ctx,
		`SELECT id, size, etag, content_type, headers, metadata, last_modified,
		     (SELECT CASE WHEN bool_or(s.state = 'hidden') THEN 'hidden'
		                  WHEN bool_or(s.state = 'unavailable') THEN 'unavailable'
		                  ELSE 'ok' END
		      FROM manifest_entries m
		      JOIN blob_states s ON s.blob_id = m.blob_id AND s.state <> 'ok'
		      WHERE m.object_id = objects.id)
		 FROM objects WHERE bucket_id = $1 AND key = $2`, bucketID, key).
		Scan(&o.ID, &o.Size, &o.ETag, &o.Attrs.ContentType, &o.Attrs.Headers, &o.Attrs.Metadata, &o.LastModified, &o.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return Object{}, nil, ErrObjectNotFound
	}
	if err != nil {
		return Object{}, nil, fmt.Errorf("select object: %w", err)
	}
	if !withManifest {
		return o, nil, nil
	}
	rows, err := tx.Query(ctx,
		`SELECT blob_id, size FROM manifest_entries WHERE object_id = $1 ORDER BY position`, o.ID)
	if err != nil {
		return Object{}, nil, fmt.Errorf("select manifest: %w", err)
	}
	defer rows.Close()
	var manifest []ManifestEntry
	for rows.Next() {
		var id pgtype.UUID
		var e ManifestEntry
		if err := rows.Scan(&id, &e.Size); err != nil {
			return Object{}, nil, fmt.Errorf("scan manifest entry: %w", err)
		}
		e.BlobID = uuid.UUID(id.Bytes)
		manifest = append(manifest, e)
	}
	if err := rows.Err(); err != nil {
		return Object{}, nil, fmt.Errorf("read manifest: %w", err)
	}
	return o, manifest, nil
}

// uuidArray converts ids to the form pgx encodes as a uuid[] parameter.
func uuidArray(ids []uuid.UUID) []pgtype.UUID {
	out := make([]pgtype.UUID, len(ids))
	for i, id := range ids {
		out[i] = pgtype.UUID{Bytes: id, Valid: true}
	}
	return out
}

// orEmpty keeps a nil map from being stored as JSON null.
func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
