package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/wake"
	"project/blobstore/internal/repo"
)

const (
	// repairRetryDelay is the wait before a group whose repair failed for a passing reason is tried again.
	repairRetryDelay = 5 * time.Minute
	// repairLease is how long a claimed group stays away from other workers; a repair that dies within it is taken again after it.
	repairLease = 10 * time.Minute
	// bookkeepingTimeout bounds the database writes that end a repair; a cancelled context must not cut them.
	bookkeepingTimeout = 30 * time.Second
)

// Replicator brings every file group that is due to one counted copy per copy slot. It is the only code that
// adds a copy after the first: new writes, the loss of a bot or chat, read findings and new chats all end here.
// It handles ciphertext only; it has no key.
type Replicator struct {
	repo        *repo.Repo
	tg          *tgpool.Client
	health      *PoolHealth
	pools       []string
	wake        *wake.Signal
	concurrency int
	bytesPerSec int64
	log         *slog.Logger
}

// NewReplicator creates a Replicator for the copy slots named by pools. It repairs up to
// concurrency groups at the same time and resends at most bytesPerSecond bytes per second in each resend.
func NewReplicator(r *repo.Repo, tg *tgpool.Client, health *PoolHealth, pools []string, signal *wake.Signal, concurrency int, bytesPerSecond int64, log *slog.Logger) *Replicator {
	return &Replicator{repo: r, tg: tg, health: health, pools: pools, wake: signal, concurrency: concurrency, bytesPerSec: bytesPerSecond, log: log}
}

// Run repairs due groups until ctx ends: when a group becomes due and at the earliest scheduled time.
func (r *Replicator) Run(ctx context.Context) { r.wake.Run(ctx, r.round) }

// round claims up to concurrency due groups and repairs them at the same time.
func (r *Replicator) round(ctx context.Context) (time.Duration, error) {
	claimed, err := r.repo.ClaimRepair(ctx, r.concurrency, repairLease)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	for _, c := range claimed {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.repairGroup(ctx, c)
		}()
	}
	wg.Wait()
	if len(claimed) >= r.concurrency {
		// A full batch: more groups may be waiting.
		return 0, nil
	}
	wait, ok, err := r.repo.NextRepair(ctx)
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return wake.Idle, nil
	case len(claimed) == 0:
		// A due group that could not be claimed is locked; it is not run for at once.
		return max(wait, time.Second), nil
	}
	return wait, nil
}

