package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Availability states of a blob, as blobstore publishes them. The data of an erased blob is gone for good.
const (
	BlobOK          = "ok"
	BlobUnavailable = "unavailable"
	BlobHidden      = "hidden"
	BlobErased      = "erased"
)

// BlobState is the availability of a blob at a revision of blobstore.
type BlobState struct {
	BlobID   uuid.UUID
	State    string
	Revision int64
}

// ApplyBlobState records the state of a blob that the catalog references or intends to reference, when its
// revision is higher than the recorded one. Any other state changes nothing. The state erased removes what
// references the blob; the result holds the ids of the outbox rows that this queued.
func (r *Repo) ApplyBlobState(ctx context.Context, s BlobState) ([]int64, error) {
	if s.State == BlobErased {
		return r.applyErased(ctx, s)
	}
	// The reference row is locked, so that a state is not recorded while the last reference is being dropped. An
	// intent and a reference are read in one snapshot, which holds one of the two while a commit swaps them.
	if _, err := r.pool.Exec(ctx, `
WITH referenced AS (
    SELECT blob_id FROM blob_refs WHERE blob_id = $1 FOR SHARE
)
INSERT INTO blob_states (blob_id, state, revision)
SELECT $1::uuid, $2::text, $3::bigint
WHERE EXISTS (SELECT 1 FROM referenced)
   OR EXISTS (SELECT 1 FROM upload_intents WHERE blob_id = $1)
ON CONFLICT (blob_id) DO UPDATE SET state = EXCLUDED.state, revision = EXCLUDED.revision
WHERE blob_states.revision < EXCLUDED.revision`, s.BlobID, s.State, s.Revision); err != nil {
		return nil, fmt.Errorf("apply blob state: %w", err)
	}
	return nil, nil
}

// applyErased is the erasure of a blob, one transaction.
func (r *Repo) applyErased(ctx context.Context, s BlobState) ([]int64, error) {
	var outboxIDs []int64
	err := r.InTx(ctx, func(tx *Tx) error {
		var err error
		outboxIDs, err = tx.ApplyErased(ctx, s)
		return err
	})
	if err != nil {
		return nil, err
	}
	return outboxIDs, nil
}

// ApplyErased removes every object whose manifest references the blob, as DeleteObject does, and every
// multipart part that references it, and queues the blobs that lose their last reference. When only an upload
// intent references the blob, it records the state, so that the commit of the upload fails. A blob that nothing
// references and no intent names needs no action: its deletion is already queued.
func (t *Tx) ApplyErased(ctx context.Context, s BlobState) ([]int64, error) {
	// The intent is locked before anything else, the order in which CheckNotErased takes it, so that an erasure
	// and the commit of the same blob are ordered.
	var intent int
	err := t.tx.QueryRow(ctx, `SELECT 1 FROM upload_intents WHERE blob_id = $1 FOR UPDATE`, s.BlobID).Scan(&intent)
	hasIntent := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("lock intent: %w", err)
	}

	var outboxIDs []int64
	// A copy that commits while its source is locked adds an object that the first pass did not see, so the
	// passes repeat until nothing references the blob; each pass removes at least one object or part.
	for {
		objects, uploads, err := t.erasedReferrers(ctx, s.BlobID)
		if err != nil {
			return nil, err
		}
		if len(objects) == 0 && len(uploads) == 0 {
			break
		}
		released, err := t.eraseReferrers(ctx, s.BlobID, objects, uploads)
		if err != nil {
			return nil, err
		}
		outboxIDs = append(outboxIDs, released...)
	}

	if hasIntent {
		if _, err := t.tx.Exec(ctx, `
INSERT INTO blob_states (blob_id, state, revision) VALUES ($1, $2, $3)
ON CONFLICT (blob_id) DO UPDATE SET state = EXCLUDED.state, revision = EXCLUDED.revision
WHERE blob_states.revision < EXCLUDED.revision`, s.BlobID, s.State, s.Revision); err != nil {
			return nil, fmt.Errorf("record erased blob: %w", err)
		}
	}
	return outboxIDs, nil
}

// erasedReferrers returns the ids of the objects whose manifest references the blob and of the uploads that hold
// a part of it.
func (t *Tx) erasedReferrers(ctx context.Context, blob uuid.UUID) (objects []int64, uploads []uuid.UUID, err error) {
	rows, err := t.tx.Query(ctx, `SELECT DISTINCT object_id FROM manifest_entries WHERE blob_id = $1`, blob)
	if err != nil {
		return nil, nil, fmt.Errorf("select referencing objects: %w", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan referencing object: %w", err)
		}
		objects = append(objects, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read referencing objects: %w", err)
	}

	rows, err = t.tx.Query(ctx, `SELECT DISTINCT upload_id FROM multipart_parts WHERE blob_id = $1`, blob)
	if err != nil {
		return nil, nil, fmt.Errorf("select referencing uploads: %w", err)
	}
	for rows.Next() {
		var id pgtype.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan referencing upload: %w", err)
		}
		uploads = append(uploads, uuid.UUID(id.Bytes))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read referencing uploads: %w", err)
	}
	return objects, uploads, nil
}

