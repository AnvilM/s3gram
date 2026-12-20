// Package service holds the business logic of the recovery service.
package service

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"project/recovery/internal/clients/tgpool"
	"project/recovery/internal/dump"
	"project/recovery/internal/repo"
)

// workPrefix starts the name of the work directory of one snapshot.
const workPrefix = "snapshot-"

// Settings are the snapshot parameters of the service.
type Settings struct {
	// Interval is the time between the starts of two scheduled snapshots.
	Interval time.Duration
	// Keep is the number of succeeded snapshots that retention keeps; at least 1.
	Keep int
	// PartBytes is the largest plaintext of one snapshot part.
	PartBytes int
	// WorkDir is the absolute directory that holds the spooled dumps.
	WorkDir string
	// Databases are the databases to dump, in dump order.
	Databases []string
}

// Service takes snapshots of the databases and keeps them in every control chat.
type Service struct {
	repo   *repo.Repo
	tg     *tgpool.Client
	dumper *dump.Dumper
	key    []byte
	set    Settings
	log    *slog.Logger
	// wg tracks the scheduler and every snapshot that runs in the background.
	wg sync.WaitGroup
	// runCtx lives as long as the service runs; background snapshots are bound to it, not to a request.
	runCtx context.Context
}

// New creates a Service. key is the snapshot key.
func New(r *repo.Repo, tg *tgpool.Client, d *dump.Dumper, key []byte, set Settings, logger *slog.Logger) *Service {
	return &Service{repo: r, tg: tg, dumper: d, key: key, set: set, log: logger}
}

// Health pings the database.
func (s *Service) Health(ctx context.Context) error { return s.repo.Ping(ctx) }

// Start prepares the service and starts the scheduler, which runs until ctx is cancelled.
// A snapshot recorded as running cannot be running at start, so it becomes failed, and the
// directories of interrupted snapshots are removed.
func (s *Service) Start(ctx context.Context) error {
	s.runCtx = ctx
	n, err := s.repo.FailRunning(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		s.log.WarnContext(ctx, "snapshots interrupted by a restart were marked failed", "count", n)
	}
	if err := s.prepareWorkDir(); err != nil {
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runScheduler(ctx)
	}()
	return nil
}

// Wait blocks until the scheduler and every background snapshot have ended.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) prepareWorkDir() error {
	if err := os.MkdirAll(s.set.WorkDir, 0o700); err != nil {
		return fmt.Errorf("create work directory: %w", err)
	}
	entries, err := os.ReadDir(s.set.WorkDir)
	if err != nil {
		return fmt.Errorf("read work directory: %w", err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), workPrefix) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.set.WorkDir, e.Name())); err != nil {
			return fmt.Errorf("remove leftover snapshot directory: %w", err)
		}
	}
	return nil
}
