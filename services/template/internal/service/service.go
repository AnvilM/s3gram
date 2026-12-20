// Package service holds the business logic of the template service.
package service

import (
	"context"

	"project/template/internal/repo"
)

// Service is the business logic of the template service.
type Service struct {
	repo *repo.Repo
}

// New creates a Service.
func New(r *repo.Repo) *Service {
	return &Service{repo: r}
}

// Health pings the database.
func (s *Service) Health(ctx context.Context) error { return s.repo.Ping(ctx) }
