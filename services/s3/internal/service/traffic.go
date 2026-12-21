package service

import "project/s3/internal/platform/stats"

// The tables of counters; their columns are those of the migration.
var (
	// RequestStats counts the S3 requests.
	RequestStats = &stats.Table{
		Name:       "s3_stats",
		Dimensions: []stats.Dimension{{Name: "key_id"}, {Name: "bucket"}, {Name: "op"}, {Name: "status"}, {Name: "error_code"}},
		Counters:   []string{"requests", "bytes_in", "bytes_out"},
		Latency:    true,
	}
)

// trafficMetrics are the series of the counters of requests.
var trafficMetrics = map[string]stats.Metric{
	"requests":  {Table: RequestStats, Column: "requests"},
	"bytes_in":  {Table: RequestStats, Column: "bytes_in"},
	"bytes_out": {Table: RequestStats, Column: "bytes_out"},
	"latency":   {Table: RequestStats, Latency: true},
}
