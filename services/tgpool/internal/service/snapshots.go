package service

import (
	"context"

	"project/tgpool/internal/platform/snapshot"
	"project/tgpool/internal/repo"
)

// The gauges that are sampled every hour.
const (
	// snapshotDeleteQueue counts the rows of the deletion queue by state.
	snapshotDeleteQueue = "delete_queue"
	snapshotCacheBytes  = "cache_bytes"
)

// SnapshotMetrics are the metrics that Sample measures.
var SnapshotMetrics = []string{snapshotDeleteQueue, snapshotCacheBytes}

// Sample measures the gauges of the pool.
func (s *Stats) Sample(ctx context.Context) (snapshot.Sample, error) {
	deletes, err := s.repo.DeleteStats(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.cache.CacheStats()
	if err != nil {
		return nil, err
	}
	// A state without rows is sampled as 0.
	queue := map[string]int64{repo.DeletePending: 0, repo.DeleteParked: 0, repo.DeleteFailed: 0}
	for state, count := range deletes.ByState {
		queue[state] = count
	}
	return snapshot.Sample{
		snapshotDeleteQueue: queue,
		snapshotCacheBytes:  {"": used.UsedBytes},
	}, nil
}
