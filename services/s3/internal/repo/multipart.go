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

// ErrUploadNotFound reports that a multipart upload does not exist.
var ErrUploadNotFound = errors.New("multipart upload not found")

// Upload is a row of multipart_uploads.
type Upload struct {
	ID        uuid.UUID
	BucketID  int64
	Key       []byte
	Attrs     Attrs
	CreatedAt time.Time
}

// Part is a row of multipart_parts.
type Part struct {
	Number    int
	BlobID    uuid.UUID
	Size      int64
	MD5       []byte
	CreatedAt time.Time
}

// PartWrite is the part that UpsertPart writes.
type PartWrite struct {
	UploadID uuid.UUID
	Number   int
	BlobID   uuid.UUID
	Size     int64
	MD5      []byte
}

// UploadRange selects the uploads of one bucket ordered by key, creation time and id.
type UploadRange struct {
	BucketID int64
	// Lower is the lower key bound; it is included when LowerInclusive is set.
	Lower          []byte
	LowerInclusive bool
	// AfterUpload, when valid and Lower is exclusive, lets the uploads of the key Lower that follow it through.
	AfterUpload uuid.UUID
	// Upper is the exclusive upper key bound; nil means none.
	Upper []byte
	Limit int
}

const uploadColumns = `id, bucket_id, key, content_type, headers, metadata, created_at`

func scanUpload(row pgx.Row) (Upload, error) {
	var u Upload
	var id pgtype.UUID
	if err := row.Scan(&id, &u.BucketID, &u.Key, &u.Attrs.ContentType, &u.Attrs.Headers, &u.Attrs.Metadata, &u.CreatedAt); err != nil {
		return Upload{}, err
	}
	u.ID = uuid.UUID(id.Bytes)
	return u, nil
}

// InsertUpload records a new multipart upload.
func (t *Tx) InsertUpload(ctx context.Context, u Upload) error {
	if _, err := t.tx.Exec(ctx,
		`INSERT INTO multipart_uploads (id, bucket_id, key, content_type, headers, metadata)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		u.ID, u.BucketID, u.Key, u.Attrs.ContentType, orEmpty(u.Attrs.Headers), orEmpty(u.Attrs.Metadata)); err != nil {
		return fmt.Errorf("insert upload: %w", err)
	}
	return nil
}

// LockUpload reads the upload of a bucket and key and locks it: FOR UPDATE when
// exclusive, otherwise FOR SHARE. It returns ErrUploadNotFound.
func (t *Tx) LockUpload(ctx context.Context, bucketID int64, key []byte, id uuid.UUID, exclusive bool) (Upload, error) {
	query := `SELECT ` + uploadColumns + ` FROM multipart_uploads WHERE id = $1 AND bucket_id = $2 AND key = $3 FOR SHARE`
	if exclusive {
		query = `SELECT ` + uploadColumns + ` FROM multipart_uploads WHERE id = $1 AND bucket_id = $2 AND key = $3 FOR UPDATE`
	}
	u, err := scanUpload(t.tx.QueryRow(ctx, query, id, bucketID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, ErrUploadNotFound
	}
	if err != nil {
		return Upload{}, fmt.Errorf("lock upload: %w", err)
	}
	return u, nil
}

// LockUploadByID reads an upload by id and locks it FOR UPDATE. It returns ErrUploadNotFound.
func (t *Tx) LockUploadByID(ctx context.Context, id uuid.UUID) (Upload, error) {
	u, err := scanUpload(t.tx.QueryRow(ctx,
		`SELECT `+uploadColumns+` FROM multipart_uploads WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, ErrUploadNotFound
	}
	if err != nil {
		return Upload{}, fmt.Errorf("lock upload: %w", err)
	}
	return u, nil
}

// UpsertPart writes a part and returns the blob of the part it replaced, or
// uuid.Nil. The replaced row is locked first, so concurrent uploads of one part number are serialized.
func (t *Tx) UpsertPart(ctx context.Context, p PartWrite) (uuid.UUID, error) {
	var old pgtype.UUID
	err := t.tx.QueryRow(ctx,
		`SELECT blob_id FROM multipart_parts WHERE upload_id = $1 AND part_number = $2 FOR UPDATE`,
		p.UploadID, p.Number).Scan(&old)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("lock part: %w", err)
	}
	if _, err := t.tx.Exec(ctx,
		`INSERT INTO multipart_parts (upload_id, part_number, blob_id, size, md5)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (upload_id, part_number) DO UPDATE SET
		     blob_id = EXCLUDED.blob_id, size = EXCLUDED.size, md5 = EXCLUDED.md5, created_at = now()`,
		p.UploadID, p.Number, p.BlobID, p.Size, p.MD5); err != nil {
		return uuid.Nil, fmt.Errorf("upsert part: %w", err)
	}
	if old.Valid {
		return uuid.UUID(old.Bytes), nil
	}
	return uuid.Nil, nil
}

