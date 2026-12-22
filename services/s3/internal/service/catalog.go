package service

import (
	"context"
	"sync"
	"time"

	"project/s3/internal/repo"
)

const (
	// cacheTTL is how long the result of a heavy query of the catalog is reused.
	cacheTTL = 30 * time.Second
	// largestObjectsLimit and contentTypesLimit bound the lists of the catalog figures.
	largestObjectsLimit = 100
	contentTypesLimit   = 100
)

// sizeBounds are the upper bounds of the size classes, in bytes; the last class has none.
var sizeBounds = []int64{1 << 10, 64 << 10, 1 << 20, 16 << 20, 128 << 20, 1 << 30}

// cached holds the latest result of one heavy query.
type cached[T any] struct {
	// mu guards the result and lets one run of the query happen at a time.
	mu    sync.Mutex
	at    time.Time
	value T
}

// get returns the result and when it was computed, running query when the held one is too old.
func (c *cached[T]) get(ctx context.Context, query func(context.Context) (T, error)) (T, time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < cacheTTL {
		return c.value, c.at, nil
	}
	at := time.Now().UTC()
	value, err := query(ctx)
	if err != nil {
		var none T
		return none, time.Time{}, err
	}
	c.value, c.at = value, at
	return value, at, nil
}

// Catalog answers what is computed from the data that s3 owns. It only reads.
type Catalog struct {
	repo *repo.Repo

	buckets      cached[[]BucketSummary]
	sizeClasses  cached[[]SizeClass]
	contentTypes cached[[]ContentType]
	largest      cached[[]ObjectRef]
	dedup        cached[repo.Dedup]
}

// NewCatalog creates a Catalog.
func NewCatalog(r *repo.Repo) *Catalog {
	return &Catalog{repo: r}
}

