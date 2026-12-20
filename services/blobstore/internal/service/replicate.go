package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

const (
	// repairRetryDelay is the wait before a group whose repair failed, or found no target, is tried again.
	repairRetryDelay = 5 * time.Minute
	// repairLease is how long a claimed group stays away from other workers; a repair that dies within it is taken again after it.
	repairLease = 10 * time.Minute
	// bookkeepingTimeout bounds the database writes that end a repair; a cancelled context must not cut them.
	bookkeepingTimeout = 30 * time.Second
)

// Replicator brings every file group that is due to one counted copy per copy slot. It is the only code that
// adds a copy after the first: new writes, the loss of a bot or chat, scrub findings and new chats all end here.
// It handles ciphertext only; it has no key.
type Replicator struct {
	repo        *repo.Repo
	tg          *tgpool.Client
	health      *PoolHealth
	pools       []string
	interval    time.Duration
	concurrency int
	bytesPerSec int64
	log         *slog.Logger
}

// NewReplicator creates a Replicator for the copy slots named by pools. It polls every interval, repairs up to
// concurrency groups at the same time and resends at most bytesPerSecond bytes per second in each resend.
func NewReplicator(r *repo.Repo, tg *tgpool.Client, health *PoolHealth, pools []string, interval time.Duration, concurrency int, bytesPerSecond int64, log *slog.Logger) *Replicator {
	return &Replicator{repo: r, tg: tg, health: health, pools: pools, interval: interval, concurrency: concurrency, bytesPerSec: bytesPerSecond, log: log}
}

