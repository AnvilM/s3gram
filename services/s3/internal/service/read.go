package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"project/s3/internal/clients/blobstore"
	"project/s3/internal/repo"
	"project/s3/internal/s3err"
)

// noSuchKey is the NoSuchKey error.
func noSuchKey() *s3err.Error {
	return s3err.New(s3err.NoSuchKey, "The specified key does not exist.")
}

// Object returns an object of a bucket and, when withManifest is set, its
// manifest; both belong to one snapshot of the catalog. The catalog alone
// answers: blobstore is not called.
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

// OpenRange returns a stream of the object bytes [start, start+length) of the
// manifest. The first blob is opened before it returns, so that a failure
// before the first byte is an error of the call; a later failure is an error of Read.
func (s *Service) OpenRange(ctx context.Context, manifest []repo.ManifestEntry, start, length int64) (io.ReadCloser, error) {
	parts := planParts(manifest, start, length)
	if len(parts) == 0 {
		return http.NoBody, nil
	}
	r := &objectReader{ctx: ctx, blobs: s.blobs, parts: parts}
	if err := r.openNext(); err != nil {
		return nil, readFailure(ctx, parts[0].blob, err)
	}
	return r, nil
}

// readFailure maps a failed blobstore read to the error of the S3 answer. A
// blob that the catalog references but blobstore cannot serve is an internal failure.
func readFailure(ctx context.Context, blob uuid.UUID, err error) error {
	switch {
	case errors.Is(err, blobstore.ErrNotFound), errors.Is(err, blobstore.ErrCorrupted),
		errors.Is(err, blobstore.ErrRange), errors.Is(err, blobstore.ErrLength):
		slog.ErrorContext(ctx, "referenced blob cannot be read", "blob_id", blob, "err", err)
		return s3err.Internal()
	}
	return err
}

// objectReader streams the parts of a range one after another.
type objectReader struct {
	ctx   context.Context
	blobs *blobstore.Client
	parts []part
	cur   io.ReadCloser
	// left is the number of bytes cur still owes.
	left int64
}

// openNext opens the next part.
func (r *objectReader) openNext() error {
	p := r.parts[0]
	body, err := r.blobs.Read(r.ctx, p.blob, p.offset, p.length)
	if err != nil {
		return err
	}
	r.parts = r.parts[1:]
	r.cur, r.left = body, p.length
	return nil
}

func (r *objectReader) Read(b []byte) (int, error) {
	for {
		if r.cur == nil {
			if len(r.parts) == 0 {
				return 0, io.EOF
			}
			if err := r.openNext(); err != nil {
				return 0, readFailure(r.ctx, r.parts[0].blob, err)
			}
		}
		n, err := r.cur.Read(b)
		r.left -= int64(n)
		switch {
		case err == nil:
			return n, nil
		case errors.Is(err, io.EOF):
			_ = r.cur.Close()
			r.cur = nil
			// INV OBJ-12: a blob that ends before its part is complete is an error, not the end of the object.
			if r.left != 0 {
				return n, io.ErrUnexpectedEOF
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
