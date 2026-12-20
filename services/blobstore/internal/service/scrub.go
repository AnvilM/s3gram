package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// scrubRetryDelay is the wait before the scrub retries a group whose check was cut short by tgpool.
const scrubRetryDelay = time.Minute

// Scrubber walks the stored files, checks every chunk against its recorded
// SHA-256 and repairs groups that have lost a replica. It handles ciphertext
// only; it has no key.
type Scrubber struct {
	repo         *repo.Repo
	tg           *tgpool.Client
	replicas     int
	bytesPerSec  int64
	passInterval time.Duration
	log          *slog.Logger

	pass scrubPass
}

// scrubPass counts what one pass found; it lives in memory only.
type scrubPass struct {
	started  time.Time
	groups   int
	badFiles int
	repaired int
	lost     int
	idle     bool
}

// NewScrubber creates a Scrubber that reads at most bytesPerSecond bytes per
// second and starts a new pass passInterval after the previous one started.
func NewScrubber(r *repo.Repo, tg *tgpool.Client, replicas int, bytesPerSecond int64, passInterval time.Duration, log *slog.Logger) *Scrubber {
	return &Scrubber{repo: r, tg: tg, replicas: replicas, bytesPerSec: bytesPerSecond, passInterval: passInterval, log: log}
}

