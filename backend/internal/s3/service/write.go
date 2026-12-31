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

	blobservice "s3gram/internal/blobstore/service"
	"s3gram/internal/s3/repo"
	"s3gram/internal/s3/s3err"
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
// The upload intent of the new blob is committed before the first byte is
// stored. After the upload and the checks one transaction swaps the
// manifest, moves the reference counts, deletes the blobs that lost their last
// reference and removes the intent. A failure before that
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
		if err := s.admit(ctx); err != nil {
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
		if blobID, d, err = s.upload(ctx, p.Body); err != nil {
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

	err := s.inReleaseTx(ctx, func(tx *repo.Tx) ([]uuid.UUID, error) {
		b, err := tx.LockBucket(ctx, p.Bucket, false)
		if err != nil {
			return nil, err
		}
		// INV OBJ-3: the manifest swap, the reference counts, the blob deletions and the intent removal are one transaction.
		if _, err := tx.LockObject(ctx, b.ID, p.Key); err != nil && !errors.Is(err, repo.ErrObjectNotFound) {
			return nil, err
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
			return nil, err
		}
		// A manifest that a concurrent writer committed for a new key is dropped too: it is read after the row lock.
		released, err := tx.DropManifest(ctx, objectID)
		if err != nil {
			return nil, err
		}
		if err := tx.InsertManifest(ctx, objectID, entries); err != nil {
			return nil, err
		}
		if err := tx.AddRefs(ctx, entries); err != nil {
			return nil, err
		}
		if blobID != uuid.Nil {
			// INV OBJ-2: the intent is removed in the commit transaction.
			if err := tx.DeleteIntent(ctx, blobID); err != nil {
				return nil, err
			}
		}
		return released, nil
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return PutResult{}, noSuchBucket()
		}
		return PutResult{}, err
	}
	return PutResult{ETag: etag}, nil
}

// admit refuses an upload, before its body is read and before an intent is written, when the
// storage cannot take it soon.
func (s *Service) admit(ctx context.Context) error {
	wait, err := s.blobs.Capacity(ctx)
	if err != nil {
		return limitFailure(err)
	}
	if wait > s.opts.AdmissionMaxWait {
		return s3err.SlowDownAfter(wait)
	}
	return nil
}

// limitFailure turns a send limit, a missing target or an unavailable storage into the S3 error; any other error
// is kept. A write that is refused with a conflict is temporary too: its blob can be deleted while a slow upload flows.
func limitFailure(err error) error {
	var limit *blobservice.LimitError
	var none *blobservice.NoTargetError
	switch {
	case errors.Is(err, blobservice.ErrUnavailable):
		return s3err.Unavailable()
	case errors.Is(err, blobservice.ErrConflict):
		return s3err.UnavailableAfter(temporaryRetryAfter)
	case errors.As(err, &limit):
		return s3err.SlowDownAfter(limit.RetryAfter)
	case errors.As(err, &none):
		return s3err.UnavailableAfter(none.RetryAfter)
	}
	return err
}

// upload records an intent for a new blob id, streams the body into the
// blob, and returns the id with the digests of what was stored. An empty
// stream is not an error: it returns empty digests and the id of the spent intent.
func (s *Service) upload(ctx context.Context, body io.Reader) (uuid.UUID, Digests, error) {
	id := uuid.New()
	// INV OBJ-2: the intent is committed before the first byte is stored.
	if err := s.repo.InsertIntent(ctx, id); err != nil {
		return uuid.Nil, Digests{}, err
	}
	// INV OBJ-5: the body is streamed and its size is bounded while it flows.
	src := &trackingReader{r: &cappedReader{r: body, left: s.opts.MaxObjectBytes}}
	stored, err := s.blobs.Write(ctx, id, src)
	switch {
	case src.err != nil:
		return id, Digests{}, bodyError(src.err)
	case errors.Is(err, blobservice.ErrEmpty):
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
	err := s.inReleaseTx(ctx, func(tx *repo.Tx) ([]uuid.UUID, error) {
		b, err := tx.LockBucket(ctx, bucket, false)
		if err != nil {
			return nil, err
		}
		o, err := tx.LockObject(ctx, b.ID, key)
		if errors.Is(err, repo.ErrObjectNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// INV OBJ-3: the manifest drop, the reference counts and the blob deletions are one transaction.
		released, err := tx.DropManifest(ctx, o.ID)
		if err != nil {
			return nil, err
		}
		return released, tx.DeleteObject(ctx, o.ID)
	})
	if err != nil {
		if errors.Is(err, repo.ErrBucketNotFound) {
			return noSuchBucket()
		}
		return err
	}
	return nil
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
// stream, so that the cause of a failed upload can be told from a failure of the storage.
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
