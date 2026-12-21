package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
)

// writeSlotWait is the least wait that Capacity reports while every write slot is taken.
const writeSlotWait = time.Second

// noTargetRetryAfter is the wait that a write asks for when its namespace names nothing to upload through.
const noTargetRetryAfter = 30 * time.Second

// uploadTargets returns the upload bots and inbox chats of the namespace of the bucket.
func (s *Service) uploadTargets(bucket string) (tgpool.Lists, error) {
	p, ok := s.health.current()
	if !ok {
		return tgpool.Lists{}, errPlacementUnknown()
	}
	n := p.namespaceOf(bucket)
	if len(n.uploadBots) == 0 || len(n.inboxChats) == 0 {
		return tgpool.Lists{}, httpx.NoTarget(noTargetRetryAfter)
	}
	return tgpool.Lists{BotIDs: n.uploadBots, ChatIDs: n.inboxChats}, nil
}

// putFile uploads a stored file, waiting out the send limits.
func (s *Service) putFile(ctx context.Context, bucket string, file []byte) (tgpool.Location, error) {
	var waited time.Duration
	for {
		loc, err := s.sendFile(ctx, bucket, file)
		var limit *tgpool.LimitError
		if !errors.As(err, &limit) {
			return loc, err
		}
		if err := s.waitLimit(ctx, &waited, limit); err != nil {
			return tgpool.Location{}, err
		}
	}
}

// waitLimit sleeps for the wait of a send limit plus up to a tenth of it, and adds the sleep to waited. When the
// total would exceed the longest allowed wait it does not sleep and returns 503 rate_limited.
func (s *Service) waitLimit(ctx context.Context, waited *time.Duration, limit *tgpool.LimitError) error {
	d := limit.RetryAfter + rand.N(limit.RetryAfter/10+1)
	if *waited+d > s.maxLimitWait {
		return httpx.RateLimited(http.StatusServiceUnavailable, limit.RetryAfter)
	}
	*waited += d
	started := time.Now()
	defer func() { s.traffic.event(eventLimitWait, time.Since(started)) }()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for a send limit: %w", ctx.Err())
	case <-t.C:
		return nil
	}
}

// Capacity returns the wait until a new write of the bucket can be sent, 0 when it can be sent now. It reserves
// nothing.
func (s *Service) Capacity(ctx context.Context, bucket string) (time.Duration, error) {
	to, err := s.uploadTargets(bucket)
	if err != nil {
		return 0, err
	}
	wait, err := s.tg.Capacity(ctx, to)
	if err != nil {
		return 0, uploadError(err)
	}
	if len(s.writes) == cap(s.writes) {
		wait = max(wait, writeSlotWait)
	}
	return wait, nil
}

// uploadError passes the lack of a usable upload target on to the caller.
func uploadError(err error) error {
	var none *tgpool.NoTargetError
	if errors.As(err, &none) {
		return httpx.NoTarget(none.RetryAfter)
	}
	return err
}

// sendFile uploads a stored file to tgpool once. It is the only copy a write makes; every further copy comes
// from the replicator.
func (s *Service) sendFile(ctx context.Context, bucket string, file []byte) (tgpool.Location, error) {
	to, err := s.uploadTargets(bucket)
	if err != nil {
		return tgpool.Location{}, err
	}
	// INV BLB-2: only sealed chunk files are handed to tgpool; plaintext never leaves the process.
	// INV BLB-13: only the first copy is stored inside a write.
	stored, err := s.tg.Put(ctx, to, bytes.NewReader(file))
	if err != nil {
		return tgpool.Location{}, uploadError(err)
	}
	if stored.Size != int64(len(file)) {
		s.dropFile(ctx, stored.Location, int64(len(file)))
		return tgpool.Location{}, fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, len(file))
	}
	return stored.Location, nil
}

// dropFile deletes a file that no row refers to.
func (s *Service) dropFile(ctx context.Context, loc tgpool.Location, size int64) {
	dropFile(ctx, s.tg, s.repo, s.log, loc, size)
}

// newGroup builds the group of a stored file that sendFile uploaded.
func (s *Service) newGroup(bucket string, size int64, loc tgpool.Location, chunks []repo.NewChunk) repo.NewGroup {
	return repo.NewGroup{Bucket: bucket, Size: size, Files: []repo.Location{fromTG(loc)}, Chunks: chunks}
}

// fromTG converts the location tgpool gave into the row of the catalog.
func fromTG(l tgpool.Location) repo.Location {
	return repo.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}

// toTG converts a location of the catalog into the one tgpool expects.
func toTG(l repo.Location) tgpool.Location {
	return tgpool.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}
