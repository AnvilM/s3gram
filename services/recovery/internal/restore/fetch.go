package restore

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/manifest"
	"project/recovery/internal/sealed"
)

const (
	// attempts is the number of tries of one download; a restore is run when everything else is lost.
	attempts     = 3
	attemptPause = 2 * time.Second
)

// candidate is a snapshot that a control target holds: its opened manifest and the place of the manifest.
type candidate struct {
	m        manifest.Manifest
	location tgpool.Location
}

// fetchCandidates reads the pinned manifest of every control target, opens each with the snapshot key and
// discards the ones that cannot be read or do not open. The rest are sorted by start time, newest first, and by
// chat id among equal start times. It fails when no candidate is left.
func (r *restorer) fetchCandidates(ctx context.Context) ([]candidate, error) {
	limit := sealed.StoredSize(manifest.MaxPartPlaintext)
	var (
		pinned   []tgpool.Pinned
		failures []tgpool.PinnedFailure
	)
	err := retry(ctx, r.log, "list the pinned manifests", func() error {
		var err error
		pinned, failures, err = r.tg.Pinned(ctx)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the pinned manifests: %w", err)
	}
	for _, f := range failures {
		r.log.WarnContext(ctx, "control target could not be looked up", "chat_id", f.ChatID, "bot_id", f.BotID, "reason", f.Reason)
	}

	var out []candidate
	for _, p := range pinned {
		c, err := r.openCandidate(ctx, p, limit)
		if err != nil {
			r.log.WarnContext(ctx, "pinned manifest discarded", "chat_id", p.ChatID, "err", err)
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no control target holds a manifest that opens (%d pinned, %d targets failed)", len(pinned), len(failures))
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		return cmp.Or(b.m.StartedAt.Compare(a.m.StartedAt), cmp.Compare(a.location.ChatID, b.location.ChatID))
	})
	return out, nil
}

// openCandidate downloads and opens the manifest pinned in one control target.
func (r *restorer) openCandidate(ctx context.Context, p tgpool.Pinned, limit int64) (candidate, error) {
	if p.Size > limit {
		return candidate{}, fmt.Errorf("%w: the pinned file is larger than a manifest", sealed.ErrCorrupt)
	}
	var stored []byte
	err := retry(ctx, r.log, fmt.Sprintf("read the pinned manifest of chat %d", p.ChatID), func() error {
		var err error
		stored, err = r.download(ctx, p.Location, limit, -1)
		return err
	})
	if err != nil {
		return candidate{}, fmt.Errorf("read the pinned manifest: %w", err)
	}
	m, err := manifest.Open(r.key, stored)
	if err != nil {
		return candidate{}, err
	}
	return candidate{m: m, location: p.Location}, nil
}

// fetchPart reads one part of a dump and verifies its size and its SHA-256 against the manifest.
func (r *restorer) fetchPart(ctx context.Context, db string, p manifest.Part) ([]byte, error) {
	var stored []byte
	err := retry(ctx, r.log, fmt.Sprintf("read part %d of %s", p.Index, db), func() error {
		var err error
		stored, err = r.download(ctx, p.Location, p.StoredSize, p.StoredSize)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(stored)
		if hex.EncodeToString(sum[:]) != p.SHA256 {
			return fmt.Errorf("%w: hash of the stored part differs from the manifest", sealed.ErrCorrupt)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("part %d of %s: %w", p.Index, db, err)
	}
	return stored, nil
}

// download reads a stored file of at most limit bytes into memory. A file of another size than want
// (when want is not negative) is corrupt.
func (r *restorer) download(ctx context.Context, loc tgpool.Location, limit, want int64) ([]byte, error) {
	body, err := r.tg.Read(ctx, loc)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read stored file: %w", err)
	}
	if int64(len(data)) > limit || (want >= 0 && int64(len(data)) != want) {
		return nil, fmt.Errorf("%w: stored file has an unexpected size", sealed.ErrCorrupt)
	}
	return data, nil
}

// retry runs fn up to attempts times. A file that tgpool does not have is not tried again.
func retry(ctx context.Context, log *slog.Logger, what string, fn func() error) error {
	var err error
	for i := 1; i <= attempts; i++ {
		if err = fn(); err == nil || errors.Is(err, tgpool.ErrNotFound) || ctx.Err() != nil {
			return err
		}
		log.WarnContext(ctx, "attempt failed", "what", what, "attempt", i, "err", err)
		if i < attempts {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(attemptPause):
			}
		}
	}
	return err
}
