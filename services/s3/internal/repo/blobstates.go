package repo

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// Availability states of a blob, as blobstore publishes them.
const (
	BlobOK          = "ok"
	BlobUnavailable = "unavailable"
	BlobHidden      = "hidden"
)

// BlobState is the availability of a blob at a revision of blobstore.
type BlobState struct {
	BlobID   uuid.UUID
	State    string
	Revision int64
}

// ApplyBlobState records the state of a blob that the catalog references or intends to reference, when its
// revision is higher than the recorded one. Any other state changes nothing.
func (r *Repo) ApplyBlobState(ctx context.Context, s BlobState) error {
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
		return fmt.Errorf("apply blob state: %w", err)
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
