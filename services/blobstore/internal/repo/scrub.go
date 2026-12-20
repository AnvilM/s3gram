package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ScrubState is where the scrub stands: the last group it finished in the
// current pass, and when the pass started (nil before the first pass).
type ScrubState struct {
	LastGroupID   int64
	PassStartedAt *time.Time
}

// Group is a row of file_groups.
type Group struct {
	ID   int64
	Size int64
}

// GroupChunk is a chunk of a group as the scrub checks it.
type GroupChunk struct {
	BlobID           uuid.UUID
	Index            int
	Offset           int64
	Size             int64
	CiphertextSHA256 []byte
}

// ScrubState returns the single row of scrub_state.
func (r *Repo) ScrubState(ctx context.Context) (ScrubState, error) {
	var st ScrubState
	if err := r.pool.QueryRow(ctx, `SELECT last_group_id, pass_started_at FROM scrub_state`).
		Scan(&st.LastGroupID, &st.PassStartedAt); err != nil {
		return ScrubState{}, fmt.Errorf("select scrub state: %w", err)
	}
	return st, nil
}

// StartScrubPass begins a pass at the first group.
func (r *Repo) StartScrubPass(ctx context.Context, at time.Time) error {
	if _, err := r.pool.Exec(ctx, `UPDATE scrub_state SET last_group_id = 0, pass_started_at = $1`, at); err != nil {
		return fmt.Errorf("start scrub pass: %w", err)
	}
	return nil
}

// SetScrubCursor records the last group the scrub finished.
func (r *Repo) SetScrubCursor(ctx context.Context, groupID int64) error {
	if _, err := r.pool.Exec(ctx, `UPDATE scrub_state SET last_group_id = $1`, groupID); err != nil {
		return fmt.Errorf("set scrub cursor: %w", err)
	}
	return nil
}

// NextGroup returns the first group after the id that still holds a chunk of a
// blob that is not deleted. A group that only holds chunks of deleted blobs
// waits for the purge and needs no check.
func (r *Repo) NextGroup(ctx context.Context, after int64) (Group, bool, error) {
	var g Group
	err := r.pool.QueryRow(ctx, `
SELECT g.id, g.size
FROM file_groups g
WHERE g.id > $1
  AND EXISTS (
      SELECT 1 FROM chunks c JOIN blobs b ON b.id = c.blob_id
      WHERE c.group_id = g.id AND b.state <> 'deleted')
ORDER BY g.id
LIMIT 1`, after).Scan(&g.ID, &g.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return Group{}, false, nil
	}
	if err != nil {
		return Group{}, false, fmt.Errorf("select next group: %w", err)
	}
	return g, true, nil
}

// GroupChunks returns the chunks that refer to a group, in the order of their offsets.
func (r *Repo) GroupChunks(ctx context.Context, groupID int64) ([]GroupChunk, error) {
	rows, err := r.pool.Query(ctx, `
SELECT blob_id, idx, group_offset, stored_size, ciphertext_sha256
FROM chunks
WHERE group_id = $1
ORDER BY group_offset`, groupID)
	if err != nil {
		return nil, fmt.Errorf("select group chunks: %w", err)
	}
	defer rows.Close()
	var out []GroupChunk
	for rows.Next() {
		var c GroupChunk
		if err := rows.Scan(&c.BlobID, &c.Index, &c.Offset, &c.Size, &c.CiphertextSHA256); err != nil {
			return nil, fmt.Errorf("scan group chunk: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read group chunks: %w", err)
	}
	return out, nil
}

// AddReplica records a new file of a group in the state ok, stored for the
// given copy pool. It reports false and records nothing when no chunk refers
// to the group any more, because the purge may have removed it meanwhile.
func (r *Repo) AddReplica(ctx context.Context, groupID int64, pool string, l Location) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
INSERT INTO stored_files (group_id, bot_id, chat_id, message_id, file_id, file_unique_id, pool, state)
SELECT $1, $2, $3, $4, $5, $6, $7, 'ok'
WHERE EXISTS (SELECT 1 FROM chunks WHERE group_id = $1)`,
		groupID, l.BotID, l.ChatID, l.MessageID, l.FileID, l.FileUniqueID, pool)
	if err != nil {
		return false, fmt.Errorf("insert replica: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// DeleteStoredFile removes the row of one stored file.
func (r *Repo) DeleteStoredFile(ctx context.Context, fileID int64) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM stored_files WHERE id = $1`, fileID); err != nil {
		return fmt.Errorf("delete stored file: %w", err)
	}
	return nil
}
