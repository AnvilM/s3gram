package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"project/s3/internal/clients/blobstore"
	"project/s3/internal/repo"
	"project/s3/internal/s3err"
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
// A blob belongs to exactly one bucket. Inside a bucket no data moves; between buckets the data is written
// again under new blobs, see copyAcross.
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

	if p.SrcBucket != p.Bucket {
		return s.copyAcross(ctx, p)
	}
	return s.copyInBucket(ctx, p, same)
}

// copyInBucket makes the new manifest list the same blobs; each gains a reference. The source is locked FOR
// SHARE and the destination FOR UPDATE, the two rows in the order of their names so that opposite copies cannot
// deadlock.
func (s *Service) copyInBucket(ctx context.Context, p CopyParams, same bool) (CopyResult, error) {
	var (
		result    CopyResult
		outboxIDs []int64
	)
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		srcBucket, err := tx.LockBucket(ctx, p.SrcBucket, false)
		if err != nil {
			return err
		}
		dstBucket := srcBucket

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
			return err
		}
		if err := second(); err != nil {
			return err
		}

		hidden, err := tx.ObjectHidden(ctx, src.ID)
		if err != nil {
			return err
		}
		if hidden {
			return noSuchKey()
		}
		if p.Check != nil {
			if err := p.Check(src); err != nil {
				return err
			}
		}
		entries, err := tx.Manifest(ctx, src.ID)
		if err != nil {
			return err
		}
		attrs := src.Attrs
		if p.Replace {
			attrs = p.Attrs
		}

		// INV OBJ-3: the manifest swap, the reference counts and the outbox rows are one transaction.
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
			return err
		}
		// INV OBJ-19: the copy takes its references before the replaced manifest gives its own up, and no data is copied.
		if err := tx.AddRefs(ctx, entries); err != nil {
			return err
		}
		if outboxIDs, err = tx.DropManifest(ctx, objectID); err != nil {
			return err
		}
		if err := tx.InsertManifest(ctx, objectID, entries); err != nil {
			return err
		}
		result = CopyResult{ETag: src.ETag, LastModified: now}
		return nil
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return CopyResult{}, noSuchBucket()
		}
		return CopyResult{}, err
	}
	s.deliverAsync(ctx, outboxIDs)
	return result, nil
}

// copyAcross copies an object into another bucket by writing its data again.
//
// No database lock is held while bytes move. The source is read in one snapshot, each blob of its manifest is
// streamed into a new blob of the destination bucket, and one transaction then checks that the source is
// unchanged and commits the destination manifest. A change of the source, or any failure, drops the new blobs
// and answers with a temporary error.
func (s *Service) copyAcross(ctx context.Context, p CopyParams) (CopyResult, error) {
	src, manifest, err := s.Object(ctx, p.SrcBucket, p.SrcKey, true)
	if err != nil {
		return CopyResult{}, err
	}
	if _, err := s.bucket(ctx, p.Bucket); err != nil {
		return CopyResult{}, err
	}
	if src.State == repo.BlobUnavailable {
		return CopyResult{}, s3err.UnavailableAfter(unavailableRetryAfter)
	}
	if p.Check != nil {
		if err := p.Check(src); err != nil {
			return CopyResult{}, err
		}
	}
	if len(manifest) > 0 {
		if err := s.admit(ctx, p.Bucket); err != nil {
			return CopyResult{}, err
		}
	}

	// INV OBJ-19: a copy between buckets writes new blobs; the source blobs are never shared with the destination.
	fresh := make([]repo.ManifestEntry, 0, len(manifest))
	// intents lists every new blob id whose intent was committed, so that a failure drops them all.
	intents := make([]uuid.UUID, 0, len(manifest))
	for _, e := range manifest {
		id, size, err := s.copyBlob(ctx, p.Bucket, e)
		if id != uuid.Nil {
			intents = append(intents, id)
		}
		if err != nil {
			s.dropNewBlobs(ctx, intents)
			return CopyResult{}, err
		}
		fresh = append(fresh, repo.ManifestEntry{BlobID: id, Size: size})
	}

	result, outboxIDs, err := s.commitAcross(ctx, p, src, manifest, fresh)
	if err != nil {
		s.dropNewBlobs(ctx, intents)
		return CopyResult{}, err
	}
	s.deliverAsync(ctx, outboxIDs)
	return result, nil
}

