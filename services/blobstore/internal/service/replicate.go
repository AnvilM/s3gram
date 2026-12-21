package service

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/httpx"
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

// errGroupGone ends a copy of a group that was purged while it was forwarded.
var errGroupGone = httpx.NotFound("file group not found")

// Replicator forwards the files of every due group into every storage chat of the namespace of its bucket that has
// no readable file of it. It is the only code that adds a copy after the first: new writes, the loss of a bot or
// chat, read findings and namespace changes all end here. No bytes pass through it.
type Replicator struct {
	repo        *repo.Repo
	tg          *tgpool.Client
	health      *PoolHealth
	wake        *wake.Signal
	traffic     Traffic
	concurrency int
	log         *slog.Logger
}

// NewReplicator creates a Replicator that repairs up to concurrency groups at the same time.
func NewReplicator(r *repo.Repo, tg *tgpool.Client, health *PoolHealth, signal *wake.Signal, traffic Traffic, concurrency int, log *slog.Logger) *Replicator {
	return &Replicator{repo: r, tg: tg, health: health, wake: signal, traffic: traffic, concurrency: concurrency, log: log}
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
	// noFile reports that the group has no ok file at all.
	noFile bool
	// gone reports that no live blob refers to the group any more.
	gone bool
}

// repair forwards the group into the storage chats of its namespace that have no readable file of it. It returns
// the wait before the group is tried again: the shortest wait of a send limit that stopped a copy, or
// repairRetryDelay after a passing failure. It returns 0 when the group is not to be tried on a timer: it misses
// nothing, or what it misses has no copy bot, source or target, which only a change of the pool or the namespace
// can cure.
func (r *Replicator) repair(ctx context.Context, g repo.Group) time.Duration {
	// INV BLB-23: nothing is judged, copied or deleted before the pool health was read.
	p, ok := r.health.current()
	if !ok {
		return repairRetryDelay
	}
	live, err := r.repo.GroupLive(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the chunks of a group failed", g.ID, err)
		return repairRetryDelay
	}
	if !live {
		// Nothing refers to the group any more; the purge removes it.
		return 0
	}
	files, err := r.repo.GroupFiles(ctx, g.ID)
	if err != nil {
		r.logError(ctx, "read the files of a group failed", g.ID, err)
		return repairRetryDelay
	}
	gr := &groupRepair{group: g, files: files}
	n := p.namespaceOf(g.Bucket)

	// A copy that is made counts for the following chats and can be their source.
	for _, target := range n.storageChats {
		if !hasCopy(p, n, gr.files, target) {
			r.copyInto(ctx, p, n, gr, target)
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
	case slices.ContainsFunc(n.storageChats, func(chat int64) bool { return !hasCopy(p, n, gr.files, chat) }):
		return 0
	}
	if r.removeBad(ctx, g.ID, gr.files) {
		return 0
	}
	return repairRetryDelay
}

// hasCopy reports whether the chat holds a readable file of the group.
func hasCopy(p *placement, n *namespace, files []repo.StoredFile, chatID int64) bool {
	// INV BLB-20: only a readable file in a chat of the namespace counts as a copy.
	return slices.ContainsFunc(files, func(f repo.StoredFile) bool {
		return f.State == repo.FileOK && f.Location.ChatID == chatID && p.readable(n, f.Location)
	})
}

// sources lists the files a copy can be forwarded from, best first: the ok files in chats of the namespace that
// are not dead, those with a readable bot before those without, each in source order. A file whose bot cannot be
// used is still a source, because another bot can forward it.
func sources(p *placement, n *namespace, files []repo.StoredFile) []repo.StoredFile {
	var out []repo.StoredFile
	for _, f := range files {
		if f.State == repo.FileOK && n.has(f.Location.ChatID) && p.chatReadable(f.Location.ChatID) {
			out = append(out, f)
		}
	}
	unreadableBot := func(f repo.StoredFile) int {
		if p.botReadable(f.Location.BotID) {
			return 0
		}
		return 1
	}
	slices.SortFunc(out, func(a, b repo.StoredFile) int {
		return cmp.Or(cmp.Compare(unreadableBot(a), unreadableBot(b)),
			n.compareSources(a.Location.ChatID, a.ID, b.Location.ChatID, b.ID))
	})
	return out
}

// copyInto forwards the group into the target chat with a copy bot of the namespace and records the outcome in
// gr. Each source chat is asked once.
func (r *Replicator) copyInto(ctx context.Context, p *placement, n *namespace, gr *groupRepair, target int64) {
	if gr.noFile || gr.gone || ctx.Err() != nil || len(n.copyBots) == 0 {
		return
	}
	g := gr.group
	if !slices.ContainsFunc(gr.files, func(f repo.StoredFile) bool { return f.State == repo.FileOK }) {
		r.log.ErrorContext(ctx, "data loss: no ok file in the group", "group_id", g.ID)
		r.traffic.event(eventDataLoss, 0)
		gr.noFile = true
		return
	}
	tried := make(map[int64]bool)
	for _, src := range sources(p, n, gr.files) {
		chat := src.Location.ChatID
		if tried[chat] {
			continue
		}
		tried[chat] = true
		// INV BLB-9: a copy is made by forwarding only; tgpool checks its file unique id, the size is checked here.
		// INV BLB-24: the target is a storage chat; nothing is forwarded into an inbox chat.
		started := time.Now()
		stored, err := r.tg.Copy(ctx, tgpool.CopyRequest{
			Source: toTG(src.Location), Size: g.Size, BotIDs: n.copyBots, TargetChatIDs: []int64{target},
		})
		if err != nil {
			r.traffic.operation(ctx, opReplicate, started, 0, err)
		}
		var limit *tgpool.LimitError
		switch {
		case err == nil:
			var copied int64
			err = r.record(ctx, gr, stored)
			if err == nil {
				copied = g.Size
			}
			r.traffic.operation(ctx, opReplicate, started, copied, err)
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
			r.log.WarnContext(ctx, "no target for a copy until the pool changes", "group_id", g.ID, "target_chat_id", target)
		default:
			r.log.WarnContext(ctx, "forward of a group failed", "group_id", g.ID, "target_chat_id", target, "err", err)
			gr.failed = true
		}
		return
	}
	r.log.WarnContext(ctx, "no source for a copy until the pool or the namespace changes", "group_id", g.ID, "target_chat_id", target)
}

// record adds a forwarded file to the group, or drops it when it cannot be a copy. The error says why the group
// did not get the copy.
func (r *Replicator) record(ctx context.Context, gr *groupRepair, stored tgpool.Stored) error {
	g := gr.group
	if stored.Size != g.Size {
		r.dropFile(ctx, stored.Location, g.Size)
		r.log.WarnContext(ctx, "forwarded copy has another size than the group", "group_id", g.ID, "size", stored.Size, "want", g.Size)
		gr.failed = true
		return tgpool.ErrLength
	}
	added, err := r.repo.AddReplica(ctx, g.ID, fromTG(stored.Location))
	if err != nil {
		r.dropFile(ctx, stored.Location, g.Size)
		r.logError(ctx, "record of a copy failed", g.ID, err)
		gr.failed = true
		return err
	}
	if !added.OK {
		// The purge removed the group meanwhile.
		r.dropFile(ctx, stored.Location, g.Size)
		gr.gone = true
		return errGroupGone
	}
	if added.First {
		r.traffic.event(eventReplicationLag, added.Lag)
	}
	gr.files = append(gr.files, repo.StoredFile{ID: added.FileID, State: repo.FileOK, Location: fromTG(stored.Location)})
	return nil
}

// removeBad deletes the bad files of a group that misses nothing, through tgpool and then their rows. It reports
// true when every bad file is gone. A file whose deletion tgpool did not accept keeps its row.
func (r *Replicator) removeBad(ctx context.Context, groupID int64, files []repo.StoredFile) bool {
	for _, f := range files {
		// INV BLB-20: repair never deletes an ok file.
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
		return
	}
	r.traffic.event(eventCopyMarkedBad, 0)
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
