package repo

import (
	"context"
	"fmt"

	"project/iam/internal/platform/stats"
)

// KeyCount is the number of access keys with one status, mode and scope.
type KeyCount struct {
	Status     string
	Mode       string
	AllBuckets bool
	Count      int64
}

// KeyCounts counts the access keys by status, mode and scope.
func (r *Repo) KeyCounts(ctx context.Context) ([]KeyCount, error) {
	rows, err := r.pool.Query(ctx, `SELECT status, mode, all_buckets, count(*) FROM access_keys GROUP BY status, mode, all_buckets`)
	if err != nil {
		return nil, fmt.Errorf("count access keys: %w", err)
	}
	defer rows.Close()
	var out []KeyCount
	for rows.Next() {
		var c KeyCount
		if err := rows.Scan(&c.Status, &c.Mode, &c.AllBuckets, &c.Count); err != nil {
			return nil, fmt.Errorf("scan count of access keys: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read counts of access keys: %w", err)
	}
	return out, nil
}

// Series reads the history of one metric of the counters.
func (r *Repo) Series(ctx context.Context, metrics map[string]stats.Metric, q stats.Query) (stats.Answer, error) {
	return stats.Read(ctx, r.pool, metrics, q)
}
