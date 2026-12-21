package service

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"project/s3/internal/repo"
)

const (
	// maxAccessKeys bounds the object versions that wait for a flush.
	maxAccessKeys = 10000
	// accessFlushTimeout bounds one flush, accessFinalTimeout the flush of a shutdown.
	accessFlushTimeout = 30 * time.Second
	accessFinalTimeout = 5 * time.Second
)

// accessKey is one version of an object.
type accessKey struct {
	objectID int64
	// modified is the Unix time of the last modification in microseconds, the precision of the catalog.
	modified int64
}

// Access collects the downloads of objects in memory and writes them in batches. A nil Access drops everything.
type Access struct {
	repo     *repo.Repo
	interval time.Duration
	logger   *slog.Logger

	mu      sync.Mutex
	pending map[accessKey]*repo.AccessDelta
	dropped atomic.Int64
}

// NewAccess creates an Access that writes every interval. Run writes what it collects.
func NewAccess(r *repo.Repo, interval time.Duration, logger *slog.Logger) *Access {
	return &Access{repo: r, interval: interval, logger: logger, pending: map[accessKey]*repo.AccessDelta{}}
}

// Dropped is the number of downloads dropped because too many objects waited for a flush.
func (a *Access) Dropped() int64 {
	if a == nil {
		return 0
	}
	return a.dropped.Load()
}

// record adds one download of an object. It does no I/O.
func (a *Access) record(o repo.Object, bytesOut int64) {
	if a == nil {
		return
	}
	// INV OBJ-18: a download is only added to a bounded map.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.addLocked(repo.AccessDelta{
		ObjectID: o.ID, LastModified: o.LastModified, Downloads: 1, BytesOut: bytesOut, At: time.Now().UTC(),
	})
}

func (a *Access) addLocked(d repo.AccessDelta) {
	key := accessKey{objectID: d.ObjectID, modified: d.LastModified.UnixMicro()}
	held := a.pending[key]
	if held == nil {
		if len(a.pending) >= maxAccessKeys {
			a.dropped.Add(d.Downloads)
			return
		}
		a.pending[key] = &d
		return
	}
	held.Downloads += d.Downloads
	held.BytesOut += d.BytesOut
	if d.At.After(held.At) {
		held.At = d.At
	}
}

// Run writes the collected downloads every interval until ctx is done, and once more before it returns.
func (a *Access) Run(ctx context.Context) {
	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), accessFinalTimeout)
			defer cancel()
			a.flush(final)
			return
		case <-ticker.C:
			round, cancel := context.WithTimeout(ctx, accessFlushTimeout)
			a.flush(round)
			cancel()
		}
	}
}

// flush writes the pending downloads. A failed flush keeps them.
func (a *Access) flush(ctx context.Context) {
	a.mu.Lock()
	pending := a.pending
	a.pending = map[accessKey]*repo.AccessDelta{}
	a.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	deltas := make([]repo.AccessDelta, 0, len(pending))
	for _, d := range pending {
		deltas = append(deltas, *d)
	}
	// The object rows are locked in one order, so that two processes cannot deadlock.
	slices.SortFunc(deltas, func(x, y repo.AccessDelta) int { return cmp.Compare(x.ObjectID, y.ObjectID) })
	if err := a.repo.AddAccess(ctx, deltas); err != nil {
		a.logger.Warn("flush object access", "err", err)
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, d := range deltas {
			a.addLocked(d)
		}
	}
}

// Downloaded counts one download of an object, with the bytes that were sent.
func (s *Service) Downloaded(o repo.Object, bytesOut int64) { s.access.record(o, bytesOut) }

// ObjectAccess is an object with its downloads.
type ObjectAccess struct {
	Bucket    string `json:"bucket"`
	Key       string `json:"key"`
	Size      int64  `json:"size"`
	Downloads int64  `json:"downloads"`
	BytesOut  int64  `json:"bytes_out"`
	// LastAccessedAt is null for an object that was never downloaded.
	LastAccessedAt *time.Time `json:"last_accessed_at"`
}

// The orders of the list of object access.
const (
	OrderDownloads    = repo.OrderDownloads
	OrderBytesOut     = repo.OrderBytesOut
	OrderLastAccessed = repo.OrderLastAccessed
)

// AccessCursor is where a page of the list of object access ends.
type AccessCursor = repo.AccessCursor

// Objects returns up to limit objects by their downloads, in one of the orders, that follow the cursor.
// next is the cursor of the next page; nil on the last page.
func (s *Stats) Objects(ctx context.Context, order string, after *AccessCursor, limit int) (items []ObjectAccess, next *AccessCursor, err error) {
	rows, err := s.repo.ListObjectAccess(ctx, order, after, limit+1)
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = &AccessCursor{SortValue: rows[limit-1].SortValue, ID: rows[limit-1].ID}
	}
	items = make([]ObjectAccess, 0, len(rows))
	for _, o := range rows {
		items = append(items, ObjectAccess{
			Bucket:         o.Bucket,
			Key:            string(o.Key),
			Size:           o.Size,
			Downloads:      o.Downloads,
			BytesOut:       o.BytesOut,
			LastAccessedAt: o.LastAccessedAt,
		})
	}
	return items, next, nil
}
