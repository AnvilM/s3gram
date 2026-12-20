package restore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// fetchManifest reads the pinned manifest and opens it.
func (r *restorer) fetchManifest(ctx context.Context) (manifest.Manifest, tgpool.Location, error) {
	limit := sealed.StoredSize(manifest.MaxPartPlaintext)
	var (
		pinned tgpool.Stored
		stored []byte
	)
	err := retry(ctx, r.log, "read the pinned manifest", func() error {
		var err error
		if pinned, err = r.tg.Pinned(ctx); err != nil {
			return err
		}
		if pinned.Size > limit {
			return fmt.Errorf("%w: the pinned file is larger than a manifest", sealed.ErrCorrupt)
		}
		stored, err = r.download(ctx, pinned.Location, limit, -1)
		return err
	})
	if err != nil {
		return manifest.Manifest{}, tgpool.Location{}, fmt.Errorf("read the pinned manifest: %w", err)
	}
	m, err := manifest.Open(r.key, stored)
	if err != nil {
		return manifest.Manifest{}, tgpool.Location{}, err
	}
	return m, pinned.Location, nil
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