// Run repairs due groups until ctx ends. At the start every group that has fewer ok files than copy slots is made due,
// which covers a pool that was added to the copy slots.
func (r *Replicator) Run(ctx context.Context) {
	if n, err := r.repo.ScheduleUnderReplicated(ctx, len(r.pools)); err != nil {
		r.log.WarnContext(ctx, "schedule of under-replicated groups failed", "err", err)
	} else if n > 0 {
		r.log.InfoContext(ctx, "under-replicated groups scheduled", "groups", n)
	}
	for ctx.Err() == nil {
		if r.round(ctx) >= r.concurrency {
			// A full batch: more groups may be waiting.
			continue
		}
		t := time.NewTimer(r.interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// round claims up to concurrency due groups and repairs them at the same time. It returns the number of groups it claimed.
func (r *Replicator) round(ctx context.Context) int {
	claimed, err := r.repo.ClaimRepair(ctx, r.concurrency, repairLease)
	if err != nil {
		if ctx.Err() == nil {
			r.log.ErrorContext(ctx, "claim of groups for repair failed", "err", err)
		}
		return 0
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
	return len(claimed)
}

// repairGroup repairs one claimed group and ends its claim: the group is no longer due when every slot holds a
// counted copy, and due again after repairRetryDelay otherwise. A repair that is cut short by the end of the
// process leaves the claim to expire.
func (r *Replicator) repairGroup(ctx context.Context, c repo.ClaimedGroup) {
	done := r.repair(ctx, c.Group)
	if ctx.Err() != nil {
		return
	}
	var due *time.Time
	if !done {
		at := time.Now().Add(repairRetryDelay)
		due = &at
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	if err := r.repo.FinishRepair(bg, c, due); err != nil {
		r.log.ErrorContext(ctx, "end of repair not recorded", "group_id", c.ID, "err", err)
	}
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

// repair makes one counted copy per slot of the group. It reports whether every slot holds one afterwards.
func (r *Replicator) repair(ctx context.Context, g repo.Group) bool {
	files, err := r.repo.GroupFiles(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the files of a group failed", g.ID, err)
		return false
	}
	chunks, err := r.repo.GroupChunks(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the chunks of a group failed", g.ID, err)
		return false
	}
	if len(chunks) == 0 {
		// Nothing refers to the group any more; the purge removes it.
		return true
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
		return r.removeBad(ctx, g.ID, counted, bad)
	}

	sources := r.sources(files)
	if len(sources) == 0 {
		r.log.ErrorContext(ctx, "data loss: no readable or adoptable file in the group", "group_id", g.ID, "chunks", len(chunks))
		return false
	}
	avoid := make([]tgpool.Pair, len(counted))
	for i, f := range counted {
		avoid[i] = tgpool.Pair{BotID: f.Location.BotID, ChatID: f.Location.ChatID}
	}
	complete := true
	for _, slot := range missing {
		pool := r.pools[slot]
		loc, err := r.makeCopy(ctx, g, chunks, sources, pool, avoid)
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			r.log.WarnContext(ctx, "copy of a group failed", "group_id", g.ID, "pool", pool, "err", err)
			complete = false
			continue
		}
		ok, err := r.repo.AddReplica(ctx, g.ID, pool, fromTG(loc))
		if err != nil || !ok {
			r.dropFile(ctx, loc)
			if err == nil {
				// The purge removed the group meanwhile.
				return true
			}
			r.logError(ctx, "record of a copy failed", g.ID, err)
			complete = false
			continue
		}
		avoid = append(avoid, tgpool.Pair{BotID: loc.BotID, ChatID: loc.ChatID})
		counted = append(counted, repo.StoredFile{State: repo.FileOK, Pool: pool, Location: fromTG(loc)})
	}
	if !complete {
		return false
	}
	return r.removeBad(ctx, g.ID, counted, bad)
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

// makeCopy makes one new file of the group in the pool: by forwarding when tgpool can, by resending the bytes otherwise.
func (r *Replicator) makeCopy(ctx context.Context, g repo.Group, chunks []repo.GroupChunk, sources []source, pool string, avoid []tgpool.Pair) (tgpool.Location, error) {
	if loc, ok := r.forward(ctx, g, sources, pool, avoid); ok {
		return loc, nil
	}
	return r.resend(ctx, g, chunks, sources, pool, avoid)
}

// forward asks tgpool to forward one source into the pool. Each source chat is asked once. A forward that
// cannot be done, or whose result is not the file, is not an error: the caller resends.
func (r *Replicator) forward(ctx context.Context, g repo.Group, sources []source, pool string, avoid []tgpool.Pair) (tgpool.Location, bool) {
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
				r.dropFile(ctx, stored.Location)
				r.log.WarnContext(ctx, "forwarded copy has another size than the group", "group_id", g.ID, "size", stored.Size, "want", g.Size)
				return tgpool.Location{}, false
			}
			return stored.Location, true
		case errors.Is(err, tgpool.ErrCopyUnsupported), errors.Is(err, tgpool.ErrNotFound):
			continue
		default:
			if ctx.Err() == nil {
				r.log.WarnContext(ctx, "forward of a group failed", "group_id", g.ID, "pool", pool, "err", err)
			}
			return tgpool.Location{}, false
		}
	}
	return tgpool.Location{}, false
}

// resend streams a readable source to the pool, trying the next source when one is faulty. A failure that
// belongs to the target ends the attempt, because another source would meet the same failure.
func (r *Replicator) resend(ctx context.Context, g repo.Group, chunks []repo.GroupChunk, sources []source, pool string, avoid []tgpool.Pair) (tgpool.Location, error) {
	last := errors.New("no readable source")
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
		r.dropFile(ctx, stored.Location)
		r.markBad(ctx, g.ID, src, fault)
		return tgpool.Location{}, &sourceError{err: fault}
	}
	if stored.Size != g.Size {
		r.dropFile(ctx, stored.Location)
		return tgpool.Location{}, fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, g.Size)
	}
	return stored.Location, nil
}

// removeBad deletes the bad files of a group whose slots are all filled, through tgpool and then their rows.
// It reports true: the group needs no further repair.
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
		if err := r.tg.Delete(ctx, toTG(f.Location)); err != nil && !errors.Is(err, tgpool.ErrNotFound) {
			r.log.WarnContext(ctx, "delete bad stored file failed", "group_id", groupID, "file_id", f.ID, "err", err)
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

// dropFile deletes a file that no row refers to.
func (r *Replicator) dropFile(ctx context.Context, loc tgpool.Location) {
	if err := r.tg.Delete(context.WithoutCancel(ctx), loc); err != nil {
		r.log.WarnContext(ctx, "delete unreferenced stored file failed", "err", err)
	}
}

func (r *Replicator) logError(ctx context.Context, msg string, groupID int64, err error) {
	if ctx.Err() == nil {
		r.log.ErrorContext(ctx, msg, "group_id", groupID, "err", err)
	}
}