// Run scrubs until ctx ends. An error ends a step, never the loop.
func (s *Scrubber) Run(ctx context.Context) {
	for {
		delay := s.step(ctx)
		if delay <= 0 {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// step checks the next group of the pass, or begins or ends a pass. It returns how long to wait before the next step.
func (s *Scrubber) step(ctx context.Context) time.Duration {
	st, err := s.repo.ScrubState(ctx)
	if err != nil {
		s.logError(ctx, "read scrub state failed", err)
		return scrubRetryDelay
	}
	if st.PassStartedAt == nil {
		return s.startPass(ctx)
	}
	g, found, err := s.repo.NextGroup(ctx, st.LastGroupID)
	if err != nil {
		s.logError(ctx, "select next group failed", err)
		return scrubRetryDelay
	}
	if !found {
		return s.endPass(ctx, *st.PassStartedAt)
	}
	if err := s.scrubGroup(ctx, g); err != nil {
		if ctx.Err() == nil {
			s.log.WarnContext(ctx, "scrub of a group interrupted", "group_id", g.ID, "err", err)
		}
		return scrubRetryDelay
	}
	s.pass.groups++
	if err := s.repo.SetScrubCursor(ctx, g.ID); err != nil {
		s.logError(ctx, "set scrub cursor failed", err)
		return scrubRetryDelay
	}
	return 0
}

func (s *Scrubber) startPass(ctx context.Context) time.Duration {
	now := time.Now().UTC()
	if err := s.repo.StartScrubPass(ctx, now); err != nil {
		s.logError(ctx, "start scrub pass failed", err)
		return scrubRetryDelay
	}
	s.pass = scrubPass{started: now}
	s.log.InfoContext(ctx, "scrub pass started")
	return 0
}

// endPass reports a finished pass once and waits until the next one is due.
func (s *Scrubber) endPass(ctx context.Context, started time.Time) time.Duration {
	if !s.pass.idle {
		s.pass.idle = true
		s.log.InfoContext(ctx, "scrub pass done",
			"groups", s.pass.groups, "bad_files", s.pass.badFiles, "repaired", s.pass.repaired, "lost", s.pass.lost)
	}
	if wait := time.Until(started.Add(s.passInterval)); wait > 0 {
		return wait
	}
	return s.startPass(ctx)
}

func (s *Scrubber) logError(ctx context.Context, msg string, err error) {
	if ctx.Err() == nil {
		s.log.ErrorContext(ctx, msg, "err", err)
	}
}

// scrubGroup checks every ok file of the group and repairs the group. An error
// means the check was cut short by a failure that says nothing about the files.
func (s *Scrubber) scrubGroup(ctx context.Context, g repo.Group) error {
	files, err := s.repo.GroupFiles(ctx, g.ID)
	if err != nil {
		return err
	}
	chunks, err := s.repo.GroupChunks(ctx, g.ID)
	if err != nil {
		return err
	}
	if len(chunks) == 0 {
		return nil
	}

	var good, bad []repo.StoredFile
	for _, f := range files {
		if f.State != repo.FileOK {
			bad = append(bad, f)
			continue
		}
		fault, err := s.verify(ctx, g, f, chunks)
		if err != nil {
			return err
		}
		if fault != nil {
			s.log.ErrorContext(ctx, "stored file failed the scrub", "group_id", g.ID, "file_id", f.ID, "err", fault)
			if err := s.repo.MarkFileBad(ctx, f.ID); err != nil {
				return err
			}
			s.pass.badFiles++
			bad = append(bad, f)
			continue
		}
		good = append(good, f)
	}
	if len(good) == 0 {
		s.pass.lost++
		s.log.ErrorContext(ctx, "data loss: no readable file in the group", "group_id", g.ID, "chunks", len(chunks))
		return nil
	}

	for len(good) < s.replicas {
		f, err := s.repair(ctx, g, good, chunks)
		if err != nil {
			// The next pass tries again.
			s.log.WarnContext(ctx, "repair of a group failed", "group_id", g.ID, "ok", len(good), "replicas", s.replicas, "err", err)
			break
		}
		good = append(good, f)
		s.pass.repaired++
	}
	for _, f := range bad {
		if err := s.tg.Delete(ctx, toTG(f.Location)); err != nil && !errors.Is(err, tgpool.ErrNotFound) {
			s.log.WarnContext(ctx, "delete bad stored file failed", "group_id", g.ID, "file_id", f.ID, "err", err)
		}
		if err := s.repo.DeleteStoredFile(ctx, f.ID); err != nil {
			return err
		}
	}
	return nil
}

// verify streams the whole stored file through tgpool and checks every chunk
// range against its recorded SHA-256. fault is set when the file is missing,
// has the wrong length or holds a chunk that does not match; err is set when
// the check could not be completed.
func (s *Scrubber) verify(ctx context.Context, g repo.Group, f repo.StoredFile, chunks []repo.GroupChunk) (fault, err error) {
	body, err := s.tg.ReadRange(ctx, toTG(f.Location), 0, g.Size)
	switch {
	case errors.Is(err, tgpool.ErrNotFound), errors.Is(err, tgpool.ErrLength):
		return err, nil
	case err != nil:
		return nil, err
	}
	defer body.Close()
	v := newVerifier(g.Size, chunks)
	// INV BLB-10: one stored file is read at a time, and only ciphertext is hashed.
	if _, err := io.Copy(io.Discard, io.TeeReader(newThrottle(ctx, body, s.bytesPerSec), v)); err != nil {
		return nil, err
	}
	return v.result(), nil
}

// repair uploads one more copy of the group, streamed from a file that passed
// the check, to a (bot, chat) pair that holds none of the good files, and records it.
func (s *Scrubber) repair(ctx context.Context, g repo.Group, good []repo.StoredFile, chunks []repo.GroupChunk) (repo.StoredFile, error) {
	used := make([]tgpool.Pair, len(good))
	for i, f := range good {
		used[i] = tgpool.Pair{BotID: f.Location.BotID, ChatID: f.Location.ChatID}
	}
	src := good[0]
	body, err := s.tg.ReadRange(ctx, toTG(src.Location), 0, g.Size)
	if err != nil {
		return repo.StoredFile{}, fmt.Errorf("read the source file: %w", err)
	}
	defer body.Close()
	v := newVerifier(g.Size, chunks)
	// INV BLB-9: the copy is the stream of a verified file, checked again while it is sent.
	stored, err := s.tg.Put(ctx, io.TeeReader(newThrottle(ctx, body, s.bytesPerSec), v), used)
	if err != nil {
		return repo.StoredFile{}, err
	}
	if fault := v.result(); fault != nil || stored.Size != g.Size {
		s.dropOrphan(ctx, stored.Location)
		if fault == nil {
			fault = fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, g.Size)
		}
		return repo.StoredFile{}, fmt.Errorf("the copy does not match the source: %w", fault)
	}
	l := fromTG([]tgpool.Location{stored.Location})[0]
	ok, err := s.repo.AddReplica(ctx, g.ID, l)
	if err != nil || !ok {
		s.dropOrphan(ctx, stored.Location)
		if err == nil {
			err = errors.New("the group was purged meanwhile")
		}
		return repo.StoredFile{}, err
	}
	return repo.StoredFile{State: repo.FileOK, Location: l}, nil
}

// dropOrphan deletes a file that no row refers to.
func (s *Scrubber) dropOrphan(ctx context.Context, loc tgpool.Location) {
	if err := s.tg.Delete(context.WithoutCancel(ctx), loc); err != nil {
		s.log.WarnContext(ctx, "delete unreferenced stored file failed", "err", err)
	}
}

// verifier hashes the chunk ranges of a stored file as its bytes pass through
// Write, without buffering them. Bytes outside every chunk range are counted only.
type verifier struct {
	size   int64
	chunks []repo.GroupChunk
	next   int
	pos    int64
	h      hash.Hash
	fault  error
}

func newVerifier(size int64, chunks []repo.GroupChunk) *verifier {
	return &verifier{size: size, chunks: chunks, h: sha256.New()}
}

// Write implements io.Writer; it never fails.
func (v *verifier) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if v.next >= len(v.chunks) {
			v.pos += int64(len(p))
			break
		}
		c := v.chunks[v.next]
		if v.pos < c.Offset {
			skip := min(int64(len(p)), c.Offset-v.pos)
			v.pos += skip
			p = p[skip:]
			continue
		}
		take := min(int64(len(p)), c.Offset+c.Size-v.pos)
		v.h.Write(p[:take])
		v.pos += take
		p = p[take:]
		if v.pos == c.Offset+c.Size {
			if v.fault == nil && !bytes.Equal(v.h.Sum(nil), c.CiphertextSHA256) {
				v.fault = fmt.Errorf("chunk %d of blob %s does not match its hash", c.Index, c.BlobID)
			}
			v.h.Reset()
			v.next++
		}
	}
	return n, nil
}

// result reports the first chunk that did not match, or a stream of the wrong length.
func (v *verifier) result() error {
	switch {
	case v.fault != nil:
		return v.fault
	case v.pos != v.size:
		return fmt.Errorf("the file has %d bytes, expected %d", v.pos, v.size)
	case v.next < len(v.chunks):
		return fmt.Errorf("chunk %d of blob %s lies beyond the end of the file", v.chunks[v.next].Index, v.chunks[v.next].BlobID)
	}
	return nil
}

// throttle limits the rate at which a stream is read.
type throttle struct {
	ctx   context.Context
	r     io.Reader
	rate  int64
	start time.Time
	n     int64
}

func newThrottle(ctx context.Context, r io.Reader, bytesPerSecond int64) *throttle {
	return &throttle{ctx: ctx, r: r, rate: bytesPerSecond, start: time.Now()}
}

func (t *throttle) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.n += int64(n)
	if due := t.start.Add(time.Duration(t.n) * time.Second / time.Duration(t.rate)); time.Until(due) > 0 {
		timer := time.NewTimer(time.Until(due))
		select {
		case <-t.ctx.Done():
			timer.Stop()
			return n, t.ctx.Err()
		case <-timer.C:
		}
	}
	return n, err
}
