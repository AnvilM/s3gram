// Package service holds the rules of blobstore: the write path that chunks,
// seals and uploads a stream, the read path that serves verified plaintext
// ranges, and deletion.
package service

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"s3gram/internal/blobstore/keys"
	"s3gram/internal/blobstore/repo"
	"s3gram/internal/blobstore/sealed"
)

// abandonTimeout bounds the cleanup of a failed write, which must not depend on the request.
const abandonTimeout = 10 * time.Second

// Options are the settings of a Service.
type Options struct {
	// ChunkSize is the plaintext size of a chunk.
	ChunkSize int
	// MaxConcurrentWrites bounds the writes that run at once.
	MaxConcurrentWrites int
	// PackMaxBlobBytes is the largest blob that is packed with others into one stored file; 0 disables packing.
	PackMaxBlobBytes int
	// MaxStoredFileBytes is the largest stored file, which bounds a pack.
	MaxStoredFileBytes int64
	// MaxLimitWait is the longest total wait for send limits of one stored file, or of one chunk of a running read.
	MaxLimitWait time.Duration
}

// Service stores and serves blobs.
type Service struct {
	repo      *repo.Repo
	keys      *keys.Wrapper
	tg        Pool
	health    *PoolHealth
	chunkSize int
	packMax   int
	packer    *packer
	writes    chan struct{}
	// maxLimitWait bounds the waiting for send limits.
	maxLimitWait time.Duration
	log          *slog.Logger
}

// New creates a Service.
func New(r *repo.Repo, k *keys.Wrapper, tg Pool, health *PoolHealth, opts Options, log *slog.Logger) *Service {
	s := &Service{
		repo:         r,
		keys:         k,
		tg:           tg,
		health:       health,
		chunkSize:    opts.ChunkSize,
		packMax:      opts.PackMaxBlobBytes,
		writes:       make(chan struct{}, opts.MaxConcurrentWrites),
		maxLimitWait: opts.MaxLimitWait,
		log:          log,
	}
	s.packer = newPacker(s, opts.MaxStoredFileBytes)
	return s
}

// RunPacker runs the packer of small blobs until ctx ends. Writes that wait for it fail when it stops.
func (s *Service) RunPacker(ctx context.Context) { s.packer.run(ctx) }

// Written describes a stored blob.
type Written struct {
	Size   int64
	MD5    []byte
	SHA256 []byte
}

// Write stores the stream under id. The stream may be of unknown length.
func (s *Service) Write(ctx context.Context, id uuid.UUID, body io.Reader) (Written, error) {
	res, err := s.write(ctx, id, body)
	return res, s.callError(ctx, "write", err)
}

func (s *Service) write(ctx context.Context, id uuid.UUID, body io.Reader) (Written, error) {
	// A write that nothing can take is refused before anything is stored.
	if _, err := s.uploadTargets(); err != nil {
		return Written{}, err
	}
	select {
	case s.writes <- struct{}{}:
	case <-ctx.Done():
		return Written{}, fmt.Errorf("wait for a write slot: %w", ctx.Err())
	}
	release := sync.OnceFunc(func() { <-s.writes })
	defer release()

	dataKey := keys.NewDataKey()
	if err := s.repo.CreateBlob(ctx, id, s.keys.Wrap(id, dataKey)); err != nil {
		// INV BLB-6: an existing blob id is never overwritten.
		if errors.Is(err, repo.ErrExists) {
			return Written{}, fmt.Errorf("%w: the blob id exists", ErrConflict)
		}
		return Written{}, err
	}
	res, err := s.writeBlob(ctx, id, dataKey, body, release)
	if err != nil {
		s.abandon(id)
		return Written{}, err
	}
	return res, nil
}

// writeBlob decides between the two write paths. A stream that ends inside the
// first PackMaxBlobBytes is a small blob: its single chunk goes to the packer.
// Any other stream is cut into chunks of a file each, the bytes already read in front.
// release gives the write slot back when the write only waits for the packer.
func (s *Service) writeBlob(ctx context.Context, id uuid.UUID, dataKey []byte, body io.Reader, release func()) (Written, error) {
	if s.packMax > 0 {
		head := make([]byte, s.packMax+1)
		n, err := fill(body, head)
		switch {
		case n == len(head):
			body = io.MultiReader(bytes.NewReader(head), body)
		case errors.Is(err, io.EOF):
			if n > 0 {
				return s.writeSmall(ctx, id, dataKey, head[:n], release)
			}
		default:
			s.log.WarnContext(ctx, "read blob stream failed", "blob_id", id, "err", err)
			return Written{}, fmt.Errorf("%w: %w", errBodyRead, err)
		}
	}
	return s.writeChunks(ctx, id, dataKey, body)
}

