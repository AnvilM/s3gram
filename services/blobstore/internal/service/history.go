package service

import (
	"context"
	"fmt"
	"time"

	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
)

// maxHistoryPoints bounds the points of one history.
const maxHistoryPoints = 1500

// Metrics of the history of the blobs.
const (
	metricWrittenBlobs = "written_blobs"
	metricWrittenBytes = "written_bytes"
	metricDeletedBlobs = "deleted_blobs"
	metricDeletedBytes = "deleted_bytes"
	// metricLiveBytes is the plaintext bytes that exist at the end of a bucket.
	metricLiveBytes = "live_bytes"
)

// HistoryQuery asks for the history of one metric over [From, To).
type HistoryQuery struct {
	Metric string
	From   time.Time
	To     time.Time
	// Step is hour or day.
	Step string
}

// HistoryPoint is the value of the bucket of time that starts at TS.
type HistoryPoint struct {
	TS    time.Time `json:"ts"`
	Value int64     `json:"value"`
}

// History computes the history of the blobs from their rows. It has one point for every bucket of time.
func (s *Service) History(ctx context.Context, q HistoryQuery) ([]HistoryPoint, error) {
	start, end, step, err := historyWindow(q)
	if err != nil {
		return nil, err
	}
	history, err := s.repo.BlobHistory(ctx, q.Step, start, end)
	if err != nil {
		return nil, err
	}
	var live int64
	if q.Metric == metricLiveBytes {
		if live, err = s.repo.LiveBytesAt(ctx, start); err != nil {
			return nil, err
		}
	}
	buckets := make(map[int64]repo.HistoryBucket, len(history))
	for _, b := range history {
		buckets[b.Start.Unix()] = b
	}
	points := []HistoryPoint{}
	for ts := start; ts.Before(end); ts = ts.Add(step) {
		b := buckets[ts.Unix()]
		var value int64
		switch q.Metric {
		case metricWrittenBlobs:
			value = b.WrittenBlobs
		case metricWrittenBytes:
			value = b.WrittenBytes
		case metricDeletedBlobs:
			value = b.DeletedBlobs
		case metricDeletedBytes:
			value = b.DeletedBytes
		case metricLiveBytes:
			live += b.WrittenBytes - b.DeletedBytes
			value = live
		}
		points = append(points, HistoryPoint{TS: ts, Value: value})
	}
	return points, nil
}

// historyWindow checks a query. It returns the start of the first bucket of time, the end of the range and the
// length of a bucket.
func historyWindow(q HistoryQuery) (start, end time.Time, step time.Duration, err error) {
	invalid := func(field, problem string) error {
		return httpx.ValidationFailed(httpx.Problem{Field: field, Problem: problem})
	}
	switch q.Metric {
	case metricWrittenBlobs, metricWrittenBytes, metricDeletedBlobs, metricDeletedBytes, metricLiveBytes:
	default:
		return start, end, 0, invalid("metric", "is not a metric")
	}
	switch q.Step {
	case "hour":
		step = time.Hour
	case "day":
		step = 24 * time.Hour
	default:
		return start, end, 0, invalid("step", "must be one of hour, day")
	}
	if !q.To.After(q.From) {
		return start, end, 0, invalid("to", "must be after from")
	}
	start, end = q.From.UTC().Truncate(step), q.To.UTC()
	if end.Sub(start) > maxHistoryPoints*step {
		return start, end, 0, invalid("to", fmt.Sprintf("asks for more than %d points", maxHistoryPoints))
	}
	return start, end, step, nil
}
