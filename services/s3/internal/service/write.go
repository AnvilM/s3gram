package service

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"

	"project/s3/internal/clients/blobstore"
	"project/s3/internal/repo"
	"project/s3/internal/s3err"
)

// temporaryRetryAfter is the wait that a temporary failure of a write asks for.
const temporaryRetryAfter = time.Second

// Digests are the size and the hashes of the plaintext that was stored.
type Digests struct {
	Size   int64
	MD5    []byte
	SHA256 []byte
}

// emptyDigests are the digests of an empty body.
var emptyDigests = func() Digests {
	m := md5.Sum(nil)
	s := sha256.Sum256(nil)
	return Digests{MD5: m[:], SHA256: s[:]}
}()

// PutParams describe one PutObject.
type PutParams struct {
	Bucket string
	Key    []byte
	Attrs  repo.Attrs
	// Body is the plaintext stream, already decoded from any transfer framing.
	Body io.Reader
	// Size is the declared plaintext size, -1 when it is not known.
	Size int64
	// Check compares the digests of the stored plaintext with what the client
	// declared. It runs after the upload and before the commit; its error is
	// returned as is. It may be nil.
	Check func(Digests) error
}

// PutResult is the outcome of a PutObject.
type PutResult struct {
	// ETag is the hex MD5 of the plaintext.
	ETag string
}

// PutObject stores a body as the object of a key, replacing the previous one.
//
// The upload intent of the new blob is committed before the first byte goes to
// blobstore. After the upload and the checks one transaction swaps the
// manifest, moves the reference counts, queues the deletion of blobs that lost
// their last reference and removes the intent. A failure before that
// transaction leaves the intent, and the intent cleaner deletes the blob.
func (s *Service) PutObject(ctx context.Context, p PutParams) (PutResult, error) {
	if err := validateKey(p.Key); err != nil {
		return PutResult{}, err
	}
	if p.Size > s.opts.MaxObjectBytes {
		return PutResult{}, s3err.TooLarge()
	}
	if _, err := s.bucket(ctx, p.Bucket); err != nil {
		return PutResult{}, err
	}
	if p.Size != 0 {
		if err := s.admit(ctx, p.Bucket); err != nil {
			return PutResult{}, err
		}
	}

	var (
		blobID uuid.UUID
		d      Digests
	)
	if p.Size == 0 {
		// An empty object has an empty manifest: no blob and no intent.
		if _, err := io.Copy(io.Discard, p.Body); err != nil {
			return PutResult{}, bodyError(err)
		}
		d = emptyDigests
	} else {
		var err error
		if blobID, d, err = s.upload(ctx, p.Bucket, p.Body); err != nil {
			return PutResult{}, err
		}
	}
	if p.Check != nil {
		// INV OBJ-13: an upload that fails a declared digest is never committed; its intent stays for the cleaner.
		if err := p.Check(d); err != nil {
			return PutResult{}, err
		}
	}

	var entries []repo.ManifestEntry
	if d.Size > 0 {
		entries = []repo.ManifestEntry{{BlobID: blobID, Size: d.Size}}
	}
	// INV OBJ-6: the ETag of a single upload is the MD5 of the plaintext.
	etag := hex.EncodeToString(d.MD5)

	var outboxIDs []int64
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, p.Bucket, false)
		if err != nil {
			return err
		}
		if blobID != uuid.Nil {
			// INV OBJ-21: a blob that blobstore erased before the commit is never referenced.
			if err := checkNotErased(ctx, tx, blobID); err != nil {
				return err
			}
		}
		// INV OBJ-3: the manifest swap, the reference counts, the outbox rows and the intent removal are one transaction.
		if _, err := tx.LockObject(ctx, b.ID, p.Key); err != nil && !errors.Is(err, repo.ErrObjectNotFound) {
			return err
		}
		objectID, err := tx.UpsertObject(ctx, repo.NewObject{
			BucketID:     b.ID,
			Key:          p.Key,
			Size:         d.Size,
			ETag:         etag,
			Attrs:        p.Attrs,
			LastModified: time.Now().UTC(),
		})
		if err != nil {
			return err
		}
		// A manifest that a concurrent writer committed for a new key is dropped too: it is read after the row lock.
		if outboxIDs, err = tx.DropManifest(ctx, objectID); err != nil {
			return err
		}
		if err := tx.InsertManifest(ctx, objectID, entries); err != nil {
			return err
		}
		if err := tx.AddRefs(ctx, entries); err != nil {
			return err
		}
		if blobID != uuid.Nil {
			// INV OBJ-2: the intent is removed in the commit transaction.
			return tx.DeleteIntent(ctx, blobID)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return PutResult{}, noSuchBucket()
		}
		return PutResult{}, err
	}
	s.deliverAsync(ctx, outboxIDs)
	return PutResult{ETag: etag}, nil
}

