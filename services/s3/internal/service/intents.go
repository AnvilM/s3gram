package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"project/s3/internal/platform/wake"
)

// intentBatch is the number of stale intents taken per round of the cleaner.
const intentBatch = 100

// RunIntentCleaner deletes the blobs of abandoned uploads until ctx is
// cancelled. An intent that is older than IntentTTL belongs to a put that never
// committed: the commit transaction removes the intent. The cleaner asks
// blobstore to delete the blob and then removes the intent. It sleeps until the
// oldest intent becomes stale, and one IntentTTL when there is none.
func (s *Service) RunIntentCleaner(ctx context.Context) {
	runExpiry(ctx, "intent cleaner", s.sweepIntents)
}

// sweepIntents is one round of the cleaner: a batch of stale intents.
func (s *Service) sweepIntents(ctx context.Context) (time.Duration, error) {
	ids, err := s.repo.StaleIntents(ctx, s.opts.IntentTTL, intentBatch)
	if err != nil {
		return 0, fmt.Errorf("load stale intents: %w", err)
	}
	removed := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if err := s.blobs.Delete(ctx, id); err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "delete blob of a stale intent failed", "blob_id", id, "err", err)
			}
			continue
		}
		// INV OBJ-15: a stale intent is removed only after blobstore confirmed the deletion of its blob.
		if err := s.repo.DeleteIntent(ctx, id); err != nil {
			slog.ErrorContext(ctx, "remove stale intent failed", "blob_id", id, "err", err)
			continue
		}
		removed++
	}
	// An intent that could not be removed stays stale; back off instead of spinning on it.
	if removed < len(ids) {
		return 0, wake.ErrStalled
	}
	if len(ids) == intentBatch {
		return 0, nil
	}
	wait, ok, err := s.repo.NextStaleIntent(ctx, s.opts.IntentTTL)
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return s.opts.IntentTTL, nil
	}
	return wait, nil
}
