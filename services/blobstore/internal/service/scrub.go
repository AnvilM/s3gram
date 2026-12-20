package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// scrubRetryDelay is the wait before the scrub retries a group whose check was cut short by tgpool.
const scrubRetryDelay = time.Minute

// Scrubber walks the stored files that can be read, checks every chunk against
// its recorded SHA-256 and marks the files that do not match as bad. It does
// not repair: a group with a bad file is handed to the replicator. It handles
// ciphertext only; it has no key.
type Scrubber struct {
	repo         *repo.Repo
	tg           *tgpool.Client
	health       *PoolHealth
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
	idle     bool
}

// NewScrubber creates a Scrubber that reads at most bytesPerSecond bytes per
// second and starts a new pass passInterval after the previous one started.
func NewScrubber(r *repo.Repo, tg *tgpool.Client, health *PoolHealth, bytesPerSecond int64, passInterval time.Duration, log *slog.Logger) *Scrubber {
	return &Scrubber{repo: r, tg: tg, health: health, bytesPerSec: bytesPerSecond, passInterval: passInterval, log: log}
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
		s.log.InfoContext(ctx, "scrub pass done", "groups", s.pass.groups, "bad_files", s.pass.badFiles)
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

// scrubGroup checks every ok file of the group whose location can be read. A group that got a bad file is made
// due for repair. An error means the check was cut short by a failure that says nothing about the files.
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

	found := false
	for _, f := range files {
		if f.State != repo.FileOK {
			continue
		}
		// INV BLB-15: a file behind an unreadable bot or chat is skipped; its state stays ok until a verification fails.
		if !s.health.Readable(f.Location) {
			continue
		}
		fault, err := s.verify(ctx, g, f, chunks)
		if err != nil {
			return err
		}
		if fault == nil {
			continue
		}
		s.log.ErrorContext(ctx, "stored file failed the scrub", "group_id", g.ID, "file_id", f.ID, "err", fault)
		if err := s.repo.MarkFileBad(ctx, f.ID); err != nil {
			return err
		}
		s.pass.badFiles++
		found = true
	}
	if found {
		return s.repo.ScheduleRepair(ctx, g.ID, time.Now().UTC())
	}
	return nil
}

// verify streams the whole stored file through tgpool and checks every chunk
// range against its recorded SHA-256. fault is set when the file is missing,
// has the wrong length or holds a chunk that does not match; err is set when
// the check could not be completed.
func (s *Scrubber) verify(ctx context.Context, g repo.Group, f repo.StoredFile, chunks []repo.GroupChunk) (fault, err error) {
	vs, err := openVerified(ctx, s.tg, f.Location, g.Size, chunks, s.bytesPerSec)
	switch {
	case errors.Is(err, tgpool.ErrNotFound), errors.Is(err, tgpool.ErrLength):
		return err, nil
	case err != nil:
		return nil, err
	}
	defer vs.Close()
	// INV BLB-10: one stored file is read at a time, and only ciphertext is hashed.
	if _, err := io.Copy(io.Discard, vs); err != nil {
		return nil, err
	}
	return vs.result(), nil
}
