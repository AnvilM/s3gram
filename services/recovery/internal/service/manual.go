package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"project/recovery/internal/repo"
)

// Status is the state shown by the admin status route.
type Status struct {
	// Running is the snapshot in progress, nil when none runs.
	Running *repo.Snapshot
	// LastSuccess is the newest succeeded snapshot, nil when none succeeded yet.
	LastSuccess *repo.Snapshot
	// NextRun is the time of the next scheduled snapshot.
	NextRun time.Time
}

// StartManual records a manual snapshot and runs it in the background. It returns the snapshot id
// as soon as the snapshot is recorded as running; a running snapshot is repo.ErrBusy.
func (s *Service) StartManual() (string, error) {
	id := uuid.NewString()
	// INV RCV-6: started_at is read from the database clock before the first dump begins.
	started, err := s.repo.StartSnapshot(s.runCtx, id, repo.TriggerManual)
	if err != nil {
		return "", err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		// The failure is recorded in the snapshot row and logged by the snapshot itself.
		_ = s.execute(s.runCtx, id, started)
	}()
	return id, nil
}

// List returns the newest snapshots first.
func (s *Service) List(ctx context.Context, limit int) ([]repo.Snapshot, error) {
	return s.repo.List(ctx, limit)
}

// LastSuccessStart returns the start time of the newest succeeded snapshot, repo.ErrNotFound when none succeeded.
func (s *Service) LastSuccessStart(ctx context.Context) (time.Time, error) {
	return s.repo.LastSuccess(ctx)
}

// Status returns the running snapshot, the newest succeeded one and the next scheduled time.
func (s *Service) Status(ctx context.Context) (Status, error) {
	var st Status
	running, err := s.repo.Running(ctx)
	switch {
	case err == nil:
		st.Running = &running
	case !errors.Is(err, repo.ErrNotFound):
		return Status{}, err
	}
	last, err := s.repo.LastSucceeded(ctx)
	switch {
	case err == nil:
		st.LastSuccess = &last
	case !errors.Is(err, repo.ErrNotFound):
		return Status{}, err
	}
	if st.NextRun, err = s.NextRun(ctx); err != nil {
		return Status{}, err
	}
	return st, nil
}
