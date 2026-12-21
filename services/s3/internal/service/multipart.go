package service

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"project/s3/internal/platform/wake"
	"project/s3/internal/repo"
	"project/s3/internal/s3err"
)

const (
	// maxPartNumber is the highest part number of an upload.
	maxPartNumber = 10000
	// expiredBatch is the number of expired uploads taken per round of the expirer.
	expiredBatch = 50
)

// noSuchUpload is the NoSuchUpload error.
func noSuchUpload() *s3err.Error {
	return s3err.New(s3err.NoSuchUpload, "The specified upload does not exist. The upload ID may be invalid, or the upload may have been aborted or completed.")
}

// mapUploadError turns the not-found errors of the catalog into S3 errors.
func mapUploadError(err error) error {
	switch {
	case errors.Is(err, repo.ErrBucketNotFound):
		return noSuchBucket()
	case errors.Is(err, repo.ErrUploadNotFound):
		return noSuchUpload()
	}
	return err
}

// CreateMultipart starts an upload that will hold the attributes of the completed object.
func (s *Service) CreateMultipart(ctx context.Context, bucket string, key []byte, attrs repo.Attrs) (uuid.UUID, error) {
	if err := validateKey(key); err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, bucket, false)
		if err != nil {
			return err
		}
		return tx.InsertUpload(ctx, repo.Upload{ID: id, BucketID: b.ID, Key: key, Attrs: attrs})
	})
	if err != nil {
		return uuid.Nil, mapUploadError(err)
	}
	return id, nil
}

// UploadPartParams describe one UploadPart.
type UploadPartParams struct {
	Bucket   string
	Key      []byte
	UploadID uuid.UUID
	Number   int
	// Body is the plaintext stream, already decoded from any transfer framing.
	Body io.Reader
	// Size is the declared plaintext size, -1 when it is not known.
	Size int64
	// Check compares the digests of the stored plaintext with what the client declared; it may be nil.
	Check func(Digests) error
}

// UploadPart stores a body as part Number of an upload and returns the part ETag.
//
// A part is written like a put: its own intent, its own blob, the same
// integrity checks. In the commit transaction the part row is replaced, the new
// blob gains a reference, the replaced part's blob loses one and the intent is removed.
func (s *Service) UploadPart(ctx context.Context, p UploadPartParams) (string, error) {
	if err := validateKey(p.Key); err != nil {
		return "", err
	}
	if p.Number < 1 || p.Number > maxPartNumber {
		return "", s3err.New(s3err.InvalidArgument, "Part number must be an integer between 1 and 10000, inclusive.")
	}
	if p.Size > s.opts.MaxObjectBytes {
		return "", s3err.TooLarge()
	}
	if p.Size == 0 {
		return "", emptyPart()
	}
	if _, err := s.repo.Upload(ctx, p.Bucket, p.Key, p.UploadID); err != nil {
		return "", mapUploadError(err)
	}
	if err := s.admit(ctx, p.Bucket); err != nil {
		return "", err
	}

	blobID, d, err := s.upload(ctx, p.Bucket, p.Body)
	if err != nil {
		return "", err
	}
	if d.Size == 0 {
		return "", emptyPart()
	}
	if p.Check != nil {
		// INV OBJ-13: an upload that fails a declared digest is never committed; its intent stays for the cleaner.
		if err := p.Check(d); err != nil {
			return "", err
		}
	}

	var outboxIDs []int64
	err = s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, p.Bucket, false)
		if err != nil {
			return err
		}
		if _, err := tx.LockUpload(ctx, b.ID, p.Key, p.UploadID, false); err != nil {
			return err
		}
		// INV OBJ-21: a blob that blobstore erased before the commit is never referenced.
		if err := checkNotErased(ctx, tx, blobID); err != nil {
			return err
		}
		// INV OBJ-3: the part row, the reference counts, the outbox rows and the intent removal are one transaction.
		replaced, err := tx.UpsertPart(ctx, repo.PartWrite{
			UploadID: p.UploadID, Number: p.Number, BlobID: blobID, Size: d.Size, MD5: d.MD5,
		})
		if err != nil {
			return err
		}
		if err := tx.AddRefs(ctx, []repo.ManifestEntry{{BlobID: blobID, Size: d.Size}}); err != nil {
			return err
		}
		if replaced != uuid.Nil {
			if outboxIDs, err = tx.ReleaseBlobs(ctx, []uuid.UUID{replaced}); err != nil {
				return err
			}
		}
		// INV OBJ-2: the intent is removed in the commit transaction.
		return tx.DeleteIntent(ctx, blobID)
	})
	if err != nil {
		return "", mapUploadError(err)
	}
	s.deliverAsync(ctx, outboxIDs)
	return hex.EncodeToString(d.MD5), nil
}

