// Package restore loads the pinned snapshot into empty databases.
package restore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/config"
	"project/recovery/internal/keys"
	"project/recovery/internal/manifest"
	"project/recovery/internal/repo"
	"project/recovery/internal/unseal"
)

const (
	// workPrefix starts the name of the work directory of a restore.
	workPrefix = "restore-"
	// gateDatabase is the database that holds the snapshots table; the restored snapshot is recorded there.
	gateDatabase = "recovery"
)

type restorer struct {
	tg      *tgpool.Client
	key     []byte
	admin   admin
	workDir string
	log     *slog.Logger
}

// Run restores the newest snapshot that a control target holds and that downloads completely: it imports the
// registry into tgpool and loads the databases its manifest names. Every target database must be empty; nothing
// is loaded before every part was downloaded and verified.
func Run(ctx context.Context, cfg config.RestoreConfig, logger *slog.Logger) error {
	key, err := keys.SnapshotKey(cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("keys: %w", err)
	}
	adm, err := parseAdmin(cfg.AdminURL)
	if err != nil {
		return err
	}
	r := &restorer{
		tg:      tgpool.New(cfg.TgpoolURL, cfg.UpstreamTimeout, cfg.TransferTimeout),
		key:     key,
		admin:   adm,
		workDir: cfg.WorkDir,
		log:     logger,
	}
	return r.run(ctx)
}

// run tries the candidates, newest first, until one downloads completely, then loads it.
func (r *restorer) run(ctx context.Context) error {
	cands, err := r.fetchCandidates(ctx)
	if err != nil {
		return err
	}
	var last error
	// INV RCV-15: the newest manifest that downloads completely is used; older and other candidates are tried
	// before anything is loaded.
	for _, c := range cands {
		r.log.InfoContext(ctx, "manifest opened", "snapshot", c.m.SnapshotID, "chat_id", c.location.ChatID, "started_at", c.m.StartedAt, "databases", len(c.m.Databases))
		loading, err := r.attempt(ctx, c)
		if err == nil {
			r.log.InfoContext(ctx, "restore finished", "snapshot", c.m.SnapshotID)
			return nil
		}
		if loading {
			return err
		}
		r.log.WarnContext(ctx, "candidate dropped", "snapshot", c.m.SnapshotID, "chat_id", c.location.ChatID, "err", err)
		last = err
	}
	return fmt.Errorf("no candidate downloaded completely: %w", last)
}

// attempt restores one candidate. It reports loading=true once the registry was handed to tgpool: from then on
// a failure ends the command, because the state of the host has begun to change.
func (r *restorer) attempt(ctx context.Context, c candidate) (loading bool, err error) {
	m := c.m
	if !hasDatabase(m, gateDatabase) {
		return false, fmt.Errorf("the manifest holds no %s database, so the purge gate could not start from this snapshot", gateDatabase)
	}

	// INV RCV-8: restore loads only into empty databases; every target is checked before anything is loaded.
	for _, d := range m.Databases {
		found, err := r.admin.hasTables(ctx, d.Name)
		if err != nil {
			return false, err
		}
		if found {
			return false, fmt.Errorf("database %s is not empty", d.Name)
		}
	}

	dir := filepath.Join(r.workDir, workPrefix+m.SnapshotID)
	if err := os.RemoveAll(dir); err != nil {
		return false, fmt.Errorf("clear work directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("create work directory: %w", err)
	}
	defer os.RemoveAll(dir)

	paths := make([]string, 0, len(m.Databases))
	for _, d := range m.Databases {
		path := filepath.Join(dir, d.Name+".dump")
		if err := r.spool(ctx, d, path); err != nil {
			return false, err
		}
		paths = append(paths, path)
		r.log.InfoContext(ctx, "dump downloaded and verified", "database", d.Name, "parts", len(d.Parts))
	}
	registryPath := filepath.Join(dir, manifest.RegistryName+".json")
	if err := r.spool(ctx, m.Registry, registryPath); err != nil {
		return false, err
	}
	r.log.InfoContext(ctx, "registry downloaded and verified", "parts", len(m.Registry.Parts))

	// Everything is downloaded and verified; the registry goes in first, so that tgpool knows the bots and
	// chats of the restored system before the databases that refer to them are loaded.
	if err := r.importRegistry(ctx, registryPath); err != nil {
		return !errors.Is(err, tgpool.ErrInvalid), err
	}
	r.log.InfoContext(ctx, "registry imported")

	for i, d := range m.Databases {
		if err := r.admin.pgRestore(ctx, d.Name, paths[i]); err != nil {
			return true, err
		}
		r.log.InfoContext(ctx, "database restored", "database", d.Name, "schema_version", d.SchemaVersion)
		_ = os.Remove(paths[i])
	}
	if err := r.recordSnapshot(ctx, m, c.location); err != nil {
		return true, err
	}
	return true, nil
}

// importRegistry hands the downloaded registry document to tgpool.
func (r *restorer) importRegistry(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open registry document: %w", err)
	}
	defer f.Close()
	if err := r.tg.ImportRegistry(ctx, f); err != nil {
		return fmt.Errorf("import registry: %w", err)
	}
	return nil
}

func hasDatabase(m manifest.Manifest, name string) bool {
	for _, d := range m.Databases {
		if d.Name == name {
			return true
		}
	}
	return false
}

// spool downloads, verifies and decrypts every part of a dump into one file.
func (r *restorer) spool(ctx context.Context, d manifest.Database, path string) (err error) {
	stream, err := uuid.Parse(d.StreamID)
	if err != nil {
		return fmt.Errorf("stream id of %s: %w", d.Name, err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create dump file of %s: %w", d.Name, err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("write dump file of %s: %w", d.Name, cerr)
		}
	}()
	for _, p := range d.Parts {
		stored, err := r.fetchPart(ctx, d.Name, p)
		if err != nil {
			return err
		}
		if err := unseal.Open(r.key, stream, uint32(p.Index), p.PlaintextSize, stored, f); err != nil {
			return fmt.Errorf("open part %d of %s: %w", p.Index, d.Name, err)
		}
	}
	return nil
}

// recordSnapshot stores the restored snapshot as succeeded in the restored recovery database, so that the
// purge gate starts from it.
func (r *restorer) recordSnapshot(ctx context.Context, m manifest.Manifest, location tgpool.Location) error {
	databases, err := json.Marshal(m.DatabaseRecords())
	if err != nil {
		return fmt.Errorf("encode databases: %w", err)
	}
	parts, err := json.Marshal(m.PartRecords())
	if err != nil {
		return fmt.Errorf("encode parts: %w", err)
	}
	loc, err := json.Marshal([]tgpool.Location{location})
	if err != nil {
		return fmt.Errorf("encode manifest locations: %w", err)
	}
	pool, err := repo.Open(ctx, r.admin.connString(gateDatabase), 1)
	if err != nil {
		return errors.New(r.admin.redact(fmt.Sprintf("open the restored %s database: %v", gateDatabase, err)))
	}
	defer pool.Close()

	finished := m.CreatedAt
	err = repo.New(pool).UpsertRestored(ctx, repo.Snapshot{
		ID:                m.SnapshotID,
		StartedAt:         m.StartedAt,
		FinishedAt:        &finished,
		Databases:         databases,
		Parts:             parts,
		ManifestLocations: loc,
	})
	if err != nil {
		return errors.New(r.admin.redact(err.Error()))
	}
	return nil
}
