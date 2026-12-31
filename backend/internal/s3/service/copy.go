package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"s3gram/internal/s3/repo"
	"s3gram/internal/s3/s3err"
)

// CopyParams describe one CopyObject.
type CopyParams struct {
	SrcBucket string
	SrcKey    []byte
	Bucket    string
	Key       []byte
	// Replace gives the copy the attributes in Attrs instead of the source's.
	Replace bool
	Attrs   repo.Attrs
	// Check evaluates the copy-source conditions against the locked source; its error is returned as is. It may be nil.
	Check func(src repo.Object) error
}

// CopyResult is the outcome of a CopyObject.
type CopyResult struct {
	// ETag is the ETag of the source, which the copy keeps.
	ETag         string
	LastModified time.Time
}

// CopyObject makes the object of Key a copy of the source object.
//
// No data moves: the new manifest lists the blobs of the source, and each gains a reference. In one transaction the
// two bucket rows are locked in the order of their names and then the two objects in the order of (bucket, key), so
// that opposite copies cannot deadlock. The source is locked FOR SHARE and the destination FOR UPDATE.
func (s *Service) CopyObject(ctx context.Context, p CopyParams) (CopyResult, error) {
	if err := validateKey(p.SrcKey); err != nil {
		return CopyResult{}, err
	}
	if err := validateKey(p.Key); err != nil {
		return CopyResult{}, err
	}
	same := p.SrcBucket == p.Bucket && bytes.Equal(p.SrcKey, p.Key)
	if same && !p.Replace {
		return CopyResult{}, s3err.New(s3err.InvalidRequest,
			"This copy request is illegal because it is trying to copy an object to itself without changing the object's metadata, storage class, website redirect location or encryption attributes.")
	}

	var result CopyResult
	err := s.inReleaseTx(ctx, func(tx *repo.Tx) ([]uuid.UUID, error) {
		srcBucket, dstBucket, err := lockCopyBuckets(ctx, tx, p.SrcBucket, p.Bucket)
		if err != nil {
			return nil, err
		}

		var src repo.Object
		lockSource := func() error {
			var err error
			if same {
				src, err = tx.LockObject(ctx, srcBucket.ID, p.SrcKey)
			} else {
				src, err = tx.LockObjectShared(ctx, srcBucket.ID, p.SrcKey)
			}
			if errors.Is(err, repo.ErrObjectNotFound) {
				return noSuchKey()
			}
			return err
		}
		lockDestination := func() error {
			if same {
				return nil
			}
			if _, err := tx.LockObject(ctx, dstBucket.ID, p.Key); err != nil && !errors.Is(err, repo.ErrObjectNotFound) {
				return err
			}
			return nil
		}
		first, second := lockSource, lockDestination
		if p.Bucket < p.SrcBucket || (p.Bucket == p.SrcBucket && bytes.Compare(p.Key, p.SrcKey) < 0) {
			first, second = second, first
		}
		if err := first(); err != nil {
			return nil, err
		}
		if err := second(); err != nil {
			return nil, err
		}

		hidden, err := tx.ObjectHidden(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		if hidden {
			return nil, noSuchKey()
		}
		if p.Check != nil {
			if err := p.Check(src); err != nil {
				return nil, err
			}
		}
		entries, err := tx.Manifest(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		attrs := src.Attrs
		if p.Replace {
			attrs = p.Attrs
		}

		// INV OBJ-3: the manifest swap, the reference counts and the blob deletions are one transaction.
		now := time.Now().UTC()
		objectID, err := tx.UpsertObject(ctx, repo.NewObject{
			BucketID:     dstBucket.ID,
			Key:          p.Key,
			Size:         src.Size,
			ETag:         src.ETag,
			Attrs:        attrs,
			LastModified: now,
		})
		if err != nil {
			return nil, err
		}
		// INV OBJ-19: the copy takes its references before the replaced manifest gives its own up, and no data is copied.
		if err := tx.AddRefs(ctx, entries); err != nil {
			return nil, err
		}
		released, err := tx.DropManifest(ctx, objectID)
		if err != nil {
			return nil, err
		}
		if err := tx.InsertManifest(ctx, objectID, entries); err != nil {
			return nil, err
		}
		result = CopyResult{ETag: src.ETag, LastModified: now}
		return released, nil
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return CopyResult{}, noSuchBucket()
		}
		return CopyResult{}, err
	}
	return result, nil
}

// lockCopyBuckets locks the bucket rows of a copy in the order of their names, once when both names are equal.
func lockCopyBuckets(ctx context.Context, tx *repo.Tx, src, dst string) (srcBucket, dstBucket repo.Bucket, err error) {
	if src == dst {
		srcBucket, err = tx.LockBucket(ctx, src, false)
		return srcBucket, srcBucket, err
	}
	first, second := &srcBucket, &dstBucket
	firstName, secondName := src, dst
	if dst < src {
		first, second = second, first
		firstName, secondName = secondName, firstName
	}
	if *first, err = tx.LockBucket(ctx, firstName, false); err != nil {
		return srcBucket, dstBucket, err
	}
	*second, err = tx.LockBucket(ctx, secondName, false)
	return srcBucket, dstBucket, err
}

// DeleteOutcome is the result of deleting one key of a DeleteObjects request.
type DeleteOutcome struct {
	Key []byte
	// Err is nil when the key was deleted or did not exist.
	Err *s3err.Error
}

// DeleteObjects deletes each key as DeleteObject does, in its own transaction, and reports each outcome.
func (s *Service) DeleteObjects(ctx context.Context, bucket string, keys [][]byte) ([]DeleteOutcome, error) {
	if _, err := s.bucket(ctx, bucket); err != nil {
		return nil, err
	}
	out := make([]DeleteOutcome, 0, len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		o := DeleteOutcome{Key: key}
		if err := s.DeleteObject(ctx, bucket, key); err != nil {
			var se *s3err.Error
			if !errors.As(err, &se) {
				slog.ErrorContext(ctx, "delete one key failed", "err", err)
				se = s3err.Internal()
			}
			o.Err = se
		}
		out = append(out, o)
	}
	return out, nil
}