// copyBlob streams one source blob into a new blob of bucket and returns the new id and its size. The id is
// uuid.Nil when no intent was committed.
func (s *Service) copyBlob(ctx context.Context, bucket string, e repo.ManifestEntry) (uuid.UUID, int64, error) {
	body, err := s.blobs.Read(ctx, e.BlobID, 0, e.Size)
	switch {
	case errors.Is(err, blobstore.ErrNotFound):
		// The source object was replaced or deleted and its blob removed while the copy ran.
		return uuid.Nil, 0, s3err.SlowDownAfter(temporaryRetryAfter)
	case err != nil:
		return uuid.Nil, 0, readFailure(ctx, e.BlobID, err)
	}
	defer body.Close()

	id := uuid.New()
	// INV OBJ-2: the intent is committed before the first byte is sent to blobstore.
	if err := s.repo.InsertIntent(ctx, id); err != nil {
		return uuid.Nil, 0, err
	}
	stored, err := s.blobs.Put(ctx, bucket, id, body)
	switch {
	case errors.Is(err, blobstore.ErrEmpty):
		slog.ErrorContext(ctx, "source blob of a copy is empty", "blob_id", e.BlobID)
		return id, 0, s3err.Internal()
	case err != nil:
		return id, 0, limitFailure(err)
	case stored.Size != e.Size:
		slog.ErrorContext(ctx, "copied blob differs in size", "blob_id", e.BlobID, "want", e.Size, "got", stored.Size)
		return id, 0, s3err.Internal()
	}
	return id, stored.Size, nil
}

// commitAcross is the one transaction of a copy between buckets: it verifies that the source object, its
// manifest and its availability are unchanged and swaps the destination manifest for the new blobs.
func (s *Service) commitAcross(ctx context.Context, p CopyParams, src repo.Object, manifest, fresh []repo.ManifestEntry) (CopyResult, []int64, error) {
	var (
		result    CopyResult
		outboxIDs []int64
	)
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		srcBucket, err := tx.LockBucket(ctx, p.SrcBucket, false)
		if err != nil {
			return err
		}
		dstBucket, err := tx.LockBucket(ctx, p.Bucket, false)
		if err != nil {
			return err
		}

		blobs := make([]uuid.UUID, len(fresh))
		for i, e := range fresh {
			blobs[i] = e.BlobID
		}
		// INV OBJ-21: a blob that blobstore erased before the commit is never referenced.
		if err := checkNotErased(ctx, tx, blobs...); err != nil {
			return err
		}
		var cur repo.Object
		lockSource := func() error {
			var err error
			cur, err = tx.LockObjectShared(ctx, srcBucket.ID, p.SrcKey)
			if errors.Is(err, repo.ErrObjectNotFound) {
				return s3err.SlowDownAfter(temporaryRetryAfter)
			}
			return err
		}
		lockDestination := func() error {
			if _, err := tx.LockObject(ctx, dstBucket.ID, p.Key); err != nil && !errors.Is(err, repo.ErrObjectNotFound) {
				return err
			}
			return nil
		}
		first, second := lockSource, lockDestination
		if p.Bucket < p.SrcBucket {
			first, second = second, first
		}
		if err := first(); err != nil {
			return err
		}
		if err := second(); err != nil {
			return err
		}

		current, err := tx.Manifest(ctx, cur.ID)
		if err != nil {
			return err
		}
		if cur.ID != src.ID || cur.ETag != src.ETag || !cur.LastModified.Equal(src.LastModified) || !slices.Equal(current, manifest) {
			return s3err.SlowDownAfter(temporaryRetryAfter)
		}
		hidden, err := tx.ObjectHidden(ctx, cur.ID)
		if err != nil {
			return err
		}
		if hidden {
			return noSuchKey()
		}
		attrs := src.Attrs
		if p.Replace {
			attrs = p.Attrs
		}

		// INV OBJ-3: the manifest swap, the reference counts, the outbox rows and the intent removal are one transaction.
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
			return err
		}
		if err := tx.AddRefs(ctx, fresh); err != nil {
			return err
		}
		if outboxIDs, err = tx.DropManifest(ctx, objectID); err != nil {
			return err
		}
		if err := tx.InsertManifest(ctx, objectID, fresh); err != nil {
			return err
		}
		for _, e := range fresh {
			// INV OBJ-2: the intent is removed in the commit transaction.
			if err := tx.DeleteIntent(ctx, e.BlobID); err != nil {
				return err
			}
		}
		result = CopyResult{ETag: src.ETag, LastModified: now}
		return nil
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return CopyResult{}, nil, noSuchBucket()
		}
		return CopyResult{}, nil, err
	}
	return result, outboxIDs, nil
}

// dropNewBlobs deletes the new blobs of a copy that failed and removes each intent whose blob blobstore confirmed
// deleted. An intent that stays is handled by the intent cleaner.
func (s *Service) dropNewBlobs(ctx context.Context, ids []uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.opts.DeliverTimeout)
	defer cancel()
	for _, id := range ids {
		if err := s.blobs.Delete(ctx, id); err != nil {
			slog.WarnContext(ctx, "delete blob of a failed copy failed", "blob_id", id, "err", err)
			continue
		}
		// INV OBJ-15: an intent is removed only after blobstore confirmed the deletion of its blob.
		if err := s.repo.DeleteIntent(ctx, id); err != nil {
			slog.ErrorContext(ctx, "remove intent of a failed copy failed", "blob_id", id, "err", err)
		}
	}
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
