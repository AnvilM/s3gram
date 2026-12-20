package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"project/blobstore/internal/clients/recovery"
	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// Purger physically deletes the stored files of deleted blobs once the last
// successful snapshot does not need them.
type Purger struct {
	repo  *repo.Repo
	tg    *tgpool.Client
	rec   *recovery.Client
	batch int
	log   *slog.Logger
}

// NewPurger creates a Purger that handles up to batch blobs per round.
func NewPurger(r *repo.Repo, tg *tgpool.Client, rec *recovery.Client, batch int, log *slog.Logger) *Purger {
	return &Purger{repo: r, tg: tg, rec: rec, batch: batch, log: log}
}

// Run purges every interval until ctx ends.
func (p *Purger) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.round(ctx)
		}
	}
}

// round runs one purge: the chunk rows of the blobs the snapshot gate releases,
// then every stored file whose group has no chunk left. A round that stops in
// the middle is finished by the next one, because the group query finds every
// group without chunks.
func (p *Purger) round(ctx context.Context) {
	started, err := p.rec.LastSuccessStart(ctx)
	if err != nil {
		// With no known successful snapshot nothing is deleted.
		if !errors.Is(err, recovery.ErrNoSnapshot) {
			p.log.WarnContext(ctx, "purge paused: last snapshot unknown", "err", err)
		}
		return
	}
	blobs, err := p.repo.PurgeChunks(ctx, started, p.batch)
	if err != nil {
		p.log.ErrorContext(ctx, "purge chunks failed", "err", err)
		return
	}
	groups, err := p.purgeGroups(ctx)
	if err != nil {
		p.log.ErrorContext(ctx, "purge stored files failed", "err", err)
	}
	if blobs > 0 || groups > 0 {
		p.log.InfoContext(ctx, "purge round done", "blobs", blobs, "groups", groups)
	}
}

// purgeGroups deletes the files of every group without chunks and then the rows.
func (p *Purger) purgeGroups(ctx context.Context) (int, error) {
	done := 0
	for ctx.Err() == nil {
		ids, err := p.repo.ChunklessGroups(ctx, p.batch)
		if err != nil {
			return done, err
		}
		if len(ids) == 0 {
			return done, nil
		}
		for _, id := range ids {
			if err := p.purgeGroup(ctx, id); err != nil {
				return done, err
			}
			done++
		}
	}
	return done, ctx.Err()
}

// purgeGroup deletes every file of the group through tgpool, best effort, then its rows.
func (p *Purger) purgeGroup(ctx context.Context, groupID int64) error {
	files, err := p.repo.GroupFiles(ctx, groupID)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := p.tg.Delete(ctx, toTG(f.Location)); err != nil && !errors.Is(err, tgpool.ErrNotFound) {
			p.log.WarnContext(ctx, "delete purged stored file failed", "group_id", groupID, "err", err)
		}
	}
	return p.repo.DeleteGroup(ctx, groupID)
}
