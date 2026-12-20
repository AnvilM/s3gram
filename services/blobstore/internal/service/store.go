package service

import (
	"bytes"
	"context"
	"fmt"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/repo"
)

// putFile uploads a stored file to tgpool and then uploads it again until the
// group has Replicas files, each time asking tgpool to avoid the (bot, chat)
// pairs that already hold a copy. The first upload must succeed; a failed
// extra upload is logged and left for the scrub to repair. The locations are
// returned in upload order.
func (s *Service) putFile(ctx context.Context, file []byte) ([]tgpool.Location, error) {
	var (
		locs []tgpool.Location
		used []tgpool.Pair
	)
	// INV BLB-2: only sealed chunk files are handed to tgpool; plaintext never leaves the process.
	for len(locs) < s.replicas {
		// INV BLB-9: every replica is uploaded from the same bytes as the first file.
		stored, err := s.tg.Put(ctx, bytes.NewReader(file), used)
		if err == nil && stored.Size != int64(len(file)) {
			s.dropFile(ctx, stored.Location)
			err = fmt.Errorf("tgpool stored %d bytes, sent %d", stored.Size, len(file))
		}
		if err != nil {
			if len(locs) == 0 {
				return nil, err
			}
			s.log.WarnContext(ctx, "upload of an extra replica failed", "replica", len(locs)+1, "replicas", s.replicas, "err", err)
			break
		}
		locs = append(locs, stored.Location)
		used = append(used, tgpool.Pair{BotID: stored.Location.BotID, ChatID: stored.Location.ChatID})
	}
	return locs, nil
}

// dropFile deletes a file that no row refers to, so that nothing else would find it.
func (s *Service) dropFile(ctx context.Context, loc tgpool.Location) {
	if err := s.tg.Delete(context.WithoutCancel(ctx), loc); err != nil {
		s.log.WarnContext(ctx, "delete unreferenced stored file failed", "err", err)
	}
}

// dropFiles deletes every file of a group that was never recorded.
func (s *Service) dropFiles(ctx context.Context, locs []tgpool.Location) {
	for _, l := range locs {
		s.dropFile(ctx, l)
	}
}

// fromTG converts the locations tgpool gave into the rows of the catalog.
func fromTG(locs []tgpool.Location) []repo.Location {
	out := make([]repo.Location, len(locs))
	for i, l := range locs {
		out[i] = repo.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
	}
	return out
}

// toTG converts a location of the catalog into the one tgpool expects.
func toTG(l repo.Location) tgpool.Location {
	return tgpool.Location{BotID: l.BotID, ChatID: l.ChatID, MessageID: l.MessageID, FileID: l.FileID, FileUniqueID: l.FileUniqueID}
}