func emptyPart() *s3err.Error {
	return s3err.New(s3err.InvalidArgument, "A part must not be empty.")
}

// CompletePart is one part that a CompleteMultipartUpload request lists.
type CompletePart struct {
	Number int
	ETag   string
}

// CompleteResult is the outcome of a CompleteMultipartUpload.
type CompleteResult struct {
	// ETag is the hex MD5 of the concatenated binary part MD5s, a dash and the number of parts.
	ETag string
}

// CompleteMultipart builds the object of an upload from the listed parts.
//
// No data is copied: the manifest lists the blobs of the parts in order. In one
// transaction the references of the manifest are taken first, then the part
// rows are deleted and each part blob gives up the reference it held as a part,
// so a blob that stays in the manifest never reaches zero and a part that was
// not listed does.
func (s *Service) CompleteMultipart(ctx context.Context, bucket string, key []byte, id uuid.UUID, listed []CompletePart) (CompleteResult, error) {
	if err := validateKey(key); err != nil {
		return CompleteResult{}, err
	}
	if len(listed) == 0 {
		return CompleteResult{}, s3err.New(s3err.MalformedXML, "The XML you provided was not well-formed or did not validate against our published schema.")
	}
	for i, p := range listed {
		if p.Number < 1 || p.Number > maxPartNumber {
			return CompleteResult{}, s3err.New(s3err.InvalidPart, "One or more of the specified parts could not be found.")
		}
		if i > 0 && p.Number <= listed[i-1].Number {
			return CompleteResult{}, s3err.New(s3err.InvalidPartOrder, "The list of parts was not in ascending order. The parts list must be specified in order by part number.")
		}
	}

	var (
		result    CompleteResult
		outboxIDs []int64
	)
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, bucket, false)
		if err != nil {
			return err
		}
		upload, err := tx.LockUpload(ctx, b.ID, key, id, true)
		if err != nil {
			return err
		}
		stored, err := tx.Parts(ctx, id)
		if err != nil {
			return err
		}
		byNumber := make(map[int]repo.Part, len(stored))
		for _, p := range stored {
			byNumber[p.Number] = p
		}
		entries := make([]repo.ManifestEntry, 0, len(listed))
		var total int64
		sum := md5.New()
		for _, l := range listed {
			p, ok := byNumber[l.Number]
			if !ok || normalizeETag(l.ETag) != hex.EncodeToString(p.MD5) {
				return s3err.New(s3err.InvalidPart, "One or more of the specified parts could not be found. The part may not have been uploaded, or the specified entity tag may not match the part's entity tag.")
			}
			entries = append(entries, repo.ManifestEntry{BlobID: p.BlobID, Size: p.Size})
			total += p.Size
			sum.Write(p.MD5)
		}
		if total > s.opts.MaxObjectBytes {
			return s3err.TooLarge()
		}
		// INV OBJ-11: the multipart ETag is the MD5 of the concatenated part MD5s plus -<parts>.
		result.ETag = fmt.Sprintf("%s-%d", hex.EncodeToString(sum.Sum(nil)), len(listed))

		// INV OBJ-3: the manifest swap, the reference counts, the outbox rows and the upload removal are one transaction.
		if _, err := tx.LockObject(ctx, b.ID, key); err != nil && !errors.Is(err, repo.ErrObjectNotFound) {
			return err
		}
		objectID, err := tx.UpsertObject(ctx, repo.NewObject{
			BucketID:     b.ID,
			Key:          key,
			Size:         total,
			ETag:         result.ETag,
			Attrs:        upload.Attrs,
			LastModified: time.Now().UTC(),
		})
		if err != nil {
			return err
		}
		if outboxIDs, err = tx.DropManifest(ctx, objectID); err != nil {
			return err
		}
		if err := tx.InsertManifest(ctx, objectID, entries); err != nil {
			return err
		}
		// INV OBJ-19: the manifest takes its references before the parts give theirs up, and no data is copied.
		if err := tx.AddRefs(ctx, entries); err != nil {
			return err
		}
		released, err := dropUpload(ctx, tx, id)
		if err != nil {
			return err
		}
		outboxIDs = append(outboxIDs, released...)
		return nil
	})
	if err != nil {
		return CompleteResult{}, mapUploadError(err)
	}
	s.deliverAsync(ctx, outboxIDs)
	return result, nil
}

