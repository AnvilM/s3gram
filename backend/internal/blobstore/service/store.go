package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"s3gram/internal/blobstore/repo"
	"s3gram/internal/tgpool/driver"
	tgservice "s3gram/internal/tgpool/service"
)

// writeSlotWait is the least wait that Capacity reports while every write slot is taken.
const writeSlotWait = time.Second

// noTargetRetryAfter is the wait that a write asks for when the placement names nothing to upload through.
const noTargetRetryAfter = 30 * time.Second

// uploadTargets returns the upload bots and inbox chats of the placement.
func (s *Service) uploadTargets() (driver.Lists, error) {
	p := s.health.current()
	if len(p.set.uploadBots) == 0 || len(p.set.inboxChats) == 0 {
		return driver.Lists{}, &NoTargetError{RetryAfter: noTargetRetryAfter}
	}
	return driver.Lists{BotIDs: p.set.uploadBots, ChatIDs: p.set.inboxChats}, nil
}

// putFile uploads a stored file, waiting out the send limits.
func (s *Service) putFile(ctx context.Context, file []byte) (driver.Location, error) {
	var waited time.Duration
	for {
		loc, err := s.sendFile(ctx, file)
		var limit *tgservice.LimitError
		if !errors.As(err, &limit) {
			return loc, err
		}
		if err := s.waitLimit(ctx, &waited, limit); err != nil {
			return driver.Location{}, err
		}
	}
}

// waitLimit sleeps for the wait of a send limit plus up to a tenth of it, and adds the sleep to waited. When the
// total would exceed the longest allowed wait it does not sleep and returns a LimitError.
func (s *Service) waitLimit(ctx context.Context, waited *time.Duration, limit *tgservice.LimitError) error {
	d := limit.RetryAfter + rand.N(limit.RetryAfter/10+1)
	if *waited+d > s.maxLimitWait {
		return &LimitError{RetryAfter: limit.RetryAfter}
	}
	*waited += d
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for a send limit: %w", ctx.Err())
	case <-t.C:
		return nil
	}
}

// Capacity returns the wait until a new write can be sent, 0 when it can be sent now. It reserves
// nothing.
func (s *Service) Capacity(ctx context.Context) (time.Duration, error) {
	wait, err := s.capacity(ctx)
	return wait, s.callError(ctx, "capacity", err)
}

func (s *Service) capacity(ctx context.Context) (time.Duration, error) {
	to, err := s.uploadTargets()
	if err != nil {
		return 0, err
	}
	wait, err := s.tg.Capacity(to)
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
	var none *tgservice.NoTargetError
	if errors.As(err, &none) {
		return &NoTargetError{RetryAfter: none.RetryAfter}
	}
	return err
}

// sendFile uploads a stored file to tgpool once. It is the only copy a write makes; every further copy comes
// from the replicator.
func (s *Service) sendFile(ctx context.Context, file []byte) (driver.Location, error) {
	to, err := s.uploadTargets()
	if err != nil {
		return driver.Location{}, err
	}
	// INV BLB-2: only sealed chunk files are handed to tgpool; plaintext never leaves the process.
	// INV BLB-13: only the first copy is stored inside a write.
	stored, err := s.tg.Put(ctx, bytes.NewReader(file), int64(len(file)), to)
	if err != nil {
		return driver.Location{}, uploadError(err)
	}
	if stored.Size != int64(len(file)) {
		s.dropFile(ctx, stored.Location, int64(len(file)))
		return driver.Location{}, fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, len(file))
	}
	return stored.Location, nil
}

// dropFile deletes a file that no row refers to.
func (s *Service) dropFile(ctx context.Context, loc driver.Location, size int64) {
	dropFile(ctx, s.tg, s.repo, s.log, loc, size)
}

// newGroup builds the group of a stored file that sendFile uploaded.
func (s *Service) newGroup(size int64, loc driver.Location, chunks []repo.NewChunk) repo.NewGroup {
	return repo.NewGroup{Size: size, Files: []repo.Location{fromTG(loc)}, Chunks: chunks}
}

// fromTG converts the location tgpool gave into the row of the catalog.
func fromTG(l driver.Location) repo.Location {
	return repo.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}

// toTG converts a location of the catalog into the one tgpool expects.
func toTG(l repo.Location) driver.Location {
	return driver.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}
