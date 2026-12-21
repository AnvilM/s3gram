package service

import (
	"context"

	"project/blobstore/internal/repo"
)

// Usage reports where the ok stored files are, the state of every namespace and how much repair is waiting.
// Before the pool health was read no group misses a copy.
func (s *Service) Usage(ctx context.Context) (repo.Usage, error) {
	need, _ := s.health.Requirements()
	return s.repo.Usage(ctx, need)
}