// normalizeETag strips the quotes and the case of an ETag from a request.
func normalizeETag(v string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(v), `"`))
}

// dropUpload deletes the parts and the row of an upload and releases the
// reference each part blob holds. It returns the new outbox rows.
func dropUpload(ctx context.Context, tx *repo.Tx, id uuid.UUID) ([]int64, error) {
	blobs, err := tx.DeleteParts(ctx, id)
	if err != nil {
		return nil, err
	}
	outboxIDs, err := tx.ReleaseBlobs(ctx, blobs)
	if err != nil {
		return nil, err
	}
	if err := tx.DeleteUpload(ctx, id); err != nil {
		return nil, err
	}
	return outboxIDs, nil
}

// AbortMultipart drops an upload; every part blob gives up its reference.
func (s *Service) AbortMultipart(ctx context.Context, bucket string, key []byte, id uuid.UUID) error {
	if err := validateKey(key); err != nil {
		return err
	}
	var outboxIDs []int64
	err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
		b, err := tx.LockBucket(ctx, bucket, false)
		if err != nil {
			return err
		}
		if _, err := tx.LockUpload(ctx, b.ID, key, id, true); err != nil {
			return err
		}
		outboxIDs, err = dropUpload(ctx, tx, id)
		return err
	})
	if err != nil {
		return mapUploadError(err)
	}
	s.deliverAsync(ctx, outboxIDs)
	return nil
}

// PartsResult is one page of the parts of an upload.
type PartsResult struct {
	Upload    repo.Upload
	Parts     []repo.Part
	Truncated bool
}

// ListParts returns up to maxParts parts with a number above after.
func (s *Service) ListParts(ctx context.Context, bucket string, key []byte, id uuid.UUID, after, maxParts int) (PartsResult, error) {
	if err := validateKey(key); err != nil {
		return PartsResult{}, err
	}
	u, err := s.repo.Upload(ctx, bucket, key, id)
	if err != nil {
		return PartsResult{}, mapUploadError(err)
	}
	res := PartsResult{Upload: u}
	if maxParts <= 0 {
		return res, nil
	}
	parts, err := s.repo.ListParts(ctx, id, after, maxParts+1)
	if err != nil {
		return PartsResult{}, err
	}
	if len(parts) > maxParts {
		res.Truncated = true
		parts = parts[:maxParts]
	}
	res.Parts = parts
	return res, nil
}

// ListUploadsParams selects the uploads of one listing page. Keys are compared as bytes.
type ListUploadsParams struct {
	Bucket    string
	Prefix    []byte
	Delimiter []byte
	// KeyMarker and UploadIDMarker start the page after that upload; UploadIDMarker is uuid.Nil when absent.
	KeyMarker      []byte
	UploadIDMarker uuid.UUID
	MaxUploads     int
}

// ListUploadsResult is one page of unfinished uploads.
type ListUploadsResult struct {
	Uploads        []repo.Upload
	CommonPrefixes [][]byte
	Truncated      bool
	// NextKeyMarker and NextUploadIDMarker are the last entry of the page; the upload id is uuid.Nil after a common prefix.
	NextKeyMarker      []byte
	NextUploadIDMarker uuid.UUID
}

