package service

import (
	"context"
	"errors"
	"time"

	"project/recovery/internal/repo"
)

// maxRetryDelay is the longest wait before the next attempt after a failed or refused scheduled snapshot.
const maxRetryDelay = 5 * time.Minute

// NextRun returns the time of the next scheduled snapshot: the start of the newest succeeded
// snapshot plus the interval, or now when none succeeded yet.
func (s *Service) NextRun(ctx context.Context) (time.Time, error) {
	last, err := s.repo.LastSuccess(ctx)
	if errors.Is(err, repo.ErrNotFound) {
		return time.Now(), nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return last.Add(s.set.Interval), nil
}

// runScheduler takes a snapshot whenever the next scheduled time has come, one at a time, until ctx is cancelled.
func (s *Service) runScheduler(ctx context.Context) {
	retryDelay := min(s.set.Interval, maxRetryDelay)
	var notBefore time.Time
	for {
		wait := retryDelay
		if next, err := s.NextRun(ctx); err != nil {
			s.log.ErrorContext(ctx, "compute the next snapshot time", "err", err)
		} else {
			wait = time.Until(next)
		}
		wait = max(wait, time.Until(notBefore))
		if !sleep(ctx, wait) {
			return
		}
		if _, err := s.Snapshot(ctx, repo.TriggerSchedule); err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, repo.ErrBusy) {
				s.log.InfoContext(ctx, "scheduled snapshot skipped: a snapshot is running")
			}
			notBefore = time.Now().Add(retryDelay)
		}
	}
}

// ShutdownSnapshot takes the snapshot that precedes the stop of the service, bounded by timeout.
// It must run after the scheduler and every background snapshot ended.
func (s *Service) ShutdownSnapshot(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	s.log.Info("taking the snapshot before shutdown")
	if _, err := s.Snapshot(ctx, repo.TriggerShutdown); err != nil {
		s.log.Error("snapshot before shutdown failed", "err", err)
	}
}

// sleep waits for d and reports false when ctx was cancelled first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
