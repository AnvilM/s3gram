package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
	"project/blobstore/internal/sealed"
)

// Stream is the answer of Read: Length bytes that follow from Body.
type Stream struct {
	Body   io.ReadCloser
	Length int64
}

// Read returns length bytes of the blob starting at offset; a negative length
// means up to the end and a length beyond the end is clamped. The first frame is
// verified before Read returns, so a corrupt blob is reported before any byte.
func (s *Service) Read(ctx context.Context, id uuid.UUID, offset, length int64) (Stream, error) {
	started := time.Now()
	br, err := s.openBlob(ctx, id, offset, length)
	if err != nil {
		s.traffic.operation(ctx, opRead, started, 0, err)
		return Stream{}, err
	}
	// The read is recorded when the stream is closed, so that a failure after the first byte counts.
	br.started = started
	return Stream{Body: br, Length: br.length}, nil
}

// openBlob plans the range of a read and opens its first chunk.
func (s *Service) openBlob(ctx context.Context, id uuid.UUID, offset, length int64) (*blobReader, error) {
	blob, err := s.repo.Blob(ctx, id)
	if errors.Is(err, repo.ErrNotFound) {
		return nil, httpx.NotFound("blob not found")
	}
	if err != nil {
		return nil, err
	}
	if blob.State != repo.StateStored {
		return nil, httpx.NotFound("blob not found")
	}
	if offset >= blob.Size {
		return nil, httpx.ValidationFailed(httpx.Problem{Field: "offset", Problem: "is at or after the end of the blob"})
	}
	if length < 0 || length > blob.Size-offset {
		length = blob.Size - offset
	}
	refs, err := s.repo.ChunksInRange(ctx, id, offset, offset+length)
	if err != nil {
		return nil, err
	}
	plans, err := planChunks(refs, offset, length)
	if err != nil {
		return nil, s.readFailure(ctx, id, err)
	}
	dataKey, err := s.keys.Unwrap(id, blob.WrappedKey)
	if err != nil {
		return nil, s.readFailure(ctx, id, fmt.Errorf("%w: %v", sealed.ErrCorrupt, err))
	}
	br := &blobReader{svc: s, ctx: ctx, id: id, bucket: blob.Bucket, key: dataKey, plans: plans, length: length}
	if err := br.openNext(); err != nil {
		br.closeCurrent()
		return nil, s.readFailure(ctx, id, err)
	}
	return br, nil
}

// chunkPlan is one chunk of a read with the plaintext range taken from it.
type chunkPlan struct {
	ref    repo.ChunkRef
	offset int64
	length int64
}

// planChunks checks that refs cover [offset, offset+length) without a gap and
// cuts the range per chunk.
func planChunks(refs []repo.ChunkRef, offset, length int64) ([]chunkPlan, error) {
	end := offset + length
	plans := make([]chunkPlan, 0, len(refs))
	var covered int64
	for i, r := range refs {
		if int64(r.StoredSize) != sealed.StoredSize(int64(r.PlaintextSize)) {
			return nil, fmt.Errorf("%w: chunk %d has an inconsistent size", sealed.ErrCorrupt, r.Index)
		}
		if (i == 0 && r.Start > offset) || (i > 0 && r.Start != covered) {
			return nil, fmt.Errorf("%w: chunk before %d is missing", sealed.ErrCorrupt, r.Index)
		}
		covered = r.Start + int64(r.PlaintextSize)
		lo := max(offset, r.Start) - r.Start
		hi := min(end, covered) - r.Start
		plans = append(plans, chunkPlan{ref: r, offset: lo, length: hi - lo})
	}
	if len(plans) == 0 || covered < end {
		return nil, fmt.Errorf("%w: chunks do not cover the range", sealed.ErrCorrupt)
	}
	return plans, nil
}

// dataCorrupted is 502 data_corrupted: stored bytes are missing or fail verification.
func dataCorrupted() *httpx.APIError {
	return &httpx.APIError{
		Status:  http.StatusBadGateway,
		Code:    "data_corrupted",
		Message: "stored data is missing or failed verification",
	}
}

// readFailure maps an error that happened before the first byte to the answer.
func (s *Service) readFailure(ctx context.Context, id uuid.UUID, err error) error {
	var apiErr *httpx.APIError
	var limit *tgpool.LimitError
	switch {
	case errors.As(err, &apiErr):
		return err
	case errors.As(err, &limit):
		return httpx.RateLimited(http.StatusServiceUnavailable, limit.RetryAfter)
	case errors.Is(err, errNoReadableFile):
		s.log.WarnContext(ctx, "no readable copy of a chunk", "blob_id", id)
		unreadable := httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "no readable copy of the data")
		unreadable.RetryAfter = unreadableRetryAfter
		return unreadable
	case errors.Is(err, sealed.ErrCorrupt), errors.Is(err, tgpool.ErrNotFound), errors.Is(err, tgpool.ErrLength):
		s.log.ErrorContext(ctx, "blob data is corrupt", "blob_id", id, "err", err)
		return dataCorrupted()
	default:
		s.log.WarnContext(ctx, "blob read failed", "blob_id", id, "err", err)
		return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "storage backend unavailable")
	}
}

