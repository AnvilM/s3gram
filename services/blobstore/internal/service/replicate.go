package service

import (
	"context"
	"errors"
	"log/slog"
	"slices"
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

// Replicator forwards the files of every due group into the chats that require a counted copy: one storage chat,
// and every forward chat whose sources the group belongs to. It is the only code that adds a copy after the first:
// new writes, the loss of a bot or chat, read findings and new chats all end here. No bytes pass through it.
type Replicator struct {
	repo        *repo.Repo
	tg          *tgpool.Client
	health      *PoolHealth
	wake        *wake.Signal
	concurrency int
	log         *slog.Logger
}

// NewReplicator creates a Replicator that repairs up to concurrency groups at the same time.
func NewReplicator(r *repo.Repo, tg *tgpool.Client, health *PoolHealth, signal *wake.Signal, concurrency int, log *slog.Logger) *Replicator {
	return &Replicator{repo: r, tg: tg, health: health, wake: signal, concurrency: concurrency, log: log}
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

// repairGroup repairs one claimed group and ends its claim. A group that misses nothing, or that nothing can be
// done for until the pool changes, is no longer due; the latter is parked until the next read of the pool health.
// When the pool health was read during the repair, such a group is due at once instead, because the repair judged
// by the older answer. A passing failure makes the group due again after a delay, and a send limit after its wait.
// The replicator never waits for a limit. A repair that is cut short by the end of the process leaves the claim to
// expire.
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

// groupRepair is the progress of the repair of one group.
type groupRepair struct {
	group repo.Group
	// files are the stored files of the group, with the findings and the copies of this repair.
	files []repo.StoredFile
	// limited is the shortest wait of a send limit that stopped a copy.
	limited time.Duration
	// failed reports a passing failure, after which the group is tried again.
	failed bool
	// lost reports that no file of the group can be a source.
	lost bool
	// gone reports that no chunk refers to the group any more.
	gone bool
}

// repair forwards the group into the chats that miss a counted file of it. It returns the wait before the group is
// tried again: the shortest wait of a send limit that stopped a copy, or repairRetryDelay after a passing failure.
// It returns 0 when the group is not to be tried on a timer: it misses nothing, or what it misses has no usable
// source or target, which only a change of the pool can cure.
func (r *Replicator) repair(ctx context.Context, g repo.Group) time.Duration {
	// INV BLB-18: without the topology nothing is judged complete and no bad file is deleted.
	top, ok := r.health.Topology()
	if !ok {
		return repairRetryDelay
	}
	used, err := r.repo.GroupHasChunks(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the chunks of a group failed", g.ID, err)
		return repairRetryDelay
	}
	if !used {
		// Nothing refers to the group any more; the purge removes it.
		return 0
	}
	files, err := r.repo.GroupFiles(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the files of a group failed", g.ID, err)
		return repairRetryDelay
	}
	gr := &groupRepair{group: g, files: files}

	// Restore comes first, so that the forward chats see the storage chat that the group then belongs to.
	if len(top.storage) > 0 && !r.hasCounted(gr.files, top.storage...) {
		r.copyInto(ctx, gr, top.storage, nil)
	}
	for _, f := range top.forwards() {
		if belongs(gr.files, f.sourceIDs) && !r.hasCounted(gr.files, f.id) {
			r.copyInto(ctx, gr, []int64{f.id}, f.sourceIDs)
		}
	}

	switch {
	case ctx.Err() != nil:
		return repairRetryDelay
	case gr.gone:
		return 0
	case gr.limited > 0:
		return gr.limited
	case gr.failed:
		return repairRetryDelay
	case r.misses(top, gr.files):
		return 0
	}
	if r.removeBad(ctx, g.ID, gr.files) {
		return 0
	}
	return repairRetryDelay
}

// hasCounted reports whether one of the chats holds a counted file of the group.
func (r *Replicator) hasCounted(files []repo.StoredFile, chats ...int64) bool {
	// INV BLB-14: only an ok file that counts is a copy.
	return slices.ContainsFunc(files, func(f repo.StoredFile) bool {
		return f.State == repo.FileOK && r.health.Counts(f.Location) && slices.Contains(chats, f.Location.ChatID)
	})
}

// belongs reports whether the group has a stored file, in any state, in one of the chats.
func belongs(files []repo.StoredFile, chats []int64) bool {
	return slices.ContainsFunc(files, func(f repo.StoredFile) bool { return slices.Contains(chats, f.Location.ChatID) })
}

// misses reports whether the group misses a requirement of the topology.
func (r *Replicator) misses(top topology, files []repo.StoredFile) bool {
	if len(top.storage) > 0 && !r.hasCounted(files, top.storage...) {
		return true
	}
	return slices.ContainsFunc(top.forwards(), func(f forwardChat) bool {
		return belongs(files, f.sourceIDs) && !r.hasCounted(files, f.id)
	})
}

// sources lists the ok files a copy can be forwarded from, best first: counted files in a source of the target,
// other counted files, readable files that are being drained, then adoptable files.
func (r *Replicator) sources(files []repo.StoredFile, targetSources []int64) []repo.StoredFile {
	var near, counted, draining, adoptable []repo.StoredFile
	for _, f := range files {
		if f.State != repo.FileOK {
			continue
		}
		switch {
		case r.health.Counts(f.Location) && slices.Contains(targetSources, f.Location.ChatID):
			near = append(near, f)
		case r.health.Counts(f.Location):
			counted = append(counted, f)
		case r.health.Readable(f.Location):
			draining = append(draining, f)
		case r.health.Adoptable(f.Location):
			adoptable = append(adoptable, f)
		}
	}
	return slices.Concat(near, counted, draining, adoptable)
}

// copyInto forwards the group into one of the target chats, whose sources are targetSources, and records the
// outcome in gr. Each source chat is asked once.
func (r *Replicator) copyInto(ctx context.Context, gr *groupRepair, targets, targetSources []int64) {
	if gr.lost || gr.gone || ctx.Err() != nil {
		return
	}
	g := gr.group
	sources := r.sources(gr.files, targetSources)
	if len(sources) == 0 {
		r.log.ErrorContext(ctx, "data loss: no readable or adoptable file in the group", "group_id", g.ID)
		gr.lost = true
		return
	}
	tried := make(map[int64]bool)
	for _, src := range sources {
		chat := src.Location.ChatID
		if tried[chat] {
			continue
		}
		tried[chat] = true
		// INV BLB-9: a copy is made by forwarding only; tgpool checks its file unique id, the size is checked here.
		stored, err := r.tg.Copy(ctx, tgpool.CopyRequest{Source: toTG(src.Location), Size: g.Size, TargetChatIDs: targets})
		var limit *tgpool.LimitError
		switch {
		case err == nil:
			r.record(ctx, gr, stored)
		case ctx.Err() != nil:
		case errors.Is(err, tgpool.ErrCannotForward):
			continue
		case errors.Is(err, tgpool.ErrNotFound):
			r.markBad(ctx, g.ID, src, err)
			for i := range gr.files {
				if gr.files[i].ID == src.ID {
					gr.files[i].State = repo.FileBad
				}
			}
			// The finding changes what the group misses, so the group is judged again later.
			gr.failed = true
			continue
		case errors.As(err, &limit):
			if gr.limited == 0 || limit.RetryAfter < gr.limited {
				gr.limited = limit.RetryAfter
			}
		case errors.Is(err, tgpool.ErrNoTarget):
			r.log.WarnContext(ctx, "no target for a copy until the pool changes", "group_id", g.ID, "target_chat_ids", targets)
		default:
			r.log.WarnContext(ctx, "forward of a group failed", "group_id", g.ID, "target_chat_ids", targets, "err", err)
			gr.failed = true
		}
		return
	}
	r.log.WarnContext(ctx, "no source can be forwarded until the pool changes", "group_id", g.ID, "target_chat_ids", targets)
}

// record adds a forwarded file to the group, or drops it when it cannot be a copy.
func (r *Replicator) record(ctx context.Context, gr *groupRepair, stored tgpool.Stored) {
	g := gr.group
	if stored.Size != g.Size {
		r.dropFile(ctx, stored.Location, g.Size)
		r.log.WarnContext(ctx, "forwarded copy has another size than the group", "group_id", g.ID, "size", stored.Size, "want", g.Size)
		gr.failed = true
		return
	}
	ok, err := r.repo.AddReplica(ctx, g.ID, fromTG(stored.Location))
	if err != nil || !ok {
		r.dropFile(ctx, stored.Location, g.Size)
		if err != nil {
			r.logError(ctx, "record of a copy failed", g.ID, err)
			gr.failed = true
		} else {
			// The purge removed the group meanwhile.
			gr.gone = true
		}
		return
	}
	gr.files = append(gr.files, repo.StoredFile{State: repo.FileOK, Location: fromTG(stored.Location)})
}

// removeBad deletes the bad files of a group that misses nothing, through tgpool and then their rows. It reports
// true when every bad file is gone. A file whose deletion tgpool did not accept keeps its row.
func (r *Replicator) removeBad(ctx context.Context, groupID int64, files []repo.StoredFile) bool {
	for _, f := range files {
		// INV BLB-14: repair never deletes a counted file; an ok file is never deleted here.
		if f.State == repo.FileOK {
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

// markBad records that the message of a source file is gone.
func (r *Replicator) markBad(ctx context.Context, groupID int64, f repo.StoredFile, cause error) {
	r.log.ErrorContext(ctx, "stored file is bad", "group_id", groupID, "file_id", f.ID, "err", cause)
	if err := r.repo.MarkFileBad(context.WithoutCancel(ctx), f.ID); err != nil {
		r.logError(ctx, "mark stored file bad failed", groupID, err)
	}
}

// dropFile deletes a file that no row refers to.
func (r *Replicator) dropFile(ctx context.Context, loc tgpool.Location, size int64) {
	dropFile(ctx, r.tg, r.repo, r.log, loc, size)
}

func (r *Replicator) logError(ctx context.Context, msg string, groupID int64, err error) {
	if ctx.Err() == nil {
		r.log.ErrorContext(ctx, msg, "group_id", groupID, "err", err)
	}
}