// repairGroup repairs one claimed group and ends its claim. A group whose slots are all filled, or that nothing
// can be done for until the pool changes, is no longer due; the latter is parked until the next read of the pool
// health. When the pool health was read during the repair, such a group is due at once instead, because the
// repair judged by the older answer. A passing failure makes the group due again after a delay, and a send limit
// after its wait. The replicator never waits for a limit. A repair that is cut short by the end of the process
// leaves the claim to expire.
func (r *Replicator) repairGroup(ctx context.Context, c repo.ClaimedGroup) {
	since := r.health.Generation()
	retry := r.repair(ctx, c.Group)
	if ctx.Err() != nil {
		return
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	r.health.Settle(since, func(changed bool) {
		var due *time.Time
		if retry > 0 || changed {
			at := time.Now().Add(retry)
			due = &at
		}
		if err := r.repo.FinishRepair(bg, c, due); err != nil {
			r.log.ErrorContext(ctx, "end of repair not recorded", "group_id", c.ID, "err", err)
		}
	})
}

// source is a file that a copy can be made from.
type source struct {
	file repo.StoredFile
	// readable is false for an adoptable file: its chat can be forwarded from, but its bot cannot read it.
	readable bool
}

// sourceError marks a failure of the source of a resend, as opposed to a failure of the target.
type sourceError struct{ err error }

func (e *sourceError) Error() string { return "source: " + e.err.Error() }
func (e *sourceError) Unwrap() error { return e.err }

// repair makes one counted copy per slot of the group. It returns the wait before the group is tried again: the
// shortest wait of a send limit that stopped a copy, or repairRetryDelay after a passing failure. It returns 0
// when the group is not to be tried on a timer: every slot holds a counted copy, or the group has no usable
// source or a slot has no target, which only a change of the pool can cure.
func (r *Replicator) repair(ctx context.Context, g repo.Group) time.Duration {
	files, err := r.repo.GroupFiles(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the files of a group failed", g.ID, err)
		return repairRetryDelay
	}
	chunks, err := r.repo.GroupChunks(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the chunks of a group failed", g.ID, err)
		return repairRetryDelay
	}
	if len(chunks) == 0 {
		// Nothing refers to the group any more; the purge removes it.
		return 0
	}

	var counted, bad []repo.StoredFile
	for _, f := range files {
		switch {
		case f.State != repo.FileOK:
			bad = append(bad, f)
		case r.health.Counts(f.Location):
			counted = append(counted, f)
		}
	}
	missing := r.missingSlots(counted)
	if len(missing) == 0 {
		return r.finish(ctx, g.ID, counted, bad)
	}

	sources := r.sources(files)
	if len(sources) == 0 {
		r.log.ErrorContext(ctx, "data loss: no readable or adoptable file in the group", "group_id", g.ID, "chunks", len(chunks))
		return 0
	}
	avoid := make([]tgpool.Pair, len(counted))
	for i, f := range counted {
		avoid[i] = tgpool.Pair{BotID: f.Location.BotID, ChatID: f.Location.ChatID}
	}
	var limited time.Duration
	var failed, blocked bool
	for _, slot := range missing {
		pool := r.pools[slot]
		loc, err := r.makeCopy(ctx, g, chunks, sources, pool, avoid)
		if err != nil {
			if ctx.Err() != nil {
				return repairRetryDelay
			}
			var limit *tgpool.LimitError
			switch {
			case errors.As(err, &limit):
				if limited == 0 || limit.RetryAfter < limited {
					limited = limit.RetryAfter
				}
			case errors.Is(err, tgpool.ErrNoTarget), errors.Is(err, errNoSource):
				r.log.WarnContext(ctx, "no way to copy a group until the pool changes", "group_id", g.ID, "pool", pool, "err", err)
				blocked = true
			default:
				r.log.WarnContext(ctx, "copy of a group failed", "group_id", g.ID, "pool", pool, "err", err)
				failed = true
			}
			continue
		}
		ok, err := r.repo.AddReplica(ctx, g.ID, pool, fromTG(loc))
		if err != nil || !ok {
			r.dropFile(ctx, loc, pool, g.Size)
			if err == nil {
				// The purge removed the group meanwhile.
				return 0
			}
			r.logError(ctx, "record of a copy failed", g.ID, err)
			failed = true
			continue
		}
		avoid = append(avoid, tgpool.Pair{BotID: loc.BotID, ChatID: loc.ChatID})
		counted = append(counted, repo.StoredFile{State: repo.FileOK, Pool: pool, Location: fromTG(loc)})
	}
	switch {
	case limited > 0:
		return limited
	case failed:
		return repairRetryDelay
	case blocked:
		return 0
	}
	return r.finish(ctx, g.ID, counted, bad)
}

// finish removes the bad files of a group whose slots are all filled and returns the wait of repair.
func (r *Replicator) finish(ctx context.Context, groupID int64, counted, bad []repo.StoredFile) time.Duration {
	if r.removeBad(ctx, groupID, counted, bad) {
		return 0
	}
	return repairRetryDelay
}

// missingSlots returns the copy slots that no counted file fills. A slot is filled by an unused counted file whose
// recorded pool is the pool of the slot; counted files beyond the slots fill nothing and are kept.
func (r *Replicator) missingSlots(counted []repo.StoredFile) []int {
	// INV BLB-14: only a counted file fills a slot, and one file fills one slot.
	used := make([]bool, len(counted))
	var missing []int
slots:
	for i, pool := range r.pools {
		for j, f := range counted {
			if !used[j] && f.Pool == pool {
				used[j] = true
				continue slots
			}
		}
		missing = append(missing, i)
	}
	return missing
}

// sources lists the ok files a copy can be made from, best first: readable counted files, then readable files
// that are being drained, then adoptable files, which can only be forwarded.
func (r *Replicator) sources(files []repo.StoredFile) []source {
	var counted, draining, adoptable []source
	for _, f := range files {
		if f.State != repo.FileOK {
			continue
		}
		switch {
		case r.health.Counts(f.Location):
			counted = append(counted, source{file: f, readable: true})
		case r.health.Readable(f.Location):
			draining = append(draining, source{file: f, readable: true})
		case r.health.Adoptable(f.Location):
			adoptable = append(adoptable, source{file: f})
		}
	}
	return append(append(counted, draining...), adoptable...)
}

// errNoSource means that no file of the group can be read for a resend.
var errNoSource = errors.New("no readable source")

// makeCopy makes one new file of the group in the pool: by forwarding when tgpool can, by resending the bytes
// otherwise. When there is nothing to resend, the failure of the forward is the failure of the copy.
func (r *Replicator) makeCopy(ctx context.Context, g repo.Group, chunks []repo.GroupChunk, sources []source, pool string, avoid []tgpool.Pair) (tgpool.Location, error) {
	loc, ok, forwardErr := r.forward(ctx, g, sources, pool, avoid)
	if ok {
		return loc, nil
	}
	var limit *tgpool.LimitError
	if errors.As(forwardErr, &limit) {
		return tgpool.Location{}, forwardErr
	}
	loc, err := r.resend(ctx, g, chunks, sources, pool, avoid)
	if errors.Is(err, errNoSource) && forwardErr != nil {
		return tgpool.Location{}, forwardErr
	}
	return loc, err
}

// forward asks tgpool to forward one source into the pool. Each source chat is asked once. It reports false with
// a nil error when forwarding cannot be done at all or its result is not the file. Any other error says why the
// forward did not happen; the caller may still resend, except after a send limit.
func (r *Replicator) forward(ctx context.Context, g repo.Group, sources []source, pool string, avoid []tgpool.Pair) (tgpool.Location, bool, error) {
	tried := make(map[int64]bool)
	for _, s := range sources {
		chat := s.file.Location.ChatID
		if tried[chat] {
			continue
		}
		tried[chat] = true
		stored, err := r.tg.Copy(ctx, tgpool.CopyRequest{Source: toTG(s.file.Location), Size: g.Size, Pool: pool, Avoid: avoid})
		switch {
		case err == nil:
			if stored.Size != g.Size {
				r.dropFile(ctx, stored.Location, pool, g.Size)
				r.log.WarnContext(ctx, "forwarded copy has another size than the group", "group_id", g.ID, "size", stored.Size, "want", g.Size)
				return tgpool.Location{}, false, nil
			}
			return stored.Location, true, nil
		case errors.Is(err, tgpool.ErrCopyUnsupported), errors.Is(err, tgpool.ErrNotFound):
			continue
		default:
			var limit *tgpool.LimitError
			if !errors.As(err, &limit) && ctx.Err() == nil {
				r.log.WarnContext(ctx, "forward of a group failed", "group_id", g.ID, "pool", pool, "err", err)
			}
			return tgpool.Location{}, false, err
		}
	}
	return tgpool.Location{}, false, nil
}

// resend streams a readable source to the pool, trying the next source when one is faulty. A failure that
// belongs to the target ends the attempt, because another source would meet the same failure.
func (r *Replicator) resend(ctx context.Context, g repo.Group, chunks []repo.GroupChunk, sources []source, pool string, avoid []tgpool.Pair) (tgpool.Location, error) {
	last := errNoSource
	for _, s := range sources {
		if !s.readable {
			continue
		}
		loc, err := r.resendFrom(ctx, g, chunks, s.file, pool, avoid)
		if err == nil {
			return loc, nil
		}
		var se *sourceError
		if !errors.As(err, &se) || ctx.Err() != nil {
			return tgpool.Location{}, err
		}
		last = err
	}
	return tgpool.Location{}, last
}

// resendFrom uploads the bytes of one source file to the pool. A source that fails verification is marked bad.
func (r *Replicator) resendFrom(ctx context.Context, g repo.Group, chunks []repo.GroupChunk, src repo.StoredFile, pool string, avoid []tgpool.Pair) (tgpool.Location, error) {
	vs, err := openVerified(ctx, r.tg, src.Location, g.Size, chunks, r.bytesPerSec)
	if err != nil {
		if isFileFault(err) {
			r.markBad(ctx, g.ID, src, err)
		}
		return tgpool.Location{}, &sourceError{err: err}
	}
	defer vs.Close()
	// INV BLB-9: a resent copy is verified while it is sent; a copy that does not match its source is deleted.
	stored, err := r.tg.Put(ctx, vs, tgpool.PutOptions{Purpose: tgpool.PurposeReplicate, Pool: pool, Avoid: avoid})
	if err != nil {
		if vs.readErr != nil {
			return tgpool.Location{}, &sourceError{err: vs.readErr}
		}
		return tgpool.Location{}, err
	}
	if fault := vs.result(); fault != nil {
		r.dropFile(ctx, stored.Location, pool, g.Size)
		r.markBad(ctx, g.ID, src, fault)
		return tgpool.Location{}, &sourceError{err: fault}
	}
	if stored.Size != g.Size {
		r.dropFile(ctx, stored.Location, pool, g.Size)
		return tgpool.Location{}, fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, g.Size)
	}
	return stored.Location, nil
}

