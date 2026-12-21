package service

import (
	"context"

	"project/blobstore/internal/repo"
)

// Usage reports where the ok stored files are and how much repair is waiting.
func (s *Service) Usage(ctx context.Context) (repo.Usage, error) {
	return s.repo.Usage(ctx, s.health.Requirements())
}
