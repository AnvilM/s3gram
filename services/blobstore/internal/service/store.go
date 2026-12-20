package service

import (
	"bytes"
	"context"
	"fmt"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// putFile uploads a stored file to tgpool once, for the first copy pool. It is the only copy a write makes;
// every further copy comes from the replicator.
func (s *Service) putFile(ctx context.Context, file []byte) (tgpool.Location, error) {
	// INV BLB-2: only sealed chunk files are handed to tgpool; plaintext never leaves the process.
	// INV BLB-13: only the first copy is stored inside a write.
	stored, err := s.tg.Put(ctx, bytes.NewReader(file), tgpool.PutOptions{Purpose: tgpool.PurposeIngest, Pool: s.pools[0]})
	if err != nil {
		return tgpool.Location{}, err
	}
	if stored.Size != int64(len(file)) {
		s.dropFile(ctx, stored.Location)
		return tgpool.Location{}, fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, len(file))
	}
	return stored.Location, nil
}

// dropFile deletes a file that no row refers to, so that nothing else would find it.
func (s *Service) dropFile(ctx context.Context, loc tgpool.Location) {
	if err := s.tg.Delete(context.WithoutCancel(ctx), loc); err != nil {
		s.log.WarnContext(ctx, "delete unreferenced stored file failed", "err", err)
	}
}

// newGroup builds the group of a stored file that putFile uploaded. When the copy slots are more than one,
// the group is due for the replicator at once.
func (s *Service) newGroup(size int64, loc tgpool.Location, chunks []repo.NewChunk) repo.NewGroup {
	return repo.NewGroup{
		Size:      size,
		Files:     []repo.NewFile{{Location: fromTG(loc), Pool: s.pools[0]}},
		Chunks:    chunks,
		RepairNow: len(s.pools) > 1,
	}
}

// fromTG converts the location tgpool gave into the row of the catalog.
func fromTG(l tgpool.Location) repo.Location {
	return repo.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}

// toTG converts a location of the catalog into the one tgpool expects.
func toTG(l repo.Location) tgpool.Location {
	return tgpool.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}
