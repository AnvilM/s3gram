package service

import (
	"context"
	"slices"
	"time"

	"project/blobstore/internal/platform/stats"
	"project/blobstore/internal/repo"
)

// Stats answers the statistics about the data that blobstore owns. It only reads.
type Stats struct {
	repo   *repo.Repo
	health *PoolHealth
	// packLimit is the largest size of a pack.
	packLimit int64
	recorder  *stats.Recorder
}

// NewStats creates a Stats.
func NewStats(r *repo.Repo, health *PoolHealth, packLimit int64, recorder *stats.Recorder) *Stats {
	return &Stats{repo: r, health: health, packLimit: packLimit, recorder: recorder}
}

// StorageStats is the current state of the storage.
type StorageStats struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Blobs       []BlobCount      `json:"blobs"`
	Files       []FileCount      `json:"files"`
	Replication ReplicationStats `json:"replication"`
	Repair      RepairStats      `json:"repair"`
	Purge       PurgeStats       `json:"purge"`
	Packing     PackingStats     `json:"packing"`
	Bytes       ByteStats        `json:"bytes"`
	EventOutbox QueueStats       `json:"event_outbox"`
	// DroppedRecords counts the records of traffic that were dropped since the start of the process.
	DroppedRecords int64 `json:"dropped_records"`
}

// BlobCount counts the blobs of one state and availability, with their plaintext bytes.
type BlobCount struct {
	State        string `json:"state"`
	Availability string `json:"availability"`
	Count        int64  `json:"count"`
	Bytes        int64  `json:"bytes"`
}

// FileCount counts the stored files of one bot, chat and state.
type FileCount struct {
	BotID  int64  `json:"bot_id"`
	ChatID int64  `json:"chat_id"`
	State  string `json:"state"`
	Count  int64  `json:"count"`
	Bytes  int64  `json:"bytes"`
}

// ReplicationStats describes the copies of the file groups that a chunk refers to.
type ReplicationStats struct {
	// GroupsByCopies counts the groups by their number of ok files: "0", "1", "2" and "3+".
	GroupsByCopies map[string]int64 `json:"groups_by_copies"`
	// GroupsMissingCopy is null before the pool health was read, when nothing is required yet.
	GroupsMissingCopy *int64 `json:"groups_missing_copy"`
}

// RepairStats describes the repair schedule.
type RepairStats struct {
	DueNow    int64 `json:"due_now"`
	Scheduled int64 `json:"scheduled"`
	// Parked counts the groups that miss a copy and wait for a change of the pool; null before the pool health
	// was read.
	Parked           *int64   `json:"parked"`
	OldestDueSeconds *float64 `json:"oldest_due_age_seconds"`
}

// PurgeStats describes the groups that wait for the purge.
type PurgeStats struct {
	WaitingGroups int64 `json:"waiting_groups"`
	FailedGroups  int64 `json:"failed_groups"`
}

// PackingStats describes the live packs.
type PackingStats struct {
	Packs         int64   `json:"packs"`
	ChunksPerPack float64 `json:"chunks_per_pack"`
	// Fill is the mean size of a pack relative to the largest one allowed.
	Fill      float64 `json:"fill"`
	DeadBytes int64   `json:"dead_bytes"`
}

// ByteStats are the sizes of the data that is kept.
type ByteStats struct {
	Plaintext          int64 `json:"plaintext"`
	Stored             int64 `json:"stored"`
	EncryptionOverhead int64 `json:"encryption_overhead"`
	Physical           int64 `json:"physical"`
}

