// Package repo is the PostgreSQL access layer of the blobstore service.
package repo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Blob states.
const (
	StateWriting = "writing"
	StateStored  = "stored"
	StateDeleted = "deleted"
)

var (
	// ErrExists reports that a blob with the id already exists.
	ErrExists = errors.New("blob already exists")
	// ErrNotWriting reports that no blob of the chunks of a file is being written any more.
	ErrNotWriting = errors.New("blob is not being written")
	// ErrNotFound reports that a blob does not exist.
	ErrNotFound = errors.New("blob not found")
)

// Repo is the PostgreSQL access layer.
type Repo struct {
	pool *pgxpool.Pool
	// dirty is called after a change that made groups dirty is committed.
	dirty func()
	// due is called after a committed change that makes a group due for repair or changes when it is due.
	due func()
	// purgeable is called after a committed change that leaves work for the purge.
	purgeable func()
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool, dirty: func() {}, due: func() {}, purgeable: func() {}} }

// OnDirty sets the function that is called after a change of the files of a group. It is set before the Repo is used.
func (r *Repo) OnDirty(f func()) { r.dirty = f }

// OnDue sets the function that is called after a group was scheduled for repair. It is set before the Repo is used.
func (r *Repo) OnDue(f func()) { r.due = f }

// OnPurgeable sets the function that is called after a change that leaves work for the purge. It is set before
// the Repo is used.
func (r *Repo) OnPurgeable(f func()) { r.purgeable = f }

// Ping checks the database connection.
func (r *Repo) Ping(ctx context.Context) error { return r.pool.Ping(ctx) }

// Location is where one stored file lives in Telegram, as tgpool reported it.
type Location struct {
	BotID        int64
	ChatID       int64
	MessageID    int64
	FileID       string
	FileUniqueID string
}

// Blob is a row of blobs. Size is zero and WrappedKey is empty when the column is null.
type Blob struct {
	State      string
	Bucket     string
	Size       int64
	WrappedKey []byte
}

// NewChunk is a chunk of a stored file group.
type NewChunk struct {
	BlobID        uuid.UUID
	Index         int
	PlaintextSize int
	StoredSize    int
	// GroupOffset is where the chunk starts inside every file of the group.
	GroupOffset int64
}

// NewGroup is one stored file, as uploaded to every location in Files, with
// the chunks it holds. A group with chunks is due for the replicator at once.
type NewGroup struct {
	// Bucket is the bucket of the blobs of every chunk; empty for a group without chunks.
	Bucket string
	Size   int64
	// Packed says that the packer built the file of the chunks of small blobs.
	Packed bool
	Files  []Location
	Chunks []NewChunk
}

// File is one stored file of a group that can be read.
type File struct {
	ID       int64
	Location Location
}

// ChunkRef is a chunk that overlaps a requested range, with the readable files of its group.
type ChunkRef struct {
	Index         int
	PlaintextSize int
	StoredSize    int
	// GroupOffset is where the chunk starts inside the stored file.
	GroupOffset int64
	// Start is the plaintext offset of the chunk inside the blob.
	Start int64
	// Files are the files of the group in the state ok, in id order; never empty.
	Files []File
}

