package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	blobservice "s3gram/internal/blobstore/service"
	"s3gram/internal/s3/repo"
	"s3gram/internal/s3/s3err"
)

// noSuchKey is the NoSuchKey error.
func noSuchKey() *s3err.Error {
	return s3err.New(s3err.NoSuchKey, "The specified key does not exist.")
}

// unavailableRetryAfter is the wait that a download of an unavailable object asks for.
const unavailableRetryAfter = 30 * time.Second

// Object returns an object of a bucket and, when withManifest is set, its
// manifest; both belong to one snapshot of the catalog. The catalog alone
// answers: no blob is read. A hidden object is NoSuchKey.
func (s *Service) Object(ctx context.Context, bucket string, key []byte, withManifest bool) (repo.Object, []repo.ManifestEntry, error) {
	if err := validateKey(key); err != nil {
		return repo.Object{}, nil, err
	}
	o, manifest, err := s.repo.ReadObject(ctx, bucket, key, withManifest)
	switch {
	case errors.Is(err, repo.ErrBucketNotFound):
		return repo.Object{}, nil, noSuchBucket()
	case errors.Is(err, repo.ErrObjectNotFound):
		return repo.Object{}, nil, noSuchKey()
	case err != nil:
		return repo.Object{}, nil, err
	}
	if o.State == repo.BlobHidden {
		return repo.Object{}, nil, noSuchKey()
	}
	return o, manifest, nil
}

// part is a byte range of one blob.
type part struct {
	blob   uuid.UUID
	offset int64
	length int64
}

// planParts maps the object range [start, start+length) over the manifest: for
// each blob that the range touches, the blob-relative range.
func planParts(manifest []repo.ManifestEntry, start, length int64) []part {
	end := start + length
	var parts []part
	var pos int64
	for _, e := range manifest {
		lo, hi := max(start, pos), min(end, pos+e.Size)
		if lo < hi {
			parts = append(parts, part{blob: e.BlobID, offset: lo - pos, length: hi - lo})
		}
		pos += e.Size
		if pos >= end {
			break
		}
	}
	return parts
}

// OpenRange returns a stream of the bytes [start, start+length) of an object
// with its manifest. An unavailable object is ServiceUnavailable and no blob is read. The first blob is opened before it returns, so that a failure
// before the first byte is an error of the call; a later failure is an error of Read.
// A send limit before the first byte is SlowDown; at a later blob the stream waits it out.
func (s *Service) OpenRange(ctx context.Context, o repo.Object, manifest []repo.ManifestEntry, start, length int64) (io.ReadCloser, error) {
	if o.State == repo.BlobUnavailable {
		return nil, s3err.UnavailableAfter(unavailableRetryAfter)
	}
	parts := planParts(manifest, start, length)
	if len(parts) == 0 {
		return http.NoBody, nil
	}
	r := &objectReader{ctx: ctx, blobs: s.blobs, parts: parts, limitWait: s.opts.ReadLimitWait}
	if err := r.openNext(); err != nil {
		return nil, readFailure(ctx, parts[0].blob, err)
	}
	return r, nil
}

// readFailure maps a failed blob read to the error of the S3 answer. A
// blob that the catalog references but the storage cannot serve is an internal failure.
func readFailure(ctx context.Context, blob uuid.UUID, err error) error {
	switch {
	case errors.Is(err, blobservice.ErrNotFound), errors.Is(err, blobservice.ErrCorrupted),
		errors.Is(err, blobservice.ErrRange), errors.Is(err, blobservice.ErrLength):
		slog.ErrorContext(ctx, "referenced blob cannot be read", "blob_id", blob, "err", err)
		return s3err.Internal()
	}
	return limitFailure(err)
}

// objectReader streams the parts of a range one after another.
type objectReader struct {
	ctx   context.Context
	blobs Blobs
	parts []part
	cur   io.ReadCloser
	// left is the number of bytes cur still owes.
	left int64
	// limitWait bounds the total wait for send limits before one later part.
	limitWait time.Duration
}

// openNext opens the next part.
func (r *objectReader) openNext() error {
	p := r.parts[0]
	stream, err := r.blobs.Read(r.ctx, p.blob, p.offset, p.length)
	if err != nil {
		return err
	}
	if stream.Length != p.length {
		_ = stream.Body.Close()
		return blobservice.ErrLength
	}
	r.parts = r.parts[1:]
	r.cur, r.left = stream.Body, p.length
	return nil
}

// openLater opens a part after bytes were delivered: the answer cannot report a send limit any more, so the
// reader waits it out until the request ends or the waits reach limitWait.
func (r *objectReader) openLater() error {
	var waited time.Duration
	for {
		err := r.openNext()
		var limit *blobservice.LimitError
		if !errors.As(err, &limit) || waited+limit.RetryAfter > r.limitWait {
			return err
		}
		waited += limit.RetryAfter
		t := time.NewTimer(limit.RetryAfter)
		select {
		case <-r.ctx.Done():
			t.Stop()
			return r.ctx.Err()
		case <-t.C:
		}
	}
}

func (r *objectReader) Read(b []byte) (int, error) {
	for {
		if r.cur == nil {
			if len(r.parts) == 0 {
				return 0, io.EOF
			}
			if err := r.openLater(); err != nil {
				return 0, readFailure(r.ctx, r.parts[0].blob, err)
			}
		}
		n, err := r.cur.Read(b)
		r.left -= int64(n)
		if r.left < 0 {
			return 0, blobservice.ErrLength
		}
		switch {
		case err == nil:
			return n, nil
		case errors.Is(err, io.EOF):
			_ = r.cur.Close()
			r.cur = nil
			// INV OBJ-12: a blob that ends before its part is complete is an error, not the end of the object.
			if r.left != 0 {
				return n, blobservice.ErrLength
			}
			if n > 0 {
				return n, nil
			}
		default:
			return n, err
		}
	}
}

func (r *objectReader) Close() error {
	if r.cur == nil {
		return nil
	}
	err := r.cur.Close()
	r.cur = nil
	return err
}