// fill reads until buf is full or r fails. Unlike io.ReadFull it keeps the error of r, so that only io.EOF ends a
// stream and a truncated one, which reports io.ErrUnexpectedEOF, is a failure.
func fill(r io.Reader, buf []byte) (n int, err error) {
	for n < len(buf) && err == nil {
		var m int
		m, err = r.Read(buf[n:])
		n += m
	}
	return n, err
}

// writeSmall seals a whole small blob as one chunk and hands it to the packer.
func (s *Service) writeSmall(ctx context.Context, id uuid.UUID, dataKey, plaintext []byte, release func()) (Written, error) {
	file, err := sealed.SealChunk(dataKey, id, 0, plaintext)
	if err != nil {
		return Written{}, fmt.Errorf("seal chunk 0: %w", err)
	}
	md5sum := md5.Sum(plaintext)
	sha := sha256.Sum256(plaintext)
	// The slot bounds the memory of chunk buffers; a small blob holds none of them.
	release()
	err = s.packer.submit(ctx, file, repo.NewChunk{
		BlobID:        id,
		Index:         0,
		PlaintextSize: len(plaintext),
		StoredSize:    len(file),
	})
	if err != nil {
		return Written{}, fmt.Errorf("pack chunk 0: %w", err)
	}
	return s.complete(ctx, id, Written{Size: int64(len(plaintext)), MD5: md5sum[:], SHA256: sha[:]})
}

// writeChunks cuts the stream into chunks, uploads each one and completes the blob.
func (s *Service) writeChunks(ctx context.Context, id uuid.UUID, dataKey []byte, body io.Reader) (Written, error) {
	buf := make([]byte, s.chunkSize)
	md5h := md5.New()
	sha := sha256.New()
	var total int64
	for index := 0; ; index++ {
		n, readErr := fill(body, buf)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			s.log.WarnContext(ctx, "read blob stream failed", "blob_id", id, "err", readErr)
			return Written{}, fmt.Errorf("%w: %w", errBodyRead, readErr)
		}
		if n > 0 {
			chunk := buf[:n]
			md5h.Write(chunk)
			sha.Write(chunk)
			if err := s.storeChunk(ctx, id, dataKey, index, chunk); err != nil {
				return Written{}, err
			}
			total += int64(n)
		}
		if readErr != nil {
			break
		}
	}
	if total == 0 {
		return Written{}, ErrEmpty
	}
	return s.complete(ctx, id, Written{Size: total, MD5: md5h.Sum(nil), SHA256: sha.Sum(nil)})
}

func errDeletedWhileWritten() error {
	return fmt.Errorf("%w: the blob was deleted while it was written", ErrConflict)
}

// complete marks a blob whose chunks are all recorded as stored.
func (s *Service) complete(ctx context.Context, id uuid.UUID, res Written) (Written, error) {
	ok, err := s.repo.MarkStored(ctx, id, res.Size, res.MD5, res.SHA256)
	if err != nil {
		return Written{}, err
	}
	if !ok {
		return Written{}, errDeletedWhileWritten()
	}
	return res, nil
}

// storeChunk seals one chunk, uploads it as a stored file of its own and records where it went.
func (s *Service) storeChunk(ctx context.Context, id uuid.UUID, dataKey []byte, index int, plaintext []byte) error {
	file, err := sealed.SealChunk(dataKey, id, uint32(index), plaintext)
	if err != nil {
		return fmt.Errorf("seal chunk %d: %w", index, err)
	}
	loc, err := s.putFile(ctx, file)
	if err != nil {
		return fmt.Errorf("chunk %d: %w", index, err)
	}
	_, err = s.repo.InsertGroup(ctx, s.newGroup(int64(len(file)), loc, []repo.NewChunk{{
		BlobID:        id,
		Index:         index,
		PlaintextSize: len(plaintext),
		StoredSize:    len(file),
	}}))
	if err != nil {
		s.dropFile(ctx, loc, int64(len(file)))
		if errors.Is(err, repo.ErrNotWriting) {
			return errDeletedWhileWritten()
		}
		return fmt.Errorf("record chunk %d: %w", index, err)
	}
	return nil
}

// abandon marks a blob whose write failed as deleted, dropping its key.
func (s *Service) abandon(id uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), abandonTimeout)
	defer cancel()
	if err := s.repo.MarkDeleted(ctx, id); err != nil {
		s.log.Error("mark failed blob deleted", "blob_id", id, "err", err)
	}
}

// Delete marks a blob deleted, drops its wrapped key and wakes the purger. It is idempotent.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.callError(ctx, "delete", s.repo.MarkDeleted(ctx, id))
}

// DeleteTx deletes blobs as Delete does, in the transaction of the caller, which calls NotifyPurge after its commit.
func (s *Service) DeleteTx(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	return s.repo.MarkDeletedTx(ctx, tx, ids)
}

// NotifyPurge wakes the purger.
func (s *Service) NotifyPurge() { s.repo.NotifyPurge() }