// eraseReferrers locks the buckets, then the objects and uploads, in the order of the writers, and removes
// what still references the blob after the locks are held. It returns the ids of the new outbox rows.
func (t *Tx) eraseReferrers(ctx context.Context, blob uuid.UUID, objects []int64, uploads []uuid.UUID) ([]int64, error) {
	if _, err := t.tx.Exec(ctx, `
SELECT id FROM buckets WHERE id IN (
    SELECT bucket_id FROM objects WHERE id = ANY($1::bigint[])
    UNION
    SELECT bucket_id FROM multipart_uploads WHERE id = ANY($2::uuid[])
) ORDER BY id FOR SHARE`, objects, uuidArray(uploads)); err != nil {
		return nil, fmt.Errorf("lock buckets: %w", err)
	}
	if _, err := t.tx.Exec(ctx,
		`SELECT id FROM multipart_uploads WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, uuidArray(uploads)); err != nil {
		return nil, fmt.Errorf("lock uploads: %w", err)
	}
	locked, err := t.tx.Query(ctx, `
SELECT o.id FROM objects o
WHERE o.id = ANY($1::bigint[])
  AND EXISTS (SELECT 1 FROM manifest_entries m WHERE m.object_id = o.id AND m.blob_id = $2)
ORDER BY o.id FOR UPDATE OF o`, objects, blob)
	if err != nil {
		return nil, fmt.Errorf("lock referencing objects: %w", err)
	}
	var ids []int64
	for locked.Next() {
		var id int64
		if err := locked.Scan(&id); err != nil {
			locked.Close()
			return nil, fmt.Errorf("scan locked object: %w", err)
		}
		ids = append(ids, id)
	}
	locked.Close()
	if err := locked.Err(); err != nil {
		return nil, fmt.Errorf("read locked objects: %w", err)
	}

	var outboxIDs []int64
	// INV OBJ-21: an erased blob removes every object and part that references it, in one transaction.
	for _, id := range ids {
		released, err := t.DropManifest(ctx, id)
		if err != nil {
			return nil, err
		}
		outboxIDs = append(outboxIDs, released...)
		if err := t.DeleteObject(ctx, id); err != nil {
			return nil, err
		}
	}

	rows, err := t.tx.Query(ctx, `DELETE FROM multipart_parts WHERE blob_id = $1 RETURNING 1`, blob)
	if err != nil {
		return nil, fmt.Errorf("delete parts of erased blob: %w", err)
	}
	var parts []uuid.UUID
	for rows.Next() {
		var one int
		if err := rows.Scan(&one); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan deleted part: %w", err)
		}
		parts = append(parts, blob)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read deleted parts: %w", err)
	}
	// Each deleted part held one reference of the blob.
	released, err := t.ReleaseBlobs(ctx, parts)
	if err != nil {
		return nil, err
	}
	return append(outboxIDs, released...), nil
}

// CheckNotErased fails with ErrBlobErased when blobstore erased one of the blobs, which a commit has not
// referenced yet. It locks their intents first, the order in which ApplyErased takes them.
func (t *Tx) CheckNotErased(ctx context.Context, blobs []uuid.UUID) error {
	if _, err := t.tx.Exec(ctx,
		`SELECT blob_id FROM upload_intents WHERE blob_id = ANY($1::uuid[]) ORDER BY blob_id FOR UPDATE`, uuidArray(blobs)); err != nil {
		return fmt.Errorf("lock intents: %w", err)
	}
	var erased bool
	if err := t.tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM blob_states WHERE blob_id = ANY($1::uuid[]) AND state = 'erased')`,
		uuidArray(blobs)).Scan(&erased); err != nil {
		return fmt.Errorf("check erased blobs: %w", err)
	}
	if erased {
		return ErrBlobErased
	}
	return nil
}

// ResetBlobStates sets to ok, at the revision watermark, every blob that is not ok, is not in listed and has a
// revision up to watermark.
func (r *Repo) ResetBlobStates(ctx context.Context, listed []uuid.UUID, watermark int64) error {
	if _, err := r.pool.Exec(ctx, `
UPDATE blob_states SET state = 'ok', revision = $2
WHERE state <> 'ok' AND revision <= $2 AND blob_id <> ALL($1::uuid[])`, uuidArray(listed), watermark); err != nil {
		return fmt.Errorf("reset blob states: %w", err)
	}
	return nil
}
