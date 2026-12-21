package service

import (
	"context"
	"errors"

	"project/s3/internal/repo"
	"project/s3/internal/s3err"
)

// noSuchBucket is the NoSuchBucket error.
func noSuchBucket() *s3err.Error {
	return s3err.New(s3err.NoSuchBucket, "The specified bucket does not exist.")
}

// CreateBucket creates a bucket. An existing name is BucketAlreadyOwnedByYou.
func (s *Service) CreateBucket(ctx context.Context, name string) error {
	if err := validateBucketName(name); err != nil {
		return err
	}
	if _, err := s.repo.CreateBucket(ctx, name); err != nil {
		if errors.Is(err, repo.ErrBucketExists) {
			return s3err.New(s3err.BucketAlreadyOwnedByYou, "Your previous request to create the named bucket succeeded and you already own it.")
		}
		return err
	}
	return nil
}

// DeleteBucket removes a bucket that holds no unfinished upload and no object but hidden ones, which it erases.
func (s *Service) DeleteBucket(ctx context.Context, name string) error {
	var outboxIDs []int64
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, name, true)
		if err != nil {
			return err
		}
		// The hidden objects are taken once: exactly these are erased, any other object blocks.
		hidden, err := tx.HiddenObjects(ctx, b.ID)
		if err != nil {
			return err
		}
		has, err := tx.BucketHasObjects(ctx, b.ID, hidden)
		if err != nil {
			return err
		}
		if has {
			return repo.ErrBucketNotEmpty
		}
		// INV OBJ-3: the manifest drops, the reference counts and the outbox rows are one transaction.
		for _, id := range hidden {
			released, err := tx.DropManifest(ctx, id)
			if err != nil {
				return err
			}
			outboxIDs = append(outboxIDs, released...)
			if err := tx.DeleteObject(ctx, id); err != nil {
				return err
			}
		}
		return tx.DeleteBucket(ctx, b.ID)
	})
	switch {
	case errors.Is(err, repo.ErrBucketNotFound):
		return noSuchBucket()
	case errors.Is(err, repo.ErrBucketNotEmpty):
		return s3err.New(s3err.BucketNotEmpty, "The bucket you tried to delete is not empty.")
	case err != nil:
		return err
	}
	s.deliverAsync(ctx, outboxIDs)
	return nil
}

// HeadBucket checks that a bucket exists.
func (s *Service) HeadBucket(ctx context.Context, name string) error {
	_, err := s.bucket(ctx, name)
	return err
}

// Buckets lists every bucket ordered by name.
func (s *Service) Buckets(ctx context.Context) ([]repo.Bucket, error) {
	return s.repo.Buckets(ctx)
}

// bucket returns a bucket row or the NoSuchBucket error.
func (s *Service) bucket(ctx context.Context, name string) (repo.Bucket, error) {
	b, err := s.repo.Bucket(ctx, name)
	if errors.Is(err, repo.ErrBucketNotFound) {
		return repo.Bucket{}, noSuchBucket()
	}
	if err == nil {
		sawBucket(ctx)
	}
	return b, err
}