// unreadableRetryAfter is the wait that a read without a readable copy asks for.
const unreadableRetryAfter = 30 * time.Second

// errNoReadableFile means that the namespace of the bucket has no readable ok file of a chunk. It says nothing
// about the files themselves.
var errNoReadableFile = errors.New("no ok file of the chunk is readable")

// readableFiles keeps the files that are readable for the bucket, in source order.
func (s *Service) readableFiles(bucket string, files []repo.File) []repo.File {
	p, ok := s.health.current()
	if !ok {
		return nil
	}
	n := p.namespaceOf(bucket)
	var out []repo.File
	for _, f := range files {
		if p.readable(n, f.Location) {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b repo.File) int {
		return n.compareSources(a.Location.ChatID, a.ID, b.Location.ChatID, b.ID)
	})
	return out
}

// openChunk opens the plaintext of a chunk range from one of the readable files of its
// group and verifies the first frame, so that a bad file is seen before a byte
// is delivered. It tries the files in source order; a missing file, a failed
// verification or a failed call moves on to the next one. A file that is
// missing or fails verification is marked bad, a failed call says nothing
// about the file. A chunk without a readable file has its group made due for repair at once. A send limit says nothing about the file either; when limits
// are all that stands in the way the answer is the LimitError with the shortest
// wait. When no file is readable the answer is a failure of the backend, not of
// the data.
func (s *Service) openChunk(ctx context.Context, bucket string, id uuid.UUID, dataKey []byte, p chunkPlan) (*sealed.FrameReader, io.Closer, repo.File, error) {
	files := s.readableFiles(bucket, p.ref.Files)
	if len(files) == 0 {
		s.scheduleRepair(context.WithoutCancel(ctx), p.ref.Files[0].ID)
		return nil, nil, repo.File{}, errNoReadableFile
	}
	var failure error
	var limited *tgpool.LimitError
	// broken reports a failed call that is neither a send limit nor a fault of the file.
	var broken bool
	for _, f := range files {
		fr, body, err := s.openChunkFile(ctx, id, dataKey, p, f.Location)
		if err == nil {
			return fr, body, f, nil
		}
		if ctx.Err() != nil {
			return nil, nil, repo.File{}, err
		}
		if isFileFault(err) {
			s.markBad(ctx, id, f, err)
			if failure == nil {
				failure = err
			}
			continue
		}
		var limit *tgpool.LimitError
		if errors.As(err, &limit) {
			if limited == nil || limit.RetryAfter < limited.RetryAfter {
				limited = limit
			}
			continue
		}
		s.log.WarnContext(ctx, "read of a stored file failed, trying another replica", "blob_id", id, "chunk", p.ref.Index, "err", err)
		failure, broken = err, true
	}
	if limited != nil && !broken {
		return nil, nil, repo.File{}, limited
	}
	return nil, nil, repo.File{}, failure
}

// isFileFault reports whether err proves that a stored file is missing or damaged.
func isFileFault(err error) bool {
	return errors.Is(err, sealed.ErrCorrupt) || errors.Is(err, tgpool.ErrNotFound) || errors.Is(err, tgpool.ErrLength)
}

// markBad records that a stored file is missing or damaged and makes its group due for repair.
func (s *Service) markBad(ctx context.Context, id uuid.UUID, f repo.File, cause error) {
	s.log.ErrorContext(ctx, "stored file is bad", "blob_id", id, "file_id", f.ID, "err", cause)
	if errors.Is(cause, sealed.ErrTag) {
		s.traffic.event(eventTagFailure, 0)
	}
	ctx = context.WithoutCancel(ctx)
	if err := s.repo.MarkFileBad(ctx, f.ID); err != nil {
		s.log.ErrorContext(ctx, "mark stored file bad failed", "file_id", f.ID, "err", err)
		return
	}
	s.traffic.event(eventCopyMarkedBad, 0)
	s.scheduleRepair(ctx, f.ID)
}

// scheduleRepair makes the group of a stored file due for repair at once.
func (s *Service) scheduleRepair(ctx context.Context, fileID int64) {
	if err := s.repo.ScheduleRepairOfFile(ctx, fileID, time.Now().UTC()); err != nil {
		s.log.ErrorContext(ctx, "schedule repair failed", "file_id", fileID, "err", err)
	}
}

