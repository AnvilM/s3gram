package service

import (
	"context"
	"log/slog"
	"time"
)

// intentBatch is the number of stale intents taken per round of the cleaner.
const intentBatch = 100

// RunIntentCleaner deletes the blobs of abandoned uploads until ctx is
// cancelled. An intent that is older than IntentTTL belongs to a put that never
// committed: the commit transaction removes the intent. The cleaner asks
// blobstore to delete the blob and then removes the intent. An error never stops the loop.
func (s *Service) RunIntentCleaner(ctx context.Context) {
	// INV OBJ-14: a worker stops only when its context is cancelled; an error ends a round, never the loop.
	t := time.NewTicker(s.opts.IntentSweepInterval)
	defer t.Stop()
	for {
		s.sweepIntents(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// sweepIntents works through the stale intents, one batch after another while batches are full.
func (s *Service) sweepIntents(ctx context.Context) {
	for ctx.Err() == nil {
		ids, err := s.repo.StaleIntents(ctx, s.opts.IntentTTL, intentBatch)
		if err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "load stale intents failed", "err", err)
			}
			return
		}
		removed := 0
		for _, id := range ids {
			if ctx.Err() != nil {
				return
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
		// An intent that could not be removed stays stale; stop instead of spinning on it.
		if len(ids) < intentBatch || removed < len(ids) {
			return
		}
	}
}
