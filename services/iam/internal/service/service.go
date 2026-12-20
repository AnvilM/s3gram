// Package service holds the business logic of the iam service.
package service

import (
	"context"
	"time"

	"project/iam/internal/repo"
	"project/iam/internal/secrets"
)

// Options are the settings of the Service that come from the configuration.
type Options struct {
	// Region is the one region that signatures must name.
	Region string
	// BaseDomain enables virtual-host addressing; empty means path-style only.
	BaseDomain string
	// MaxClockSkew bounds the difference between a request date and the clock.
	MaxClockSkew time.Duration
	// MasterToken is the secret of the master caller kind.
	MasterToken string
	// RootAccessKeyID and RootSecretAccessKey are the credentials of the root access key.
	RootAccessKeyID     string
	RootSecretAccessKey string
}

// Service is the business logic of the iam service.
type Service struct {
	repo *repo.Repo
	box  *secrets.Box
	opts Options
}

// New creates a Service.
func New(r *repo.Repo, box *secrets.Box, opts Options) *Service {
	return &Service{repo: r, box: box, opts: opts}
}

// Health pings the database.
func (s *Service) Health(ctx context.Context) error { return s.repo.Ping(ctx) }