// QueueStats is the size of a queue and the age of its oldest row.
type QueueStats struct {
	Rows int64 `json:"rows"`
	// OldestAgeSeconds is null when the queue is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// Storage returns the current state of the storage.
func (s *Stats) Storage(ctx context.Context) (StorageStats, error) {
	out := StorageStats{GeneratedAt: time.Now().UTC(), DroppedRecords: s.recorder.Dropped()}
	blobs, err := s.repo.BlobCounts(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Blobs = make([]BlobCount, 0, len(blobs))
	for _, c := range blobs {
		out.Blobs = append(out.Blobs, BlobCount{State: c.State, Availability: c.Availability, Count: c.Count, Bytes: c.Bytes})
	}
	files, err := s.repo.FileCounts(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Files = make([]FileCount, 0, len(files))
	for _, c := range files {
		out.Files = append(out.Files, FileCount{BotID: c.BotID, ChatID: c.ChatID, State: c.State, Count: c.Count, Bytes: c.Bytes})
	}
	copies, err := s.repo.CopyCounts(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Replication.GroupsByCopies = map[string]int64{"0": copies.Zero, "1": copies.One, "2": copies.Two, "3+": copies.More}
	repair, err := s.repo.RepairCounts(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Repair = RepairStats{DueNow: repair.DueNow, Scheduled: repair.Scheduled, OldestDueSeconds: repair.OldestDueSeconds}
	if need, known := s.health.Requirements(); known {
		missing, parked, err := s.repo.MissingGroups(ctx, need)
		if err != nil {
			return StorageStats{}, err
		}
		out.Replication.GroupsMissingCopy, out.Repair.Parked = &missing, &parked
	}
	purge, err := s.repo.PurgeCounts(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Purge = PurgeStats{WaitingGroups: purge.Waiting, FailedGroups: purge.Failed}
	packs, err := s.repo.PackCounts(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Packing = PackingStats{Packs: packs.Packs, DeadBytes: packs.Bytes - packs.LiveBytes}
	if packs.Packs > 0 {
		out.Packing.ChunksPerPack = float64(packs.Chunks) / float64(packs.Packs)
		out.Packing.Fill = float64(packs.Bytes) / (float64(packs.Packs) * float64(s.packLimit))
	}
	totals, err := s.repo.ByteTotals(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.Bytes = ByteStats{
		Plaintext:          totals.Plaintext,
		Stored:             totals.Stored,
		EncryptionOverhead: totals.Stored - totals.Plaintext,
		Physical:           totals.Physical,
	}
	outbox, err := s.repo.EventOutboxStats(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	out.EventOutbox = QueueStats{Rows: outbox.Rows, OldestAgeSeconds: outbox.OldestSeconds}
	return out, nil
}

// Metrics of the history of the blobs.
const (
	metricWrittenBlobs = "written_blobs"
	metricWrittenBytes = "written_bytes"
	metricDeletedBlobs = "deleted_blobs"
	metricDeletedBytes = "deleted_bytes"
	// metricLiveBytes is the plaintext bytes that exist at the end of a bucket.
	metricLiveBytes = "live_bytes"
)

// Series returns the history of a metric: of a counter of traffic, of a sampled gauge, or of the blobs.
func (s *Stats) Series(ctx context.Context, q stats.Query) (stats.Answer, error) {
	if _, ok := trafficMetrics[q.Metric]; ok {
		return s.repo.Series(ctx, trafficMetrics, q)
	}
	if slices.Contains(SnapshotMetrics, q.Metric) {
		return s.repo.Snapshots(ctx, q)
	}
	return s.blobSeries(ctx, q)
}

// blobSeries computes the history of the blobs from their rows. It has one point for every bucket.
func (s *Stats) blobSeries(ctx context.Context, q stats.Query) (stats.Answer, error) {
	switch q.Metric {
	case metricWrittenBlobs, metricWrittenBytes, metricDeletedBlobs, metricDeletedBytes, metricLiveBytes:
	default:
		return stats.Answer{}, &stats.QueryError{Field: "metric", Problem: "is not a metric"}
	}
	if len(q.GroupBy) > 0 {
		return stats.Answer{}, &stats.QueryError{Field: "group_by", Problem: "the metric has no dimensions"}
	}
	start, end, step, err := q.Window("hour", "day")
	if err != nil {
		return stats.Answer{}, err
	}

	history, err := s.repo.BlobHistory(ctx, q.Step, start, end)
	if err != nil {
		return stats.Answer{}, err
	}
	var live int64
	if q.Metric == metricLiveBytes {
		if live, err = s.repo.LiveBytesAt(ctx, start); err != nil {
			return stats.Answer{}, err
		}
	}
	buckets := make(map[int64]repo.HistoryBucket, len(history))
	for _, b := range history {
		buckets[b.Start.Unix()] = b
	}
	points := []stats.Point{}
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
		points = append(points, stats.Point{TS: ts, Value: &value})
	}
	return stats.Answer{
		Metric: q.Metric,
		Step:   q.Step,
		From:   q.From.UTC(),
		To:     end,
		Series: []stats.Series{{Group: map[string]any{}, Points: points}},
	}, nil
}