// openChunkFile fetches only the stored bytes of one file that the range needs
// and returns the reader of its plaintext, with the body to close. The first
// frame is already verified.
func (s *Service) openChunkFile(ctx context.Context, id uuid.UUID, dataKey []byte, p chunkPlan, at repo.Location) (*sealed.FrameReader, io.Closer, error) {
	ref := p.ref
	plaintextSize := int64(ref.PlaintextSize)
	plan, err := sealed.PlanRange(plaintextSize, p.offset, p.length)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", sealed.ErrCorrupt, err)
	}
	loc := toTG(at)

	var header [sealed.HeaderSize]byte
	var body io.ReadCloser
	if plan.FirstFrame == 0 {
		// The frames follow the header: one read gets both.
		body, err = s.tg.ReadRange(ctx, loc, ref.GroupOffset, plan.StoredEnd)
		if err != nil {
			return nil, nil, err
		}
		if err := readHeader(body, header[:]); err != nil {
			body.Close()
			return nil, nil, err
		}
	} else {
		hb, err := s.tg.ReadRange(ctx, loc, ref.GroupOffset, sealed.HeaderSize)
		if err != nil {
			return nil, nil, err
		}
		err = readHeader(hb, header[:])
		hb.Close()
		if err != nil {
			return nil, nil, err
		}
		body, err = s.tg.ReadRange(ctx, loc, ref.GroupOffset+plan.StoredStart, plan.StoredEnd-plan.StoredStart)
		if err != nil {
			return nil, nil, err
		}
	}
	fr, err := sealed.NewFrameReader(dataKey, header[:], id, uint32(ref.Index), plaintextSize, plan, body)
	if err == nil {
		err = fr.Prime()
	}
	if err != nil {
		body.Close()
		return nil, nil, err
	}
	return fr, body, nil
}

// readHeader reads the chunk file header; a short header is corruption.
func readHeader(r io.Reader, header []byte) error {
	if _, err := io.ReadFull(r, header); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("%w: short header", sealed.ErrCorrupt)
		}
		return fmt.Errorf("read header: %w", err)
	}
	return nil
}

// blobReader streams the plaintext of consecutive chunks, opening each lazily.
type blobReader struct {
	svc     *Service
	ctx     context.Context
	id      uuid.UUID
	bucket  string
	key     []byte
	plans   []chunkPlan
	next    int
	cur     *sealed.FrameReader
	curFile repo.File
	body    io.Closer
	// The record of the read: its range, what was delivered of it and the failure that ended it.
	started   time.Time
	length    int64
	delivered int64
	failure   error
	recorded  bool
}

// openNext opens the next chunk; its first frame is verified.
func (b *blobReader) openNext() error {
	fr, body, file, err := b.svc.openChunk(b.ctx, b.bucket, b.id, b.key, b.plans[b.next])
	if err != nil {
		return err
	}
	b.next++
	b.cur, b.curFile, b.body = fr, file, body
	return nil
}

// openLater opens a chunk after bytes were delivered: the answer cannot report a send limit any more, so the
// reader waits it out.
func (b *blobReader) openLater() error {
	var waited time.Duration
	for {
		err := b.openNext()
		var limit *tgpool.LimitError
		if !errors.As(err, &limit) {
			return err
		}
		if err := b.svc.waitLimit(b.ctx, &waited, limit); err != nil {
			return err
		}
	}
}

func (b *blobReader) Read(p []byte) (int, error) {
	n, err := b.read(p)
	b.delivered += int64(n)
	if err != nil && err != io.EOF {
		b.failure = err
	}
	return n, err
}

func (b *blobReader) read(p []byte) (int, error) {
	for {
		if b.cur == nil {
			if b.next >= len(b.plans) {
				return 0, io.EOF
			}
			if err := b.openLater(); err != nil {
				return 0, err
			}
		}
		n, err := b.cur.Read(p)
		if err == io.EOF {
			b.closeCurrent()
			if n > 0 {
				return n, nil
			}
			continue
		}
		if err != nil && isFileFault(err) && b.ctx.Err() == nil {
			// Bytes of this chunk are already delivered, so another replica cannot take over.
			b.svc.markBad(b.ctx, b.id, b.curFile, err)
		}
		return n, err
	}
}

// Close releases the open chunk and records the read.
func (b *blobReader) Close() error {
	b.closeCurrent()
	if !b.recorded {
		b.recorded = true
		b.record()
	}
	return nil
}

// record counts the read with the bytes it delivered.
func (b *blobReader) record() {
	ctx, err := b.ctx, b.failure
	var apiErr *httpx.APIError
	switch {
	case err == nil && b.delivered < b.length:
		// The caller stopped taking bytes.
		err = context.Canceled
	case err != nil && !errors.As(err, &apiErr) && outcomeOf(ctx, err) == "internal":
		// A call that failed in the middle of a stream is a failure of the backend.
		err = httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "storage backend unavailable")
	}
	b.svc.traffic.operation(ctx, opRead, b.started, b.delivered, err)
}

func (b *blobReader) closeCurrent() {
	if b.body != nil {
		_ = b.body.Close()
	}
	b.body, b.cur = nil, nil
}