// CreateBlob inserts a blob in state writing. It returns ErrExists when the id is taken.
func (r *Repo) CreateBlob(ctx context.Context, id uuid.UUID, bucket string, wrappedKey []byte) error {
	tag, err := r.pool.Exec(ctx,
		`INSERT INTO blobs (id, state, bucket, wrapped_key) VALUES ($1, $2, $3, $4) ON CONFLICT (id) DO NOTHING`,
		id, StateWriting, bucket, wrappedKey)
	if err != nil {
		return fmt.Errorf("insert blob: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrExists
	}
	return nil
}

// InsertGroup records an uploaded stored file with its chunks in one transaction. A chunk whose blob is not being
// written any more is left out and its blob is reported in refused. When that leaves a file that had chunks without
// any, nothing is recorded and the error is ErrNotWriting.
func (r *Repo) InsertGroup(ctx context.Context, g NewGroup) (refused map[uuid.UUID]bool, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	chunks, refused, err := writableChunks(ctx, tx, g.Chunks)
	if err != nil {
		return nil, err
	}
	if len(g.Chunks) > 0 && len(chunks) == 0 {
		return nil, ErrNotWriting
	}

	var groupID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO file_groups (bucket, size, repair_due_at, availability_dirty, packed)
		 VALUES ($1, $2, CASE WHEN $3 THEN now() END, true, $4) RETURNING id`,
		g.Bucket, g.Size, len(chunks) > 0, g.Packed).Scan(&groupID); err != nil {
		return nil, fmt.Errorf("insert file group: %w", err)
	}
	for _, l := range g.Files {
		if _, err := tx.Exec(ctx,
			`INSERT INTO stored_files (group_id, bot_id, chat_id, message_id, file_id, file_unique_id, state)
			 VALUES ($1, $2, $3, $4, $5, $6, 'ok')`,
			groupID, l.BotID, l.ChatID, l.MessageID, l.FileID, l.FileUniqueID); err != nil {
			return nil, fmt.Errorf("insert stored file: %w", err)
		}
	}
	for _, c := range chunks {
		if _, err := tx.Exec(ctx,
			`INSERT INTO chunks (blob_id, idx, plaintext_size, stored_size, group_id, group_offset)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
			c.BlobID, c.Index, c.PlaintextSize, c.StoredSize, groupID, c.GroupOffset); err != nil {
			return nil, fmt.Errorf("insert chunk: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	r.dirty()
	if len(chunks) == 0 {
		r.purgeable()
	} else {
		r.due()
	}
	return refused, nil
}

// writableChunks returns the chunks whose blob is still being written and locks those blobs until the
// transaction ends, so that none is deleted while its chunk is recorded.
func writableChunks(ctx context.Context, tx pgx.Tx, chunks []NewChunk) ([]NewChunk, map[uuid.UUID]bool, error) {
	if len(chunks) == 0 {
		return nil, nil, nil
	}
	ids := make([]uuid.UUID, len(chunks))
	for i, c := range chunks {
		ids[i] = c.BlobID
	}
	rows, err := tx.Query(ctx, `SELECT id FROM blobs WHERE id = ANY($1) AND state = $2 ORDER BY id FOR SHARE`, ids, StateWriting)
	if err != nil {
		return nil, nil, fmt.Errorf("lock blobs of chunks: %w", err)
	}
	writing, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, nil, fmt.Errorf("read blobs of chunks: %w", err)
	}
	var out []NewChunk
	refused := map[uuid.UUID]bool{}
	for _, c := range chunks {
		if slices.Contains(writing, c.BlobID) {
			out = append(out, c)
		} else {
			refused[c.BlobID] = true
		}
	}
	return out, refused, nil
}

// MarkFileBad marks a stored file that failed verification or could not be found.
func (r *Repo) MarkFileBad(ctx context.Context, fileID int64) error {
	if _, err := r.pool.Exec(ctx, `
WITH marked AS (UPDATE stored_files SET state = $2 WHERE id = $1 RETURNING group_id)
UPDATE file_groups SET availability_dirty = true WHERE id IN (SELECT group_id FROM marked)`, fileID, FileBad); err != nil {
		return fmt.Errorf("mark stored file bad: %w", err)
	}
	r.dirty()
	return nil
}

// MarkStored completes a blob that is still being written and makes its groups dirty, because their files may
// have changed while the blob did not count yet. It reports false when the blob is not in state writing any more
// (it was deleted meanwhile).
func (r *Repo) MarkStored(ctx context.Context, id uuid.UUID, size int64, md5, sha256 []byte) (bool, error) {
	var stored int
	err := r.pool.QueryRow(ctx, `
WITH completed AS (
    UPDATE blobs SET state = $2, plaintext_size = $3, md5 = $4, sha256 = $5
    WHERE id = $1 AND state = $6
    RETURNING id
), flagged AS (
    UPDATE file_groups SET availability_dirty = true
    WHERE id IN (SELECT group_id FROM chunks WHERE blob_id IN (SELECT id FROM completed))
)
SELECT count(*) FROM completed`, id, StateStored, size, md5, sha256, StateWriting).Scan(&stored)
	if err != nil {
		return false, fmt.Errorf("mark blob stored: %w", err)
	}
	r.dirty()
	if stored == 0 {
		// The blob was deleted while it was written; its chunks may have been recorded after the last purge.
		r.purgeable()
	}
	return stored == 1, nil
}

// MarkDeleted sets a blob deleted, drops its wrapped key in the same statement and acknowledges its erasure.
// It is idempotent and succeeds for an unknown id.
func (r *Repo) MarkDeleted(ctx context.Context, id uuid.UUID) error {
	// INV BLB-4: the state change and the loss of the wrapped key are one transaction.
	if _, err := r.pool.Exec(ctx, `
UPDATE blobs SET state = $2, deleted_at = COALESCE(deleted_at, now()), wrapped_key = NULL,
    availability = CASE WHEN availability = 'erased' THEN 'ok' ELSE availability END
WHERE id = $1 AND (state <> $2 OR availability = 'erased')`, id, StateDeleted); err != nil {
		return fmt.Errorf("mark blob deleted: %w", err)
	}
	r.purgeable()
	return nil
}

// AbandonBlob is MarkDeleted for a write that failed: it acknowledges no erasure, which is the caller's to do.
func (r *Repo) AbandonBlob(ctx context.Context, id uuid.UUID) error {
	// INV BLB-4: the state change and the loss of the wrapped key are one transaction.
	if _, err := r.pool.Exec(ctx,
		`UPDATE blobs SET state = $2, deleted_at = now(), wrapped_key = NULL WHERE id = $1 AND state <> $2`,
		id, StateDeleted); err != nil {
		return fmt.Errorf("abandon blob: %w", err)
	}
	r.purgeable()
	return nil
}

// Blob returns a blob row, or ErrNotFound.
func (r *Repo) Blob(ctx context.Context, id uuid.UUID) (Blob, error) {
	var b Blob
	err := r.pool.QueryRow(ctx,
		`SELECT state, bucket, COALESCE(plaintext_size, 0), COALESCE(wrapped_key, ''::bytea) FROM blobs WHERE id = $1`,
		id).Scan(&b.State, &b.Bucket, &b.Size, &b.WrappedKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return Blob{}, ErrNotFound
	}
	if err != nil {
		return Blob{}, fmt.Errorf("select blob: %w", err)
	}
	return b, nil
}

// ChunksInRange returns the chunks of a blob that overlap the plaintext range
// [offset, end), in index order, each with the readable files of its group. A
// chunk without a readable file is absent from the result.
func (r *Repo) ChunksInRange(ctx context.Context, id uuid.UUID, offset, end int64) ([]ChunkRef, error) {
	rows, err := r.pool.Query(ctx, `
WITH sized AS (
    SELECT idx, plaintext_size, stored_size, group_id, group_offset,
           COALESCE(SUM(plaintext_size) OVER (ORDER BY idx ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0) AS plain_start
    FROM chunks
    WHERE blob_id = $1
)
SELECT idx, plaintext_size, stored_size, group_offset, plain_start, group_id
FROM sized
WHERE plain_start < $3 AND plain_start + plaintext_size > $2
ORDER BY idx`, id, offset, end)
	if err != nil {
		return nil, fmt.Errorf("select chunks: %w", err)
	}
	defer rows.Close()
	var (
		refs   []ChunkRef
		groups []int64
	)
	for rows.Next() {
		var (
			c       ChunkRef
			groupID int64
		)
		if err := rows.Scan(&c.Index, &c.PlaintextSize, &c.StoredSize, &c.GroupOffset, &c.Start, &groupID); err != nil {
			return nil, fmt.Errorf("scan chunk: %w", err)
		}
		refs = append(refs, c)
		groups = append(groups, groupID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read chunks: %w", err)
	}
	rows.Close()
	if len(refs) == 0 {
		return nil, nil
	}

	files, err := r.okFiles(ctx, groups)
	if err != nil {
		return nil, err
	}
	out := refs[:0]
	for i, c := range refs {
		if c.Files = files[groups[i]]; len(c.Files) > 0 {
			out = append(out, c)
		}
	}
	return out, nil
}

// okFiles returns the files in the state ok of the given groups, by group, in id order.
func (r *Repo) okFiles(ctx context.Context, groups []int64) (map[int64][]File, error) {
	rows, err := r.pool.Query(ctx, `
SELECT group_id, id, bot_id, chat_id, message_id, file_id, file_unique_id
FROM stored_files
WHERE group_id = ANY($1) AND state = 'ok'
ORDER BY id`, groups)
	if err != nil {
		return nil, fmt.Errorf("select stored files: %w", err)
	}
	defer rows.Close()
	out := make(map[int64][]File, len(groups))
	for rows.Next() {
		var (
			groupID int64
			f       File
		)
		l := &f.Location
		if err := rows.Scan(&groupID, &f.ID, &l.BotID, &l.ChatID, &l.MessageID, &l.FileID, &l.FileUniqueID); err != nil {
			return nil, fmt.Errorf("scan stored file: %w", err)
		}
		out[groupID] = append(out[groupID], f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read stored files: %w", err)
	}
	return out, nil
}

// States of a stored file.
const (
	FileOK  = "ok"
	FileBad = "bad"
)

// StoredFile is a stored file of a group, as tgpool gave its location.
type StoredFile struct {
	ID       int64
	State    string
	Location Location
}

// PurgeChunks deletes the chunks of up to limit blobs that are marked deleted
// and still have chunks, in one statement. It returns the number of blobs it
// cleared. The blob rows stay as tombstones.
func (r *Repo) PurgeChunks(ctx context.Context, limit int) (int, error) {
	var blobs int
	err := r.pool.QueryRow(ctx, `
WITH picked AS (
    SELECT b.id
    FROM blobs b
    WHERE b.state = $1
      AND EXISTS (SELECT 1 FROM chunks c WHERE c.blob_id = b.id)
    ORDER BY b.deleted_at, b.id
    LIMIT $2
), removed AS (
    DELETE FROM chunks WHERE blob_id IN (SELECT id FROM picked) RETURNING blob_id
)
SELECT count(DISTINCT blob_id) FROM removed`, StateDeleted, limit).Scan(&blobs)
	if err != nil {
		return 0, fmt.Errorf("purge chunks: %w", err)
	}
	return blobs, nil
}

// PurgeGroup is a file group that no chunk refers to and that is due for the purge.
type PurgeGroup struct {
	ID int64
	// Size is the size of each stored file of the group.
	Size int64
	// Attempts is the number of failed purges of the group.
	Attempts int
}

// ChunklessGroups returns up to limit file groups that no chunk refers to and whose purge is due.
func (r *Repo) ChunklessGroups(ctx context.Context, limit int) ([]PurgeGroup, error) {
	rows, err := r.pool.Query(ctx, `
SELECT g.id, g.size, g.purge_attempts
FROM file_groups g
WHERE NOT EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
  AND (g.purge_retry_at IS NULL OR g.purge_retry_at <= now())
ORDER BY g.id
LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("select chunkless groups: %w", err)
	}
	defer rows.Close()
	var groups []PurgeGroup
	for rows.Next() {
		var g PurgeGroup
		if err := rows.Scan(&g.ID, &g.Size, &g.Attempts); err != nil {
			return nil, fmt.Errorf("scan group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read groups: %w", err)
	}
	return groups, nil
}

// NextPurge returns the time until the earliest postponed purge of a group without chunks is due, zero when it
// is due already. ok is false when none is postponed.
func (r *Repo) NextPurge(ctx context.Context) (time.Duration, bool, error) {
	return r.untilDue(ctx, `
SELECT EXTRACT(EPOCH FROM min(g.purge_retry_at) - now())::float8
FROM file_groups g
WHERE g.purge_retry_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)`)
}

// untilDue runs a query of the seconds until the earliest due time, null when there is none.
func (r *Repo) untilDue(ctx context.Context, query string) (time.Duration, bool, error) {
	var seconds *float64
	if err := r.pool.QueryRow(ctx, query).Scan(&seconds); err != nil {
		return 0, false, fmt.Errorf("select next due time: %w", err)
	}
	if seconds == nil {
		return 0, false, nil
	}
	return max(time.Duration(*seconds*float64(time.Second)), 0), true, nil
}

// PostponePurge records a failed purge of a group and makes it due again after wait.
func (r *Repo) PostponePurge(ctx context.Context, groupID int64, attempts int, wait time.Duration) error {
	if _, err := r.pool.Exec(ctx, `
UPDATE file_groups SET purge_attempts = $2, purge_retry_at = now() + make_interval(secs => $3)
WHERE id = $1`, groupID, attempts, wait.Seconds()); err != nil {
		return fmt.Errorf("postpone purge: %w", err)
	}
	return nil
}

// GroupFiles returns every stored file of a group, whatever its state.
func (r *Repo) GroupFiles(ctx context.Context, groupID int64) ([]StoredFile, error) {
	rows, err := r.pool.Query(ctx, `
SELECT id, state, bot_id, chat_id, message_id, file_id, file_unique_id
FROM stored_files
WHERE group_id = $1
ORDER BY id`, groupID)
	if err != nil {
		return nil, fmt.Errorf("select group files: %w", err)
	}
	defer rows.Close()
	var files []StoredFile
	for rows.Next() {
		var f StoredFile
		l := &f.Location
		if err := rows.Scan(&f.ID, &f.State, &l.BotID, &l.ChatID, &l.MessageID, &l.FileID, &l.FileUniqueID); err != nil {
			return nil, fmt.Errorf("scan stored file: %w", err)
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read stored files: %w", err)
	}
	return files, nil
}

// DeleteGroup deletes the stored files of a group and the group row in one
// transaction. It does nothing when a chunk refers to the group again.
func (r *Repo) DeleteGroup(ctx context.Context, groupID int64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// INV BLB-11: a stored file and its group are deleted only while no chunk refers to the group.
	if _, err := tx.Exec(ctx, `
DELETE FROM stored_files s
WHERE s.group_id = $1 AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = s.group_id)`, groupID); err != nil {
		return fmt.Errorf("delete stored files: %w", err)
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM file_groups g
WHERE g.id = $1 AND NOT EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)`, groupID); err != nil {
		return fmt.Errorf("delete file group: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