// admit refuses an upload into a bucket, before its body is read and before an intent is written, when blobstore
// cannot take it soon.
func (s *Service) admit(ctx context.Context, bucket string) error {
	wait, err := s.blobs.Capacity(ctx, bucket)
	if err != nil {
		return limitFailure(err)
	}
	if wait > s.opts.AdmissionMaxWait {
		return s3err.SlowDownAfter(wait)
	}
	return nil
}

// checkNotErased fails with a temporary error when blobstore erased one of the new blobs before the commit.
func checkNotErased(ctx context.Context, tx *repo.Tx, blobs ...uuid.UUID) error {
	err := tx.CheckNotErased(ctx, blobs)
	if errors.Is(err, repo.ErrBlobErased) {
		return s3err.UnavailableAfter(temporaryRetryAfter)
	}
	return err
}

// limitFailure turns a send limit or a missing target of blobstore into the S3 error; any other error is kept.
// A write that blobstore refuses because its blob is no longer being written is temporary too: the data was erased
// while it flowed.
func limitFailure(err error) error {
	var limit *blobstore.LimitError
	var none *blobstore.NoTargetError
	switch {
	case errors.Is(err, blobstore.ErrConflict):
		return s3err.UnavailableAfter(temporaryRetryAfter)
	case errors.As(err, &limit):
		return s3err.SlowDownAfter(limit.RetryAfter)
	case errors.As(err, &none):
		return s3err.UnavailableAfter(none.RetryAfter)
	}
	return err
}

// upload records an intent for a new blob id, streams the body to blobstore
// under it, labelled with the bucket, and returns the id with the digests of what was stored. An empty
// stream is not an error: it returns empty digests and the id of the spent intent.
func (s *Service) upload(ctx context.Context, bucket string, body io.Reader) (uuid.UUID, Digests, error) {
	id := uuid.New()
	// INV OBJ-2: the intent is committed before the first byte is sent to blobstore.
	if err := s.repo.InsertIntent(ctx, id); err != nil {
		return uuid.Nil, Digests{}, err
	}
	// INV OBJ-5: the body is streamed and its size is bounded while it flows.
	src := &trackingReader{r: &cappedReader{r: body, left: s.opts.MaxObjectBytes}}
	stored, err := s.blobs.Put(ctx, bucket, id, src)
	switch {
	case src.err != nil:
		return id, Digests{}, bodyError(src.err)
	case errors.Is(err, blobstore.ErrEmpty):
		return id, emptyDigests, nil
	case err != nil:
		return id, Digests{}, limitFailure(err)
	}
	return id, Digests{Size: stored.Size, MD5: stored.MD5, SHA256: stored.SHA256}, nil
}

// DeleteObject removes an object. A missing key is not an error.
func (s *Service) DeleteObject(ctx context.Context, bucket string, key []byte) error {
	if err := validateKey(key); err != nil {
		return err
	}
	var outboxIDs []int64
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, bucket, false)
		if err != nil {
			return err
		}
		o, err := tx.LockObject(ctx, b.ID, key)
		if errors.Is(err, repo.ErrObjectNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// INV OBJ-3: the manifest drop, the reference counts and the outbox rows are one transaction.
		if outboxIDs, err = tx.DropManifest(ctx, o.ID); err != nil {
			return err
		}
		return tx.DeleteObject(ctx, o.ID)
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return noSuchBucket()
		}
		return err
	}
	s.deliverAsync(ctx, outboxIDs)
	return nil
}

// deliverAsync tries the outbox rows of a committed transaction in a detached
// goroutine with a timeout. A failure is left to the outbox worker.
func (s *Service) deliverAsync(ctx context.Context, ids []int64) {
	if len(ids) == 0 {
		return
	}
	detached := context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(detached, s.opts.DeliverTimeout)
		defer cancel()
		s.outbox.Deliver(ctx, ids)
	}()
}

// bodyError turns a failure of the request body into an S3 error: one that is
// already an S3 error is kept, any other means the body ended early.
func bodyError(err error) error {
	var se *s3err.Error
	if errors.As(err, &se) {
		return se
	}
	return s3err.Incomplete()
}

// trackingReader remembers the first read error that is not the end of the
// stream, so that the cause of a failed upload can be told from a failure of blobstore.
type trackingReader struct {
	r   io.Reader
	err error
}

func (t *trackingReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && t.err == nil {
		t.err = err
	}
	return n, err
}

// cappedReader fails with EntityTooLarge when the stream is longer than left bytes.
type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left == 0 {
		// The limit is reached: one more byte means the stream is too long.
		var probe [1]byte
		n, err := c.r.Read(probe[:])
		if n > 0 {
			return 0, s3err.TooLarge()
		}
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}
