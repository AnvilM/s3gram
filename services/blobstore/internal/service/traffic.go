package service

import (
	"context"
	"errors"
	"time"

	"project/blobstore/internal/clients/tgpool"
	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/platform/stats"
	"project/blobstore/internal/sealed"
)

// The operations of BlobStats.
const (
	opWrite     = "write"
	opRead      = "read"
	opReplicate = "replicate"
	opPack      = "pack"
	opPurge     = "purge"
)

// The events of BlobEventStats.
const (
	eventLimitWait      = "limit_wait"
	eventCopyMarkedBad  = "copy_marked_bad"
	eventTagFailure     = "tag_failure"
	eventDataLoss       = "data_loss"
	eventReplicationLag = "replication_lag"
)

// The outcomes of an operation that are not the code of an error answer.
const (
	outcomeOK            = "ok"
	outcomeCancelled     = "cancelled"
	outcomeCannotForward = "cannot_forward"
)

// The tables of counters; their columns are those of the migration.
var (
	// BlobStats counts the operations on blobs and stored files.
	BlobStats = &stats.Table{
		Name:       "blob_stats",
		Dimensions: []stats.Dimension{{Name: "op"}, {Name: "outcome"}},
		Counters:   []string{"count", "bytes"},
		Latency:    true,
	}
	// BlobEventStats counts the events of the storage.
	BlobEventStats = &stats.Table{
		Name:       "blob_events_stats",
		Dimensions: []stats.Dimension{{Name: "event"}},
		Counters:   []string{"count", "duration_ms_sum"},
	}
)

// trafficMetrics are the series of the counters.
var trafficMetrics = map[string]stats.Metric{
	"operations":     {Table: BlobStats, Column: "count"},
	"bytes":          {Table: BlobStats, Column: "bytes"},
	"latency":        {Table: BlobStats, Latency: true},
	"events":         {Table: BlobEventStats, Column: "count"},
	"event_duration": {Table: BlobEventStats, Column: "duration_ms_sum"},
}

// Traffic records the operations and events of the storage.
type Traffic struct{ recorder *stats.Recorder }

// NewTraffic creates a Traffic.
func NewTraffic(recorder *stats.Recorder) Traffic { return Traffic{recorder: recorder} }

// operation records one operation that began at started and ended with err. The bytes of a failed operation are
// those that were moved before it failed.
func (t Traffic) operation(ctx context.Context, op string, started time.Time, bytes int64, err error) {
	// INV BLB-19: a record does no I/O and returns no error, here and for events.
	t.recorder.Record(BlobStats, stats.Entry{
		Dimensions: []string{op, outcomeOf(ctx, err)},
		Counters:   []int64{1, bytes},
		Latency:    time.Since(started),
	})
}

// event records one event; d is the time it took, 0 for an event without a duration.
func (t Traffic) event(name string, d time.Duration) {
	t.recorder.Record(BlobEventStats, stats.Entry{Dimensions: []string{name}, Counters: []int64{1, d.Milliseconds()}})
}

// outcomeOf names the end of an operation: ok, or the code of its error.
func outcomeOf(ctx context.Context, err error) string {
	var apiErr *httpx.APIError
	var limit *tgpool.LimitError
	switch {
	case err == nil:
		return outcomeOK
	case ctx.Err() != nil, errors.Is(err, context.Canceled):
		return outcomeCancelled
	case errors.As(err, &apiErr):
		return apiErr.Code
	case errors.As(err, &limit):
		return "rate_limited"
	case errors.Is(err, tgpool.ErrNoTarget):
		return "no_target"
	case errors.Is(err, tgpool.ErrCannotForward):
		return outcomeCannotForward
	case errors.Is(err, tgpool.ErrNotFound):
		return "not_found"
	case errors.Is(err, sealed.ErrCorrupt), errors.Is(err, tgpool.ErrLength):
		return "data_corrupted"
	case errors.Is(err, errNoReadableFile):
		return "upstream_unavailable"
	default:
		return "internal"
	}
}