// removeBad deletes the bad files of a group whose slots are all filled, through tgpool and then their rows.
// It reports true when every bad file is gone and the group needs no further repair. A file whose deletion tgpool
// did not accept keeps its row and the group is reported as not done.
func (r *Replicator) removeBad(ctx context.Context, groupID int64, counted, bad []repo.StoredFile) bool {
	keep := make(map[int64]bool, len(counted))
	for _, f := range counted {
		keep[f.ID] = true
	}
	for _, f := range bad {
		// INV BLB-14: repair never deletes a counted file.
		if keep[f.ID] {
			continue
		}
		// INV BLB-17: stored file rows are removed only after tgpool accepted the deletion.
		if err := r.tg.Delete(ctx, toTG(f.Location)); err != nil {
			r.logError(ctx, "delete bad stored file failed", groupID, err)
			return false
		}
		if err := r.repo.DeleteStoredFile(ctx, f.ID); err != nil {
			r.logError(ctx, "remove the row of a bad stored file failed", groupID, err)
			return false
		}
	}
	return true
}

// markBad records that a source file is missing or fails verification.
func (r *Replicator) markBad(ctx context.Context, groupID int64, f repo.StoredFile, cause error) {
	r.log.ErrorContext(ctx, "stored file is bad", "group_id", groupID, "file_id", f.ID, "err", cause)
	if err := r.repo.MarkFileBad(context.WithoutCancel(ctx), f.ID); err != nil {
		r.logError(ctx, "mark stored file bad failed", groupID, err)
	}
}

// dropFile deletes a file of the pool that no row refers to.
func (r *Replicator) dropFile(ctx context.Context, loc tgpool.Location, pool string, size int64) {
	dropFile(ctx, r.tg, r.repo, r.log, loc, pool, size)
}

func (r *Replicator) logError(ctx context.Context, msg string, groupID int64, err error) {
	if ctx.Err() == nil {
		r.log.ErrorContext(ctx, msg, "group_id", groupID, "err", err)
	}
}
