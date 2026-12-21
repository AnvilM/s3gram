package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"project/s3/internal/platform/events"
	"project/s3/internal/repo"
)

// ApplyBlobEvent applies an entry of the stream of blob states. An entry that cannot be read is logged and
// skipped; the next reconciliation covers it.
func (s *Service) ApplyBlobEvent(ctx context.Context, m events.Message) error {
	id, idErr := uuid.Parse(m.Fields["blob_id"])
	rev, revErr := strconv.ParseInt(m.Fields["revision"], 10, 64)
	state := m.Fields["state"]
	if idErr != nil || revErr != nil || !knownBlobState(state) {
		slog.ErrorContext(ctx, "malformed blob event skipped", "entry", m.ID)
		return nil
	}
	return s.applyBlobState(ctx, repo.BlobState{BlobID: id, State: state, Revision: rev})
}

// applyBlobState records one state and delivers the outbox rows that an erasure queued.
func (s *Service) applyBlobState(ctx context.Context, st repo.BlobState) error {
	outboxIDs, err := s.repo.ApplyBlobState(ctx, st)
	if err != nil {
		return err
	}
	s.deliverAsync(ctx, outboxIDs)
	return nil
}

// ReconcileBlobStates reads every blob that blobstore lists as not ok, applies each page and then sets the other
// recorded blobs to ok, as far as the watermark of the first page covers them.
func (s *Service) ReconcileBlobStates(ctx context.Context) error {
	var (
		listed    []uuid.UUID
		watermark int64
		after     uuid.UUID
	)
	for first := true; ; first = false {
		page, err := s.blobs.States(ctx, after)
		if err != nil {
			return fmt.Errorf("read blob states: %w", err)
		}
		if first {
			watermark = page.Watermark
		}
		for _, item := range page.Items {
			if !knownBlobState(item.State) {
				return fmt.Errorf("blobstore lists an unknown state %q", item.State)
			}
			if err := s.applyBlobState(ctx, repo.BlobState{BlobID: item.ID, State: item.State, Revision: item.Revision}); err != nil {
				return err
			}
			listed = append(listed, item.ID)
		}
		if page.Next == uuid.Nil {
			break
		}
		after = page.Next
	}
	return s.repo.ResetBlobStates(ctx, listed, watermark)
}

func knownBlobState(state string) bool {
	return state == repo.BlobOK || state == repo.BlobUnavailable || state == repo.BlobHidden || state == repo.BlobErased
}
