package service

import (
	"context"

	"github.com/google/uuid"

	"s3gram/internal/s3/repo"
)

// inReleaseTx runs a catalog change that can release blobs. fn returns the blobs that lost their last reference;
// they are deleted in the same transaction, and the purger is woken after the commit.
func (s *Service) inReleaseTx(ctx context.Context, fn func(tx *repo.Tx) ([]uuid.UUID, error)) error {
	released := 0
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		ids, err := fn(tx)
		if err != nil || len(ids) == 0 {
			return err
		}
		released = len(ids)
		return s.blobs.DeleteTx(ctx, tx.Pgx(), ids)
	})
	if err == nil && released > 0 {
		s.blobs.NotifyPurge()
	}
	return err
}
