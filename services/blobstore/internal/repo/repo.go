// Package repo is the PostgreSQL access layer of the blobstore service.
package repo

import (
	"context"
	"errors"
	"fmt"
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
	// ErrNotFound reports that a blob does not exist.
	ErrNotFound = errors.New("blob not found")
)

// Repo is the PostgreSQL access layer.
type Repo struct {
	pool *pgxpool.Pool
}

// New creates a Repo on top of pool.
func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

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
	Size       int64
	WrappedKey []byte
}

// NewChunk is a chunk of a stored file group.
type NewChunk struct {
	BlobID           uuid.UUID
	Index            int
	PlaintextSize    int
	StoredSize       int
	CiphertextSHA256 []byte
	// GroupOffset is where the chunk starts inside every file of the group.
	GroupOffset int64
}

// NewFile is an uploaded copy of a stored file and the pool it was stored for.
type NewFile struct {
	Location Location
	// Pool is the name of the copy pool the file belongs to.
	Pool string
}

// NewGroup is one stored file, as uploaded to every location in Files, with
// the chunks it holds.
type NewGroup struct {
	Size   int64
	Files  []NewFile
	Chunks []NewChunk
	// RepairNow makes the group due for the replicator at once.
	RepairNow bool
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
func (r *Repo) CreateBlob(ctx context.Context, id uuid.UUID, wrappedKey []byte) error {
	tag, err := r.pool.Exec(ctx,
		`INSERT INTO blobs (id, state, wrapped_key) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		id, StateWriting, wrappedKey)
	if err != nil {
		return fmt.Errorf("insert blob: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrExists
	}
	return nil
}

// InsertGroup records an uploaded stored file with its chunks in one transaction.
func (r *Repo) InsertGroup(ctx context.Context, g NewGroup) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var groupID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO file_groups (size, repair_due_at) VALUES ($1, CASE WHEN $2 THEN now() END) RETURNING id`,
		g.Size, g.RepairNow).Scan(&groupID); err != nil {
		return fmt.Errorf("insert file group: %w", err)
	}
	for _, f := range g.Files {
		l := f.Location
		if _, err := tx.Exec(ctx,
			`INSERT INTO stored_files (group_id, bot_id, chat_id, message_id, file_id, file_unique_id, pool, state)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, 'ok')`,
			groupID, l.BotID, l.ChatID, l.MessageID, l.FileID, l.FileUniqueID, f.Pool); err != nil {
			return fmt.Errorf("insert stored file: %w", err)
		}
	}
	for _, c := range g.Chunks {
		if _, err := tx.Exec(ctx,
			`INSERT INTO chunks (blob_id, idx, plaintext_size, stored_size, ciphertext_sha256, group_id, group_offset)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			c.BlobID, c.Index, c.PlaintextSize, c.StoredSize, c.CiphertextSHA256, groupID, c.GroupOffset); err != nil {
			return fmt.Errorf("insert chunk: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// MarkFileBad marks a stored file that failed verification or could not be found.
func (r *Repo) MarkFileBad(ctx context.Context, fileID int64) error {
	if _, err := r.pool.Exec(ctx, `UPDATE stored_files SET state = $2 WHERE id = $1`, fileID, FileBad); err != nil {
		return fmt.Errorf("mark stored file bad: %w", err)
	}
	return nil
}

// MarkStored completes a blob that is still being written. It reports false when
// the blob is not in state writing any more (it was deleted meanwhile).
func (r *Repo) MarkStored(ctx context.Context, id uuid.UUID, size int64, md5, sha256 []byte) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE blobs SET state = $2, plaintext_size = $3, md5 = $4, sha256 = $5
		 WHERE id = $1 AND state = $6`,
		id, StateStored, size, md5, sha256, StateWriting)
	if err != nil {
		return false, fmt.Errorf("mark blob stored: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// MarkDeleted sets a blob deleted and drops its wrapped key in one statement.
// It is idempotent and succeeds for an unknown id.
func (r *Repo) MarkDeleted(ctx context.Context, id uuid.UUID) error {
	// INV BLB-4: the state change and the loss of the wrapped key are one transaction.
	if _, err := r.pool.Exec(ctx,
		`UPDATE blobs SET state = $2, deleted_at = now(), wrapped_key = NULL
		 WHERE id = $1 AND state <> $2`,
		id, StateDeleted); err != nil {
		return fmt.Errorf("mark blob deleted: %w", err)
	}
	return nil
}

// Blob returns a blob row, or ErrNotFound.
func (r *Repo) Blob(ctx context.Context, id uuid.UUID) (Blob, error) {
	var b Blob
	err := r.pool.QueryRow(ctx,
		`SELECT state, COALESCE(plaintext_size, 0), COALESCE(wrapped_key, ''::bytea) FROM blobs WHERE id = $1`,
		id).Scan(&b.State, &b.Size, &b.WrappedKey)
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
	ID    int64
	State string
	// Pool is the name of the copy pool the file was stored for.
	Pool     string
	Location Location
}

// PurgeChunks deletes the chunks of up to limit blobs that were marked deleted
// before the instant before and still have chunks, in one statement. It returns
// the number of blobs it cleared. The blob rows stay as tombstones.
func (r *Repo) PurgeChunks(ctx context.Context, before time.Time, limit int) (int, error) {
	// INV BLB-8: only a blob marked deleted before the start of the last successful snapshot is selected.
	var blobs int
	err := r.pool.QueryRow(ctx, `
WITH picked AS (
    SELECT b.id
    FROM blobs b
    WHERE b.state = $1
      AND b.deleted_at < $2
      AND EXISTS (SELECT 1 FROM chunks c WHERE c.blob_id = b.id)
    ORDER BY b.deleted_at, b.id
    LIMIT $3
), removed AS (
    DELETE FROM chunks WHERE blob_id IN (SELECT id FROM picked) RETURNING blob_id
)
SELECT count(DISTINCT blob_id) FROM removed`, StateDeleted, before, limit).Scan(&blobs)
	if err != nil {
		return 0, fmt.Errorf("purge chunks: %w", err)
	}
	return blobs, nil
}

// ChunklessGroups returns up to limit file groups that no chunk refers to.
func (r *Repo) ChunklessGroups(ctx context.Context, limit int) ([]int64, error) {
	rows, err := r.pool.Query(ctx, `
SELECT g.id
FROM file_groups g
WHERE NOT EXISTS (SELECT 1 FROM chunks c WHERE c.group_id = g.id)
ORDER BY g.id
LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("select chunkless groups: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan group: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read groups: %w", err)
	}
	return ids, nil
}

// GroupFiles returns every stored file of a group, whatever its state.
func (r *Repo) GroupFiles(ctx context.Context, groupID int64) ([]StoredFile, error) {
	rows, err := r.pool.Query(ctx, `
SELECT id, state, pool, bot_id, chat_id, message_id, file_id, file_unique_id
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
		if err := rows.Scan(&f.ID, &f.State, &f.Pool, &l.BotID, &l.ChatID, &l.MessageID, &l.FileID, &l.FileUniqueID); err != nil {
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
