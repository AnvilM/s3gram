package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/wake"
	"project/blobstore/internal/repo"
)

// Purger physically deletes the stored files of deleted blobs.
type Purger struct {
	repo    *repo.Repo
	tg      *tgpool.Client
	traffic Traffic
	batch   int
	log     *slog.Logger
	wake    *wake.Signal
}

// NewPurger creates a Purger that handles up to batch blobs per round.
func NewPurger(r *repo.Repo, tg *tgpool.Client, batch int, signal *wake.Signal, traffic Traffic, log *slog.Logger) *Purger {
	return &Purger{repo: r, tg: tg, traffic: traffic, batch: batch, wake: signal, log: log}
}

// Run purges until ctx ends: when there is work and when a postponed group is due.
func (p *Purger) Run(ctx context.Context) { p.wake.Run(ctx, p.round) }

// round runs one purge: the chunk rows of the deleted blobs, then every stored
// file whose group has no chunk left. A round that stops in the middle is
// finished by the next one, because the group query finds every group without
// chunks.
func (p *Purger) round(ctx context.Context) (time.Duration, error) {
	blobs, err := p.repo.PurgeChunks(ctx, p.batch)
	if err != nil {
		return 0, fmt.Errorf("purge chunks: %w", err)
	}
	groups, err := p.purgeGroups(ctx)
	if blobs > 0 || groups > 0 {
		p.log.InfoContext(ctx, "purge round done", "blobs", blobs, "groups", groups)
	}
	if err != nil {
		return 0, fmt.Errorf("purge stored files: %w", err)
	}
	if blobs >= p.batch {
		return 0, nil
	}
	wait, ok, err := p.repo.NextPurge(ctx)
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return wake.Idle, nil
	}
	return max(wait, time.Second), nil
}

// purgeGroups purges every due group without chunks. A group whose purge fails is postponed with a backoff and
// the round goes on; the query returns only due groups, so a failure neither stops nor spins the round.
func (p *Purger) purgeGroups(ctx context.Context) (int, error) {
	done := 0
	for ctx.Err() == nil {
		groups, err := p.repo.ChunklessGroups(ctx, p.batch)
		if err != nil {
			return done, err
		}
		if len(groups) == 0 {
			return done, nil
		}
		for _, g := range groups {
			started := time.Now()
			files, err := p.purgeGroup(ctx, g.ID)
			// The bytes are those of the stored files that were removed.
			var removed int64
			if err == nil {
				removed = g.Size * int64(files)
			}
			p.traffic.operation(ctx, opPurge, started, removed, err)
			if err != nil {
				if ctx.Err() != nil {
					return done, ctx.Err()
				}
				p.log.WarnContext(ctx, "purge of a stored file group failed, postponed", "group_id", g.ID, "attempts", g.Attempts+1, "err", err)
				if err := p.repo.PostponePurge(ctx, g.ID, g.Attempts+1, purgeBackoff(g.Attempts)); err != nil {
					return done, err
				}
				continue
			}
			done++
		}
	}
	return done, ctx.Err()
}

// purgeGroup asks tgpool to delete every file of the group and removes the rows only after tgpool accepted
// every deletion. It returns the number of files of the group.
func (p *Purger) purgeGroup(ctx context.Context, groupID int64) (int, error) {
	files, err := p.repo.GroupFiles(ctx, groupID)
	if err != nil {
		return 0, err
	}
	for _, f := range files {
		// INV BLB-17: stored file rows are removed only after tgpool accepted the deletion.
		if err := p.tg.Delete(ctx, toTG(f.Location)); err != nil {
			return 0, fmt.Errorf("delete stored file %d: %w", f.ID, err)
		}
	}
	return len(files), p.repo.DeleteGroup(ctx, groupID)
}

// purgeBackoff is the wait after the given number of failed purges: 5s, doubling up to 1h.
func purgeBackoff(failures int) time.Duration {
	wait := 5 * time.Second
	for i := 0; i < failures && wait < time.Hour; i++ {
		wait *= 2
	}
	return min(wait, time.Hour)
}