// ListUploads returns one page of the unfinished uploads of a bucket ordered by key and creation time.
func (s *Service) ListUploads(ctx context.Context, p ListUploadsParams) (ListUploadsResult, error) {
	b, err := s.bucket(ctx, p.Bucket)
	if err != nil {
		return ListUploadsResult{}, err
	}
	var res ListUploadsResult
	if p.MaxUploads <= 0 {
		return res, nil
	}
	upper := prefixSuccessor(p.Prefix)
	lower, inclusive, after, ok := uploadsStart(p)
	if !ok {
		return res, nil
	}

	count := 0
	for {
		limit := p.MaxUploads - count + 1
		rows, err := s.repo.ListUploads(ctx, repo.UploadRange{
			BucketID: b.ID, Lower: lower, LowerInclusive: inclusive, AfterUpload: after, Upper: upper, Limit: limit,
		})
		if err != nil {
			return ListUploadsResult{}, err
		}
		jumped := false
		for _, u := range rows {
			if cp := rolledUp(u.Key, p.Prefix, p.Delimiter); cp != nil {
				if count == p.MaxUploads {
					res.Truncated = true
					return res, nil
				}
				res.CommonPrefixes = append(res.CommonPrefixes, cp)
				res.NextKeyMarker, res.NextUploadIDMarker = cp, uuid.Nil
				count++
				next := prefixSuccessor(cp)
				if next == nil {
					return res, nil
				}
				lower, inclusive, after = next, true, uuid.Nil
				jumped = true
				break
			}
			if count == p.MaxUploads {
				res.Truncated = true
				return res, nil
			}
			res.Uploads = append(res.Uploads, u)
			res.NextKeyMarker, res.NextUploadIDMarker = u.Key, u.ID
			count++
			lower, inclusive, after = u.Key, false, u.ID
		}
		if jumped {
			continue
		}
		if len(rows) < limit {
			return res, nil
		}
	}
}

// uploadsStart combines the prefix and the markers into the lower bound of the upload range.
// ok is false when no upload can follow the marker.
func uploadsStart(p ListUploadsParams) (lower []byte, inclusive bool, after uuid.UUID, ok bool) {
	lower, inclusive = p.Prefix, true
	if lower == nil {
		lower = []byte{}
	}
	if len(p.KeyMarker) == 0 {
		return lower, inclusive, uuid.Nil, true
	}
	markLower, markInclusive, markAfter := p.KeyMarker, false, p.UploadIDMarker
	// A marker inside a common prefix skips the whole common prefix.
	if cp := rolledUp(p.KeyMarker, p.Prefix, p.Delimiter); cp != nil {
		next := prefixSuccessor(cp)
		if next == nil {
			return nil, false, uuid.Nil, false
		}
		markLower, markInclusive, markAfter = next, true, uuid.Nil
	}
	switch c := bytes.Compare(markLower, lower); {
	case c > 0:
		return markLower, markInclusive, markAfter, true
	case c == 0:
		return lower, inclusive && markInclusive, markAfter, true
	}
	return lower, inclusive, uuid.Nil, true
}

// RunMultipartExpirer aborts the uploads older than MultipartTTL until ctx is
// cancelled. It sleeps until the oldest upload expires, and one MultipartTTL
// when there is none.
func (s *Service) RunMultipartExpirer(ctx context.Context) {
	runExpiry(ctx, "multipart expirer", s.expireUploads)
}

// expireUploads is one round of the expirer: a batch of expired uploads.
func (s *Service) expireUploads(ctx context.Context) (time.Duration, error) {
	ids, err := s.repo.ExpiredUploads(ctx, s.opts.MultipartTTL, expiredBatch)
	if err != nil {
		return 0, fmt.Errorf("load expired uploads: %w", err)
	}
	failed := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var outboxIDs []int64
		err := s.repo.InTx(ctx, func(tx *repo.Tx) error {
			if _, err := tx.LockUploadByID(ctx, id); err != nil {
				if errors.Is(err, repo.ErrUploadNotFound) {
					return nil
				}
				return err
			}
			var err error
			outboxIDs, err = dropUpload(ctx, tx, id)
			return err
		})
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "abort expired upload failed", "upload_id", id, "err", err)
			}
			failed++
			continue
		}
		s.deliverAsync(ctx, outboxIDs)
	}
	// An upload that could not be aborted stays expired; back off instead of spinning on it.
	if failed > 0 {
		return 0, wake.ErrStalled
	}
	if len(ids) == expiredBatch {
		return 0, nil
	}
	wait, ok, err := s.repo.NextExpiredUpload(ctx, s.opts.MultipartTTL)
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return s.opts.MultipartTTL, nil
	}
	return wait, nil
}
