// Package service holds the rules of s3: bucket and key rules,
// the catalog operations, the write path with blob liveness, listing and the
// background cleaners.
package service

import (
	"context"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	blobservice "s3gram/internal/blobstore/service"
	"s3gram/internal/s3/repo"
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
	// AdmissionMaxWait is the longest wait for a send limit with which an upload is accepted.
	AdmissionMaxWait time.Duration
	// ReadLimitWait is the longest total wait for send limits before a later blob of a running download.
	ReadLimitWait time.Duration
}

// Blobs is what s3 needs of blobstore: the data of the objects. Its errors are those of blobstore/service.
type Blobs interface {
	// Write stores the stream under a new blob id.
	Write(ctx context.Context, id uuid.UUID, body io.Reader) (blobservice.Written, error)
	// Read returns length bytes of a blob starting at offset; the caller closes the body.
	Read(ctx context.Context, id uuid.UUID, offset, length int64) (blobservice.Stream, error)
	// Capacity returns the wait until a new write can be sent.
	Capacity(ctx context.Context) (time.Duration, error)
	// Delete deletes a blob; an unknown one is not an error.
	Delete(ctx context.Context, id uuid.UUID) error
	// DeleteTx deletes blobs in the transaction of a catalog change; NotifyPurge follows its commit.
	DeleteTx(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error
	NotifyPurge()
}

// Service is the business logic of s3.
type Service struct {
	repo  *repo.Repo
	blobs Blobs
	opts  Options
}

// New creates a Service.
func New(r *repo.Repo, blobs Blobs, opts Options) *Service {
	return &Service{repo: r, blobs: blobs, opts: opts}
}

// Region is the configured region name.
func (s *Service) Region() string { return s.opts.Region }
