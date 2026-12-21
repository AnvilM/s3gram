package service

import (
	"context"
	"slices"
	"sync"
	"time"

	"project/s3/internal/platform/stats"
	"project/s3/internal/repo"
)

const (
	// aggregatesTTL is how long the heavy aggregates of the catalog are reused.
	aggregatesTTL = 30 * time.Second
	// largestObjectsLimit and contentTypesLimit bound the lists of the statistics.
	largestObjectsLimit = 100
	contentTypesLimit   = 100
)

// sizeBounds are the upper bounds of the size classes of the histogram, in bytes; the last class has none.
var sizeBounds = []int64{1 << 10, 64 << 10, 1 << 20, 16 << 20, 128 << 20, 1 << 30}

// Stats answers the statistics about the data that s3 owns. It only reads.
type Stats struct {
	repo     *repo.Repo
	recorder *stats.Recorder
	access   *Access

	// mu guards the cached aggregates and lets one computation of them run at a time.
	mu         sync.Mutex
	aggregates *catalogAggregates
}

// NewStats creates a Stats.
func NewStats(r *repo.Repo, recorder *stats.Recorder, access *Access) *Stats {
	return &Stats{repo: r, recorder: recorder, access: access}
}

// Series returns the history of a metric: of a sampled gauge, or of a counter of requests.
func (s *Stats) Series(ctx context.Context, q stats.Query) (stats.Answer, error) {
	if slices.Contains(SnapshotMetrics, q.Metric) {
		return s.repo.Snapshots(ctx, q)
	}
	return s.repo.Series(ctx, trafficMetrics, q)
}

// CatalogStats is the current state of the catalog.
type CatalogStats struct {
	// GeneratedAt is when the oldest figures of the answer were computed.
	GeneratedAt    time.Time         `json:"generated_at"`
	Totals         Totals            `json:"totals"`
	Buckets        []BucketStats     `json:"buckets"`
	SizeHistogram  []SizeClass       `json:"size_histogram"`
	ContentTypes   []ContentType     `json:"content_types"`
	LargestObjects []ObjectRef       `json:"largest_objects"`
	Dedup          DedupStats        `json:"dedup"`
	Multipart      MultipartStats    `json:"multipart"`
	Intents        QueueStats        `json:"intents"`
	Outbox         OutboxStats       `json:"outbox"`
	Availability   AvailabilityStats `json:"availability"`
	// KeysLastUsed is when each access key made its latest counted request.
	KeysLastUsed []KeyLastUsed `json:"keys_last_used"`
	// DroppedRecords counts the records of requests and downloads that were dropped since the start of the process.
	DroppedRecords int64 `json:"dropped_records"`
}

// KeyLastUsed is the latest use of an access key, to the precision of the finest row that is still kept.
type KeyLastUsed struct {
	KeyID      string    `json:"key_id"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// Totals sums up the catalog.
type Totals struct {
	Buckets      int64 `json:"buckets"`
	Objects      int64 `json:"objects"`
	LogicalBytes int64 `json:"logical_bytes"`
}

// BucketStats sums up one bucket.
type BucketStats struct {
	Bucket  string `json:"bucket"`
	Objects int64  `json:"objects"`
	Bytes   int64  `json:"bytes"`
	// LastModified is null when the bucket holds no object.
	LastModified      *time.Time `json:"last_modified"`
	UnfinishedUploads int64      `json:"unfinished_uploads"`
}

// SizeClass counts the objects whose size is above the previous bound and at most UpToBytes.
type SizeClass struct {
	// UpToBytes is null for the last class.
	UpToBytes *int64 `json:"up_to_bytes"`
	Objects   int64  `json:"objects"`
	Bytes     int64  `json:"bytes"`
}

// ContentType sums up the objects of one content type; only the most frequent types are listed.
type ContentType struct {
	ContentType string `json:"content_type"`
	Objects     int64  `json:"objects"`
	Bytes       int64  `json:"bytes"`
}

// ObjectRef is one of the largest objects.
type ObjectRef struct {
	Bucket       string    `json:"bucket"`
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified"`
}

