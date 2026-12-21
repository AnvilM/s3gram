// Package service holds the rules of the s3 service: bucket and key rules,
// the catalog operations, the write path with blob liveness, listing and the
// background cleaners.
package service

import (
	"context"
	"time"

	"project/s3/internal/clients/blobstore"
	"project/s3/internal/outbox"
	"project/s3/internal/repo"
)

// Options are the settings of a Service.
type Options struct {
	// Region is the one region name the endpoint reports.
	Region string
	// MaxObjectBytes is the largest object a single put accepts.
	MaxObjectBytes int64
	// IntentTTL is the age after which an upload intent is considered abandoned.
	IntentTTL time.Duration
	// MultipartTTL is the age after which an unfinished multipart upload is aborted.
	MultipartTTL time.Duration
	// DeliverTimeout bounds the delivery of outbox rows right after a commit.
	DeliverTimeout time.Duration
	// AdmissionMaxWait is the longest wait for a send limit with which an upload is accepted.
	AdmissionMaxWait time.Duration
	// ReadLimitWait is the longest total wait for send limits before a later blob of a running download.
	ReadLimitWait time.Duration
}

// Service is the business logic of the s3 service.
type Service struct {
	repo   *repo.Repo
	blobs  *blobstore.Client
	outbox *outbox.Processor
	access *Access
	opts   Options
}

// New creates a Service.
func New(r *repo.Repo, blobs *blobstore.Client, ob *outbox.Processor, access *Access, opts Options) *Service {
	return &Service{repo: r, blobs: blobs, outbox: ob, access: access, opts: opts}
}

// Health pings the database.
func (s *Service) Health(ctx context.Context) error { return s.repo.Ping(ctx) }

// Region is the configured region name.
func (s *Service) Region() string { return s.opts.Region }
