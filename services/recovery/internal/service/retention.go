package service

import (
	"context"
	"encoding/json"
	"fmt"

	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/manifest"
	"project/recovery/internal/repo"
)

// retain removes the snapshots beyond the configured count from Telegram. Its failures are
// logged and never fail a snapshot; a snapshot that could not be removed is tried again at the next round.
func (s *Service) retain(ctx context.Context) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	// INV RCV-7: Keep is at least 1, so the newest succeeded snapshot is never selected, and a failure here never fails a snapshot.
	expired, err := s.repo.Expired(bg, s.set.Keep)
	if err != nil {
		s.log.WarnContext(ctx, "list expired snapshots", "err", err)
		return
	}
	for _, snap := range expired {
		if err := s.remove(bg, snap); err != nil {
			s.log.WarnContext(ctx, "remove expired snapshot", "snapshot", snap.ID, "err", err)
			continue
		}
		if err := s.repo.MarkPurged(bg, snap.ID); err != nil {
			s.log.WarnContext(ctx, "record purged snapshot", "snapshot", snap.ID, "err", err)
			continue
		}
		s.log.InfoContext(ctx, "snapshot removed from Telegram", "snapshot", snap.ID)
	}
}

// remove unpins and deletes the manifest of every control target of a snapshot, then deletes all its parts.
// The manifests go first, so that a pinned manifest never refers to deleted parts. Unpin and delete are best
// effort in tgpool, so a target that died does not hold retention back; any other failure leaves the snapshot
// to the next round.
func (s *Service) remove(ctx context.Context, snap repo.Snapshot) error {
	var parts []manifest.PartRecord
	if err := json.Unmarshal(snap.Parts, &parts); err != nil {
		return fmt.Errorf("decode parts: %w", err)
	}
	var manifests []tgpool.Location
	if len(snap.ManifestLocations) > 0 {
		if err := json.Unmarshal(snap.ManifestLocations, &manifests); err != nil {
			return fmt.Errorf("decode manifest locations: %w", err)
		}
	}
	for _, loc := range manifests {
		if err := s.tg.Unpin(ctx, loc); err != nil {
			return fmt.Errorf("unpin manifest in chat %d: %w", loc.ChatID, err)
		}
		if err := s.tg.Delete(ctx, loc); err != nil {
			return fmt.Errorf("delete manifest in chat %d: %w", loc.ChatID, err)
		}
	}
	for _, p := range parts {
		if err := s.tg.Delete(ctx, p.Location); err != nil {
			return fmt.Errorf("delete part %d of %s in chat %d: %w", p.Index, p.Database, p.Location.ChatID, err)
		}
	}
	return nil
}
