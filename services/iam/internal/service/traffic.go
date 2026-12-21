package service

import "project/iam/internal/platform/stats"

// The tables of counters; their columns are those of the migration.
var (
	// AuthDecisions counts the authentication decisions.
	AuthDecisions = &stats.Table{
		Name:       "auth_stats",
		Dimensions: []stats.Dimension{{Name: "kind"}, {Name: "outcome"}, {Name: "reason"}, {Name: "key_id"}},
		Counters:   []string{"count"},
	}
)

// decisionMetrics are the series of the counters of decisions.
var decisionMetrics = map[string]stats.Metric{
	"decisions": {Table: AuthDecisions, Column: "count"},
}