// Parts returns every part of an upload in part number order.
func (t *Tx) Parts(ctx context.Context, uploadID uuid.UUID) ([]Part, error) {
	rows, err := t.tx.Query(ctx,
		`SELECT part_number, blob_id, size, md5, created_at FROM multipart_parts
		 WHERE upload_id = $1 ORDER BY part_number`, uploadID)
	if err != nil {
		return nil, fmt.Errorf("select parts: %w", err)
	}
	return collectParts(rows)
}

// DeleteParts removes every part row of an upload and returns the blob of each.
func (t *Tx) DeleteParts(ctx context.Context, uploadID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := t.tx.Query(ctx,
		`DELETE FROM multipart_parts WHERE upload_id = $1 RETURNING blob_id`, uploadID)
	if err != nil {
		return nil, fmt.Errorf("delete parts: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan part blob: %w", err)
		}
		out = append(out, uuid.UUID(id.Bytes))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read part blobs: %w", err)
	}
	return out, nil
}

// DeleteUpload removes an upload row whose parts were deleted.
func (t *Tx) DeleteUpload(ctx context.Context, id uuid.UUID) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM multipart_uploads WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete upload: %w", err)
	}
	return nil
}

func collectParts(rows pgx.Rows) ([]Part, error) {
	defer rows.Close()
	var out []Part
	for rows.Next() {
		var p Part
		var id pgtype.UUID
		if err := rows.Scan(&p.Number, &id, &p.Size, &p.MD5, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan part: %w", err)
		}
		p.BlobID = uuid.UUID(id.Bytes)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read parts: %w", err)
	}
	return out, nil
}

// Upload returns the upload with the id of a bucket and key, or ErrBucketNotFound or ErrUploadNotFound.
func (r *Repo) Upload(ctx context.Context, bucket string, key []byte, id uuid.UUID) (Upload, error) {
	b, err := r.Bucket(ctx, bucket)
	if err != nil {
		return Upload{}, err
	}
	u, err := scanUpload(r.pool.QueryRow(ctx,
		`SELECT `+uploadColumns+` FROM multipart_uploads WHERE id = $1 AND bucket_id = $2 AND key = $3`,
		id, b.ID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, ErrUploadNotFound
	}
	if err != nil {
		return Upload{}, fmt.Errorf("select upload: %w", err)
	}
	return u, nil
}

// ListParts returns up to limit parts of an upload with a number above after, in number order.
func (r *Repo) ListParts(ctx context.Context, uploadID uuid.UUID, after, limit int) ([]Part, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT part_number, blob_id, size, md5, created_at FROM multipart_parts
		 WHERE upload_id = $1 AND part_number > $2 ORDER BY part_number LIMIT $3`, uploadID, after, limit)
	if err != nil {
		return nil, fmt.Errorf("select parts: %w", err)
	}
	return collectParts(rows)
}

// ListUploads returns up to q.Limit uploads of the range ordered by key, creation time and id.
func (r *Repo) ListUploads(ctx context.Context, q UploadRange) ([]Upload, error) {
	lower := q.Lower
	if lower == nil {
		lower = []byte{}
	}
	var after any
	if q.AfterUpload != uuid.Nil {
		after = q.AfterUpload
	}
	rows, err := r.pool.Query(ctx,
		`SELECT `+uploadColumns+` FROM multipart_uploads
		 WHERE bucket_id = $1 AND key >= $2
		   AND ($3 OR key <> $2 OR ($5::uuid IS NOT NULL AND (created_at, id) >
		        (SELECT m.created_at, m.id FROM multipart_uploads m WHERE m.id = $5::uuid)))
		   AND ($4::bytea IS NULL OR key < $4)
		 ORDER BY key, created_at, id LIMIT $6`,
		q.BucketID, lower, q.LowerInclusive, q.Upper, after, q.Limit)
	if err != nil {
		return nil, fmt.Errorf("select uploads: %w", err)
	}
	defer rows.Close()
	var out []Upload
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, fmt.Errorf("scan upload: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read uploads: %w", err)
	}
	return out, nil
}

// NextExpiredUpload returns the time until the oldest upload reaches age, zero when it has already. ok is false
// when there is no upload.
func (r *Repo) NextExpiredUpload(ctx context.Context, age time.Duration) (wait time.Duration, ok bool, err error) {
	return r.untilOldest(ctx,
		`SELECT EXTRACT(EPOCH FROM min(created_at) + make_interval(secs => $1::double precision) - now())::float8
		 FROM multipart_uploads`, age)
}

// ExpiredUploads returns the ids of up to limit uploads older than age, oldest first.
func (r *Repo) ExpiredUploads(ctx context.Context, age time.Duration, limit int) ([]uuid.UUID, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id FROM multipart_uploads
		 WHERE created_at < now() - make_interval(secs => $1::double precision)
		 ORDER BY created_at LIMIT $2`, age.Seconds(), limit)
	if err != nil {
		return nil, fmt.Errorf("select expired uploads: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan upload id: %w", err)
		}
		out = append(out, uuid.UUID(id.Bytes))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read upload ids: %w", err)
	}
	return out, nil
}
