package service

import (
	"context"
	"time"

	"project/iam/internal/platform/stats"
	"project/iam/internal/repo"
)

// AuthStats is the current state of the access keys.
type AuthStats struct {
	GeneratedAt time.Time `json:"generated_at"`
	Keys        KeyStats  `json:"keys"`
	// DroppedRecords counts the records of decisions that were dropped since the start of the process.
	DroppedRecords int64 `json:"dropped_records"`
}

// KeyStats counts the access keys.
type KeyStats struct {
	Total    int64            `json:"total"`
	ByStatus map[string]int64 `json:"by_status"`
	ByMode   map[string]int64 `json:"by_mode"`
	ByScope  ScopeCounts      `json:"by_scope"`
}

// ScopeCounts counts the access keys by their bucket scope.
type ScopeCounts struct {
	// AllBuckets counts the keys of every bucket, Listed the keys of a list of buckets.
	AllBuckets int64 `json:"all_buckets"`
	Listed     int64 `json:"listed"`
}

// Stats returns the current state of the access keys.
func (s *Service) Stats(ctx context.Context) (AuthStats, error) {
	counts, err := s.repo.KeyCounts(ctx)
	if err != nil {
		return AuthStats{}, err
	}
	out := AuthStats{
		GeneratedAt: time.Now().UTC(),
		Keys: KeyStats{
			ByStatus: map[string]int64{repo.StatusActive: 0, repo.StatusDisabled: 0},
			ByMode:   map[string]int64{repo.ModeReadOnly: 0, repo.ModeReadWrite: 0},
		},
	}
	for _, c := range counts {
		out.Keys.Total += c.Count
		out.Keys.ByStatus[c.Status] += c.Count
		out.Keys.ByMode[c.Mode] += c.Count
		if c.AllBuckets {
			out.Keys.ByScope.AllBuckets += c.Count
		} else {
			out.Keys.ByScope.Listed += c.Count
		}
	}
	return out, nil
}

// Series returns the history of the authentication decisions.
func (s *Service) Series(ctx context.Context, q stats.Query) (stats.Answer, error) {
	return s.repo.Series(ctx, decisionMetrics, q)
}