// BucketSummary sums up one bucket.
type BucketSummary struct {
	Bucket  string `json:"bucket"`
	Objects int64  `json:"objects"`
	Bytes   int64  `json:"bytes"`
	// LastModified is null when the bucket holds no object.
	LastModified      *time.Time `json:"last_modified"`
	UnfinishedUploads int64      `json:"unfinished_uploads"`
	// DamagedObjects counts the objects of the bucket that hold a blob that is not ok.
	DamagedObjects int64 `json:"damaged_objects"`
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

// Dedup compares the blobs of the objects with the bytes the objects show.
type Dedup struct {
	// UniqueBytes counts every referenced blob of the objects once.
	UniqueBytes int64 `json:"unique_bytes"`
	// SavedBytes is what shared blobs save.
	SavedBytes  int64     `json:"saved_bytes"`
	GeneratedAt time.Time `json:"generated_at"`
}

// Multipart sums up the unfinished uploads.
type Multipart struct {
	Uploads int64 `json:"uploads"`
	Parts   int64 `json:"parts"`
	Bytes   int64 `json:"bytes"`
	// OldestAgeSeconds is null when there is no upload.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// Intents describes the upload intents.
type Intents struct {
	Rows int64 `json:"rows"`
	// OldestAgeSeconds is null when there is no intent.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// Outbox describes the pending cleanups.
type Outbox struct {
	Rows     int64 `json:"rows"`
	Attempts int64 `json:"attempts"`
	// OldestAgeSeconds is null when the outbox is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// Availability counts the blobs that are not ok and the objects that hold one.
type Availability struct {
	UnavailableBlobs int64 `json:"unavailable_blobs"`
	HiddenBlobs      int64 `json:"hidden_blobs"`
	// UnavailableObjects and HiddenObjects split the objects as DamagedObject.State does.
	UnavailableObjects int64 `json:"unavailable_objects"`
	HiddenObjects      int64 `json:"hidden_objects"`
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

func bucketSummaryOf(b repo.BucketSummary) BucketSummary {
	return BucketSummary{
		Bucket:            b.Name,
		Objects:           b.Objects,
		Bytes:             b.Bytes,
		LastModified:      b.LastModified,
		UnfinishedUploads: b.Uploads,
		DamagedObjects:    b.DamagedObjects,
	}
}

// Buckets sums up every bucket, in name order. The answer may be up to cacheTTL old.
func (c *Catalog) Buckets(ctx context.Context) ([]BucketSummary, time.Time, error) {
	return c.buckets.get(ctx, func(ctx context.Context) ([]BucketSummary, error) {
		rows, err := c.repo.BucketSummaries(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]BucketSummary, 0, len(rows))
		for _, b := range rows {
			out = append(out, bucketSummaryOf(b))
		}
		return out, nil
	})
}

// Bucket sums up one bucket; repo.ErrBucketNotFound when there is none of that name.
func (c *Catalog) Bucket(ctx context.Context, name string) (BucketSummary, error) {
	if validateBucketName(name) != nil {
		return BucketSummary{}, repo.ErrBucketNotFound
	}
	b, err := c.repo.BucketSummary(ctx, name)
	if err != nil {
		return BucketSummary{}, err
	}
	return bucketSummaryOf(b), nil
}

// Dedup returns what sharing blobs saves. The answer may be up to cacheTTL old.
func (c *Catalog) Dedup(ctx context.Context) (Dedup, error) {
	d, at, err := c.dedup.get(ctx, c.repo.Dedup)
	if err != nil {
		return Dedup{}, err
	}
	return Dedup{UniqueBytes: d.UniqueBytes, SavedBytes: d.SharedBytes, GeneratedAt: at}, nil
}

// SizeClasses counts the objects by size. The answer may be up to cacheTTL old.
func (c *Catalog) SizeClasses(ctx context.Context) ([]SizeClass, time.Time, error) {
	return c.sizeClasses.get(ctx, func(ctx context.Context) ([]SizeClass, error) {
		rows, err := c.repo.SizeClasses(ctx, sizeBounds)
		if err != nil {
			return nil, err
		}
		// Every class is listed, an empty one included.
		out := make([]SizeClass, len(sizeBounds)+1)
		for i := range sizeBounds {
			bound := sizeBounds[i]
			out[i].UpToBytes = &bound
		}
		for _, r := range rows {
			out[r.Index].Objects, out[r.Index].Bytes = r.Objects, r.Bytes
		}
		return out, nil
	})
}

// ContentTypes sums up the most frequent content types. The answer may be up to cacheTTL old.
func (c *Catalog) ContentTypes(ctx context.Context) ([]ContentType, time.Time, error) {
	return c.contentTypes.get(ctx, func(ctx context.Context) ([]ContentType, error) {
		rows, err := c.repo.ContentTypes(ctx, contentTypesLimit)
		if err != nil {
			return nil, err
		}
		out := make([]ContentType, 0, len(rows))
		for _, r := range rows {
			out = append(out, ContentType{ContentType: r.ContentType, Objects: r.Objects, Bytes: r.Bytes})
		}
		return out, nil
	})
}

// LargestObjects returns the largest objects. The answer may be up to cacheTTL old.
func (c *Catalog) LargestObjects(ctx context.Context) ([]ObjectRef, time.Time, error) {
	return c.largest.get(ctx, func(ctx context.Context) ([]ObjectRef, error) {
		rows, err := c.repo.LargestObjects(ctx, largestObjectsLimit)
		if err != nil {
			return nil, err
		}
		out := make([]ObjectRef, 0, len(rows))
		for _, o := range rows {
			out = append(out, ObjectRef{Bucket: o.Bucket, Key: string(o.Key), Size: o.Size, LastModified: o.LastModified})
		}
		return out, nil
	})
}

// Multipart sums up the unfinished uploads.
func (c *Catalog) Multipart(ctx context.Context) (Multipart, error) {
	m, err := c.repo.Multipart(ctx)
	if err != nil {
		return Multipart{}, err
	}
	return Multipart{Uploads: m.Uploads, Parts: m.Parts, Bytes: m.Bytes, OldestAgeSeconds: m.OldestSeconds}, nil
}

// Intents describes the upload intents.
func (c *Catalog) Intents(ctx context.Context) (Intents, error) {
	q, err := c.repo.IntentQueue(ctx)
	if err != nil {
		return Intents{}, err
	}
	return Intents{Rows: q.Rows, OldestAgeSeconds: q.OldestSeconds}, nil
}

// Outbox describes the pending cleanups.
func (c *Catalog) Outbox(ctx context.Context) (Outbox, error) {
	q, attempts, err := c.repo.OutboxQueue(ctx)
	if err != nil {
		return Outbox{}, err
	}
	return Outbox{Rows: q.Rows, Attempts: attempts, OldestAgeSeconds: q.OldestSeconds}, nil
}

// Availability counts the blobs that are not ok and the objects that hold one.
func (c *Catalog) Availability(ctx context.Context) (Availability, error) {
	a, err := c.repo.Availability(ctx)
	if err != nil {
		return Availability{}, err
	}
	return Availability{
		UnavailableBlobs:   a.UnavailableBlobs,
		HiddenBlobs:        a.HiddenBlobs,
		UnavailableObjects: a.UnavailableObjects,
		HiddenObjects:      a.HiddenObjects,
	}, nil
}

// Damaged returns up to limit damaged objects that follow the cursor after. next is the cursor of the next page;
// 0 on the last page.
func (c *Catalog) Damaged(ctx context.Context, after int64, limit int) (items []DamagedObject, next int64, err error) {
	rows, err := c.repo.DamagedObjects(ctx, after, limit+1)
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
