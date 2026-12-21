package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Tx is a database transaction. The catalog changes of s3 (manifest swaps,
// reference counts, outbox rows, intents) are written through it so that each
// of them is one atomic unit.
type Tx struct {
	tx pgx.Tx
}

// InTx runs fn in a transaction: it commits when fn returns nil and rolls back otherwise.
func (r *Repo) InTx(ctx context.Context, fn func(tx *Tx) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(&Tx{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// LockBucket reads a bucket row and locks it: FOR UPDATE when exclusive,
// otherwise FOR SHARE. It returns ErrBucketNotFound.
func (t *Tx) LockBucket(ctx context.Context, name string, exclusive bool) (Bucket, error) {
	query := `SELECT id, name, created_at FROM buckets WHERE name = $1 FOR SHARE`
	if exclusive {
		query = `SELECT id, name, created_at FROM buckets WHERE name = $1 FOR UPDATE`
	}
	var b Bucket
	err := t.tx.QueryRow(ctx, query, name).Scan(&b.ID, &b.Name, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Bucket{}, ErrBucketNotFound
	}
	if err != nil {
		return Bucket{}, fmt.Errorf("lock bucket: %w", err)
	}
	return b, nil
}

// HiddenObjects returns the ids of the hidden objects of a bucket.
func (t *Tx) HiddenObjects(ctx context.Context, bucketID int64) ([]int64, error) {
	rows, err := t.tx.Query(ctx, `SELECT id FROM objects WHERE bucket_id = $1 AND `+hiddenObject, bucketID)
	if err != nil {
		return nil, fmt.Errorf("select hidden objects: %w", err)
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan hidden object: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read hidden objects: %w", err)
	}
	return ids, nil
}

// ObjectHidden reports whether a blob of the manifest of an object is hidden.
func (t *Tx) ObjectHidden(ctx context.Context, objectID int64) (bool, error) {
	var hidden bool
	if err := t.tx.QueryRow(ctx, `SELECT `+hiddenObject+` FROM objects WHERE id = $1`, objectID).Scan(&hidden); err != nil {
		return false, fmt.Errorf("check hidden object: %w", err)
	}
	return hidden, nil
}

// BucketHasObjects reports whether an object other than those of except, or an unfinished multipart upload,
// belongs to the bucket. except is non-nil.
func (t *Tx) BucketHasObjects(ctx context.Context, bucketID int64, except []int64) (bool, error) {
	var has bool
	if err := t.tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM objects WHERE bucket_id = $1 AND id <> ALL($2::bigint[]))
		     OR EXISTS (SELECT 1 FROM multipart_uploads WHERE bucket_id = $1)`, bucketID, except).Scan(&has); err != nil {
		return false, fmt.Errorf("check bucket objects: %w", err)
	}
	return has, nil
}

// DeleteBucket removes a bucket row. The caller holds it locked and has checked that it is empty.
func (t *Tx) DeleteBucket(ctx context.Context, bucketID int64) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM buckets WHERE id = $1`, bucketID); err != nil {
		return fmt.Errorf("delete bucket: %w", err)
	}
	return nil
}

// LockObject reads an object row and locks it FOR UPDATE. It returns ErrObjectNotFound.
func (t *Tx) LockObject(ctx context.Context, bucketID int64, key []byte) (Object, error) {
	o := Object{BucketID: bucketID, Key: key}
	err := t.tx.QueryRow(ctx,
		`SELECT id, size, etag, content_type, headers, metadata, last_modified
		 FROM objects WHERE bucket_id = $1 AND key = $2 FOR UPDATE`, bucketID, key).
		Scan(&o.ID, &o.Size, &o.ETag, &o.Attrs.ContentType, &o.Attrs.Headers, &o.Attrs.Metadata, &o.LastModified)
	if errors.Is(err, pgx.ErrNoRows) {
		return Object{}, ErrObjectNotFound
	}
	if err != nil {
		return Object{}, fmt.Errorf("lock object: %w", err)
	}
	return o, nil
}

// LockObjectShared reads an object row and locks it FOR SHARE. It returns ErrObjectNotFound.
func (t *Tx) LockObjectShared(ctx context.Context, bucketID int64, key []byte) (Object, error) {
	o := Object{BucketID: bucketID, Key: key}
	err := t.tx.QueryRow(ctx,
		`SELECT id, size, etag, content_type, headers, metadata, last_modified
		 FROM objects WHERE bucket_id = $1 AND key = $2 FOR SHARE`, bucketID, key).
		Scan(&o.ID, &o.Size, &o.ETag, &o.Attrs.ContentType, &o.Attrs.Headers, &o.Attrs.Metadata, &o.LastModified)
	if errors.Is(err, pgx.ErrNoRows) {
		return Object{}, ErrObjectNotFound
	}
	if err != nil {
		return Object{}, fmt.Errorf("lock object: %w", err)
	}
	return o, nil
}

// NewObject is the row that UpsertObject writes.
type NewObject struct {
	BucketID     int64
	Key          []byte
	Size         int64
	ETag         string
	Attrs        Attrs
	LastModified time.Time
}

// UpsertObject inserts an object or replaces the row of an existing key and
// returns its id. The row is locked until the transaction ends, so concurrent
// writers of one key are serialized here. The manifest of a replaced object is
// still in place; DropManifest removes it.
func (t *Tx) UpsertObject(ctx context.Context, o NewObject) (int64, error) {
	var id int64
	err := t.tx.QueryRow(ctx,
		`INSERT INTO objects (bucket_id, key, size, etag, content_type, headers, metadata, last_modified)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT (bucket_id, key) DO UPDATE SET
		     size = EXCLUDED.size, etag = EXCLUDED.etag, content_type = EXCLUDED.content_type,
		     headers = EXCLUDED.headers, metadata = EXCLUDED.metadata, last_modified = EXCLUDED.last_modified
		 RETURNING id`,
		o.BucketID, o.Key, o.Size, o.ETag, o.Attrs.ContentType,
		orEmpty(o.Attrs.Headers), orEmpty(o.Attrs.Metadata), o.LastModified).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upsert object: %w", err)
	}
	// The downloads are those of the replaced version.
	if _, err := t.tx.Exec(ctx, `DELETE FROM object_access WHERE object_id = $1`, id); err != nil {
		return 0, fmt.Errorf("reset object access: %w", err)
	}
	return id, nil
}

// DeleteObject removes an object row whose manifest was dropped.
func (t *Tx) DeleteObject(ctx context.Context, objectID int64) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM objects WHERE id = $1`, objectID); err != nil {
		return fmt.Errorf("delete object: %w", err)
	}
	return nil
}

// InsertManifest writes the manifest of an object that has none.
func (t *Tx) InsertManifest(ctx context.Context, objectID int64, entries []ManifestEntry) error {
	if len(entries) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(entries))
	sizes := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.BlobID
		sizes[i] = e.Size
	}
	if _, err := t.tx.Exec(ctx,
		`INSERT INTO manifest_entries (object_id, position, blob_id, size)
		 SELECT $1, (ord - 1)::integer, blob_id, size
		 FROM unnest($2::uuid[], $3::bigint[]) WITH ORDINALITY AS t (blob_id, size, ord)`,
		objectID, uuidArray(ids), sizes); err != nil {
		return fmt.Errorf("insert manifest: %w", err)
	}
	return nil
}

// AddRefs raises the reference count of every blob of entries by the number of
// times the blob appears in them.
func (t *Tx) AddRefs(ctx context.Context, entries []ManifestEntry) error {
	if len(entries) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(entries))
	for i, e := range entries {
		ids[i] = e.BlobID
	}
	if _, err := t.tx.Exec(ctx,
		`INSERT INTO blob_refs (blob_id, ref_count)
		 SELECT blob_id, count(*)::integer FROM unnest($1::uuid[]) AS blob_id GROUP BY blob_id
		 ON CONFLICT (blob_id) DO UPDATE SET ref_count = blob_refs.ref_count + EXCLUDED.ref_count`,
		uuidArray(ids)); err != nil {
		return fmt.Errorf("add blob refs: %w", err)
	}
	return nil
}

// DropManifest removes the manifest of an object and releases one reference of
// each of its entries. It returns the ids of the new outbox rows.
func (t *Tx) DropManifest(ctx context.Context, objectID int64) ([]int64, error) {
	blobs, err := t.manifestBlobs(ctx, objectID)
	if err != nil {
		return nil, err
	}
	outboxIDs, err := t.ReleaseBlobs(ctx, blobs)
	if err != nil {
		return nil, err
	}
	if _, err := t.tx.Exec(ctx, `DELETE FROM manifest_entries WHERE object_id = $1`, objectID); err != nil {
		return nil, fmt.Errorf("delete manifest: %w", err)
	}
	return outboxIDs, nil
}

// manifestBlobs returns the blob of every entry of a manifest, one id per entry.
func (t *Tx) manifestBlobs(ctx context.Context, objectID int64) ([]uuid.UUID, error) {
	rows, err := t.tx.Query(ctx, `SELECT blob_id FROM manifest_entries WHERE object_id = $1`, objectID)
	if err != nil {
		return nil, fmt.Errorf("select manifest blobs: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan manifest blob: %w", err)
		}
		out = append(out, uuid.UUID(id.Bytes))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read manifest blobs: %w", err)
	}
	return out, nil
}

// Manifest returns the entries of an object's manifest in order.
func (t *Tx) Manifest(ctx context.Context, objectID int64) ([]ManifestEntry, error) {
	rows, err := t.tx.Query(ctx,
		`SELECT blob_id, size FROM manifest_entries WHERE object_id = $1 ORDER BY position`, objectID)
	if err != nil {
		return nil, fmt.Errorf("select manifest: %w", err)
	}
	defer rows.Close()
	var out []ManifestEntry
	for rows.Next() {
		var id pgtype.UUID
		var e ManifestEntry
		if err := rows.Scan(&id, &e.Size); err != nil {
			return nil, fmt.Errorf("scan manifest entry: %w", err)
		}
		e.BlobID = uuid.UUID(id.Bytes)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	return out, nil
}

// ReleaseBlobs lowers the reference count of each blob by the number of times
// it appears in blobs. A blob whose count reaches zero loses its blob_refs row
// and gets a blob.delete outbox row in this same transaction. It returns the
// ids of the new outbox rows.
func (t *Tx) ReleaseBlobs(ctx context.Context, blobs []uuid.UUID) ([]int64, error) {
	if len(blobs) == 0 {
		return nil, nil
	}
	rows, err := t.tx.Query(ctx,
		`WITH counts AS (
		     SELECT blob_id, count(*)::integer AS n FROM unnest($1::uuid[]) AS blob_id GROUP BY blob_id
		 )
		 UPDATE blob_refs r SET ref_count = r.ref_count - counts.n
		 FROM counts WHERE r.blob_id = counts.blob_id
		 RETURNING r.blob_id, r.ref_count`, uuidArray(blobs))
	if err != nil {
		return nil, fmt.Errorf("lower blob refs: %w", err)
	}
	var unreferenced []uuid.UUID
	for rows.Next() {
		var id pgtype.UUID
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan blob ref: %w", err)
		}
		if count == 0 {
			unreferenced = append(unreferenced, uuid.UUID(id.Bytes))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read blob refs: %w", err)
	}
	if len(unreferenced) == 0 {
		return nil, nil
	}
	// INV OBJ-1: a blob.delete row is queued only here, in the transaction in which the reference count reaches zero.
	if _, err := t.tx.Exec(ctx,
		`DELETE FROM blob_refs WHERE blob_id = ANY($1::uuid[])`, uuidArray(unreferenced)); err != nil {
		return nil, fmt.Errorf("delete blob refs: %w", err)
	}
	if _, err := t.tx.Exec(ctx,
		`DELETE FROM blob_states WHERE blob_id = ANY($1::uuid[])`, uuidArray(unreferenced)); err != nil {
		return nil, fmt.Errorf("delete blob states: %w", err)
	}
	return t.queueBlobDeletes(ctx, unreferenced)
}

// queueBlobDeletes writes one blob.delete outbox row per blob and returns their ids.
func (t *Tx) queueBlobDeletes(ctx context.Context, blobs []uuid.UUID) ([]int64, error) {
	rows, err := t.tx.Query(ctx,
		`INSERT INTO outbox (kind, payload)
		 SELECT 'blob.delete', jsonb_build_object('blob_id', b::text) FROM unnest($1::uuid[]) AS b
		 RETURNING id`, uuidArray(blobs))
	if err != nil {
		return nil, fmt.Errorf("insert outbox: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan outbox id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read outbox ids: %w", err)
	}
	return ids, nil
}

// DeleteIntent removes the upload intent of a blob.
func (t *Tx) DeleteIntent(ctx context.Context, blobID uuid.UUID) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM upload_intents WHERE blob_id = $1`, blobID); err != nil {
		return fmt.Errorf("delete intent: %w", err)
	}
	return nil
}