// DedupStats compares the blobs of the objects with the bytes the objects show.
type DedupStats struct {
	// UniqueBytes counts every referenced blob of the objects once.
	UniqueBytes int64 `json:"unique_bytes"`
	// SavedBytes is what shared blobs save.
	SavedBytes int64 `json:"saved_bytes"`
}

// MultipartStats sums up the unfinished uploads.
type MultipartStats struct {
	Uploads int64 `json:"uploads"`
	Parts   int64 `json:"parts"`
	Bytes   int64 `json:"bytes"`
	// OldestAgeSeconds is null when there is no upload.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// QueueStats is the size of a queue and the age of its oldest row.
type QueueStats struct {
	Count int64 `json:"count"`
	// OldestAgeSeconds is null when the queue is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// OutboxStats describes the pending cleanups.
type OutboxStats struct {
	Rows     int64 `json:"rows"`
	Attempts int64 `json:"attempts"`
	// OldestAgeSeconds is null when the outbox is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// AvailabilityStats counts the blobs that are not ok and the objects that hold one.
type AvailabilityStats struct {
	UnavailableBlobs int64 `json:"unavailable_blobs"`
	HiddenBlobs      int64 `json:"hidden_blobs"`
	AffectedObjects  int64 `json:"affected_objects"`
}

// DamagedObject is an object with a blob that is not ok.
type DamagedObject struct {
	Bucket       string    `json:"bucket"`
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified"`
	// State is hidden when a blob of the object is hidden, otherwise unavailable.
	State string `json:"state"`
}

// catalogAggregates are the figures that need a pass over the whole catalog.
type catalogAggregates struct {
	at           time.Time
	totals       Totals
	buckets      []BucketStats
	histogram    []SizeClass
	contentTypes []ContentType
	largest      []ObjectRef
	dedup        DedupStats
	keys         []KeyLastUsed
}

// Catalog returns the current state of the catalog. The heavy aggregates may be up to aggregatesTTL old.
func (s *Stats) Catalog(ctx context.Context) (CatalogStats, error) {
	agg, err := s.cachedAggregates(ctx)
	if err != nil {
		return CatalogStats{}, err
	}
	multipart, err := s.repo.MultipartStats(ctx)
	if err != nil {
		return CatalogStats{}, err
	}
	intents, err := s.repo.IntentStats(ctx)
	if err != nil {
		return CatalogStats{}, err
	}
	outbox, attempts, err := s.repo.OutboxStats(ctx)
	if err != nil {
		return CatalogStats{}, err
	}
	availability, err := s.repo.AvailabilityStats(ctx)
	if err != nil {
		return CatalogStats{}, err
	}
	return CatalogStats{
		GeneratedAt:    agg.at,
		KeysLastUsed:   agg.keys,
		DroppedRecords: s.recorder.Dropped() + s.access.Dropped(),
		Totals:         agg.totals,
		Buckets:        agg.buckets,
		SizeHistogram:  agg.histogram,
		ContentTypes:   agg.contentTypes,
		LargestObjects: agg.largest,
		Dedup:          agg.dedup,
		Multipart: MultipartStats{
			Uploads:          multipart.Uploads,
			Parts:            multipart.Parts,
			Bytes:            multipart.Bytes,
			OldestAgeSeconds: multipart.OldestSeconds,
		},
		Intents: QueueStats{Count: intents.Rows, OldestAgeSeconds: intents.OldestSeconds},
		Outbox:  OutboxStats{Rows: outbox.Rows, Attempts: attempts, OldestAgeSeconds: outbox.OldestSeconds},
		Availability: AvailabilityStats{
			UnavailableBlobs: availability.UnavailableBlobs,
			HiddenBlobs:      availability.HiddenBlobs,
			AffectedObjects:  availability.AffectedObjects,
		},
	}, nil
}

// Damaged returns up to limit damaged objects that follow the cursor after. next is the cursor of the next page;
// 0 on the last page.
func (s *Stats) Damaged(ctx context.Context, after int64, limit int) (items []DamagedObject, next int64, err error) {
	rows, err := s.repo.DamagedObjects(ctx, after, limit+1)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1].ID
	}
	items = make([]DamagedObject, 0, len(rows))
	for _, o := range rows {
		items = append(items, DamagedObject{
			Bucket:       o.Bucket,
			Key:          string(o.Key),
			Size:         o.Size,
			LastModified: o.LastModified,
			State:        o.State,
		})
	}
	return items, next, nil
}

// cachedAggregates returns the aggregates, computing them when the cached ones are too old.
func (s *Stats) cachedAggregates(ctx context.Context) (*catalogAggregates, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aggregates != nil && time.Since(s.aggregates.at) < aggregatesTTL {
		return s.aggregates, nil
	}
	agg, err := s.computeAggregates(ctx)
	if err != nil {
		return nil, err
	}
	s.aggregates = agg
	return agg, nil
}

func (s *Stats) computeAggregates(ctx context.Context) (*catalogAggregates, error) {
	agg := &catalogAggregates{at: time.Now().UTC()}
	buckets, err := s.repo.BucketStats(ctx)
	if err != nil {
		return nil, err
	}
	agg.buckets = make([]BucketStats, 0, len(buckets))
	for _, b := range buckets {
		agg.totals.Buckets++
		agg.totals.Objects += b.Objects
		agg.totals.LogicalBytes += b.Bytes
		agg.buckets = append(agg.buckets, BucketStats{
			Bucket:            b.Name,
			Objects:           b.Objects,
			Bytes:             b.Bytes,
			LastModified:      b.LastModified,
			UnfinishedUploads: b.Uploads,
		})
	}

	classes, err := s.repo.SizeClasses(ctx, sizeBounds)
	if err != nil {
		return nil, err
	}
	// Every class is listed, an empty one included.
	agg.histogram = make([]SizeClass, len(sizeBounds)+1)
	for i := range sizeBounds {
		bound := sizeBounds[i]
		agg.histogram[i].UpToBytes = &bound
	}
	for _, c := range classes {
		agg.histogram[c.Index].Objects, agg.histogram[c.Index].Bytes = c.Objects, c.Bytes
	}

	types, err := s.repo.ContentTypes(ctx, contentTypesLimit)
	if err != nil {
		return nil, err
	}
	agg.contentTypes = make([]ContentType, 0, len(types))
	for _, c := range types {
		agg.contentTypes = append(agg.contentTypes, ContentType{ContentType: c.ContentType, Objects: c.Objects, Bytes: c.Bytes})
	}

	largest, err := s.repo.LargestObjects(ctx, largestObjectsLimit)
	if err != nil {
		return nil, err
	}
	agg.largest = make([]ObjectRef, 0, len(largest))
	for _, o := range largest {
		agg.largest = append(agg.largest, ObjectRef{Bucket: o.Bucket, Key: string(o.Key), Size: o.Size, LastModified: o.LastModified})
	}

	dedup, err := s.repo.DedupStats(ctx)
	if err != nil {
		return nil, err
	}
	agg.dedup = DedupStats{UniqueBytes: dedup.UniqueBytes, SavedBytes: dedup.SharedBytes}

	keys, err := s.repo.KeysLastUsed(ctx)
	if err != nil {
		return nil, err
	}
	agg.keys = make([]KeyLastUsed, 0, len(keys))
	for _, k := range keys {
		agg.keys = append(agg.keys, KeyLastUsed{KeyID: k.KeyID, LastUsedAt: k.At})
	}
	return agg, nil
}
