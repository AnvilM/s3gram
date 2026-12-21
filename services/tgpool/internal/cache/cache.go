// Package cache is the bounded on-disk cache of whole downloaded files used by
// the telegram driver. Concurrent reads of one file share one download, and a
// reader is served from the file while it is still growing.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"project/tgpool/internal/driver"
)

// Events that a cache reports.
const (
	// EventHit is a read served from a complete file, EventMiss one that starts a download and EventJoined one
	// that shares a download that is already running.
	EventHit    = "cache_hit"
	EventMiss   = "cache_miss"
	EventJoined = "cache_joined"
	// EventEvicted is a file removed to keep the size limit; its bytes are reported.
	EventEvicted = "cache_evicted"
)

// Fetch starts the download of the whole file.
type Fetch func(ctx context.Context) (io.ReadCloser, error)

// Cache keeps complete files in dir under the SHA-256 of their key.
type Cache struct {
	dir      string
	tmpDir   string
	maxBytes int64
	observe  func(event string, bytes int64)
	log      *slog.Logger

	mu       sync.Mutex // guards inflight and the reference counts of downloads
	inflight map[string]*download

	evictMu sync.Mutex
}

// New creates the cache directory. Downloads are spooled in tmpDir, which must
// be on the same filesystem as dir. observe is told about the use of the cache.
func New(dir, tmpDir string, maxBytes int64, observe func(event string, bytes int64), log *slog.Logger) (*Cache, error) {
	for _, p := range []string{dir, tmpDir} {
		if err := os.MkdirAll(p, 0o750); err != nil {
			return nil, fmt.Errorf("create directory %s: %w", p, err)
		}
	}
	return &Cache{
		dir:      dir,
		tmpDir:   tmpDir,
		maxBytes: maxBytes,
		observe:  observe,
		log:      log,
		inflight: make(map[string]*download),
	}, nil
}

// MaxBytes is the size limit of the cache; a larger file is never cached.
func (c *Cache) MaxBytes() int64 { return c.maxBytes }

// Stats is the current use of a cache.
type Stats struct {
	// UsedBytes and Files count the complete files of the cache.
	UsedBytes         int64
	MaxBytes          int64
	Files             int
	DownloadsInFlight int
}

// Stats reads the current use of the cache.
func (c *Cache) Stats() (Stats, error) {
	c.mu.Lock()
	out := Stats{MaxBytes: c.maxBytes, DownloadsInFlight: len(c.inflight)}
	c.mu.Unlock()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return Stats{}, fmt.Errorf("list cache directory: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			// The file was evicted after the directory was listed.
			continue
		}
		out.UsedBytes += info.Size()
		out.Files++
	}
	return out, nil
}

func (c *Cache) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:]))
}

type fileBody struct {
	io.Reader
	f *os.File
}

func (b *fileBody) Close() error { return b.f.Close() }

// span validates a range of a file of the given size and clamps its length.
func span(size, offset, length int64) (int64, error) {
	if offset >= size {
		return 0, driver.ErrOutOfRange
	}
	n := size - offset
	if length >= 0 && length < n {
		n = length
	}
	return n, nil
}

// Cached serves a range of a complete cached file and marks the file as
// recently used. found is false when the file is not cached.
func (c *Cache) Cached(key string, offset, length int64) (s driver.Stream, found bool, err error) {
	p := c.path(key)
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return driver.Stream{}, false, nil
	}
	if err != nil {
		return driver.Stream{}, false, fmt.Errorf("open cache file: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return driver.Stream{}, false, fmt.Errorf("stat cache file: %w", err)
	}
	n, err := span(st.Size(), offset, length)
	if err != nil {
		_ = f.Close()
		return driver.Stream{}, true, err
	}
	now := time.Now()
	_ = os.Chtimes(p, now, now)
	c.observe(EventHit, 0)
	return driver.Stream{Body: &fileBody{Reader: io.NewSectionReader(f, offset, n), f: f}, Length: n}, true, nil
}

// Open serves a range of a file of the given size that is not cached. It joins
// the download of the file that is already running or starts one with fetch.
func (c *Cache) Open(ctx context.Context, key string, size, offset, length int64, fetch Fetch) (driver.Stream, error) {
	n, err := span(size, offset, length)
	if err != nil {
		return driver.Stream{}, err
	}
	d, err := c.join(key, size, fetch)
	if err != nil {
		return driver.Stream{}, err
	}
	f, err := d.open()
	if err != nil {
		c.release(d)
		return driver.Stream{}, err
	}
	r := &streamReader{ctx: ctx, d: d, f: f, pos: offset, end: offset + n, release: func() { c.release(d) }}
	return driver.Stream{Body: r, Length: n}, nil
}

func (c *Cache) join(key string, size int64, fetch Fetch) (*download, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d, ok := c.inflight[key]; ok {
		d.refs++
		c.observe(EventJoined, 0)
		return d, nil
	}
	f, err := os.CreateTemp(c.tmpDir, "dl-*")
	if err != nil {
		return nil, fmt.Errorf("create download file: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &download{
		key:       key,
		size:      size,
		tmpPath:   f.Name(),
		finalPath: c.path(key),
		cancel:    cancel,
		refs:      1,
		notify:    make(chan struct{}),
	}
	c.inflight[key] = d
	c.observe(EventMiss, 0)
	go c.run(ctx, d, f, fetch)
	return d, nil
}

// release drops one reader of d. When the last reader of an unfinished
// download leaves, the download is cancelled and removes its temp file.
func (c *Cache) release(d *download) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d.refs--
	if d.refs > 0 {
		return
	}
	if c.inflight[d.key] == d {
		delete(c.inflight, d.key)
		d.cancel()
	}
}

func (c *Cache) run(ctx context.Context, d *download, f *os.File, fetch Fetch) {
	err := c.fill(ctx, d, f, fetch)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("close download file: %w", cerr)
	}
	d.mu.Lock()
	if err == nil {
		if rerr := os.Rename(d.tmpPath, d.finalPath); rerr != nil {
			err = fmt.Errorf("move download into cache: %w", rerr)
		}
	}
	if err != nil {
		// INV TGP-3: a failed or abandoned download leaves no file behind.
		_ = os.Remove(d.tmpPath)
	}
	d.err = err
	d.done = true
	d.signalLocked()
	d.mu.Unlock()

	c.mu.Lock()
	if c.inflight[d.key] == d {
		delete(c.inflight, d.key)
	}
	c.mu.Unlock()
	d.cancel()

	switch {
	case err == nil:
		c.evict(d.finalPath)
	case !errors.Is(err, context.Canceled):
		c.log.Warn("cache download failed", "err", err)
	}
}

// fill copies the download into f and publishes the progress to readers.
func (c *Cache) fill(ctx context.Context, d *download, f *os.File, fetch Fetch) error {
	body, err := fetch(ctx)
	if err != nil {
		return err
	}
	defer body.Close()
	buf := make([]byte, 64<<10)
	var written int64
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if written+int64(n) > d.size {
				return fmt.Errorf("download: more than the expected %d bytes", d.size)
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				return fmt.Errorf("write download file: %w", werr)
			}
			written += int64(n)
			d.mu.Lock()
			d.written = written
			d.signalLocked()
			d.mu.Unlock()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("download: %w", rerr)
		}
	}
	if written != d.size {
		return fmt.Errorf("download: got %d bytes, expected %d", written, d.size)
	}
	return nil
}

// evict removes the least recently used files until the cache fits its limit.
// keep is never removed.
func (c *Cache) evict(keep string) {
	c.evictMu.Lock()
	defer c.evictMu.Unlock()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		c.log.Warn("cache eviction: list directory", "err", err)
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{path: filepath.Join(c.dir, e.Name()), size: info.Size(), mod: info.ModTime()})
		total += info.Size()
	}
	if total <= c.maxBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, it := range items {
		if total <= c.maxBytes {
			return
		}
		if it.path == keep {
			continue
		}
		if err := os.Remove(it.path); err == nil || errors.Is(err, os.ErrNotExist) {
			total -= it.size
			if err == nil {
				c.observe(EventEvicted, it.size)
			}
		}
	}
}

// download is one running or finished download of a whole file.
type download struct {
	key       string
	size      int64
	tmpPath   string
	finalPath string
	cancel    context.CancelFunc
	refs      int // guarded by Cache.mu

	mu      sync.Mutex // guards the fields below
	written int64
	done    bool
	err     error
	notify  chan struct{}
}

// signalLocked wakes every waiting reader.
func (d *download) signalLocked() {
	close(d.notify)
	d.notify = make(chan struct{})
}

// open returns a read handle on the file of the download, wherever it is now.
func (d *download) open() (*os.File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done {
		if d.err != nil {
			return nil, d.err
		}
		f, err := os.Open(d.finalPath)
		if err != nil {
			return nil, fmt.Errorf("open cache file: %w", err)
		}
		return f, nil
	}
	f, err := os.Open(d.tmpPath)
	if err != nil {
		return nil, fmt.Errorf("open download file: %w", err)
	}
	return f, nil
}

// wait blocks until more than pos bytes are written or the download ends, and
// returns the number of bytes written.
func (d *download) wait(ctx context.Context, pos int64) (int64, error) {
	for {
		d.mu.Lock()
		written, done, err, ch := d.written, d.done, d.err, d.notify
		d.mu.Unlock()
		if written > pos {
			return written, nil
		}
		if done {
			if err != nil {
				return 0, err
			}
			return 0, io.ErrUnexpectedEOF
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// streamReader reads [pos, end) of a download while it grows.
type streamReader struct {
	ctx     context.Context
	d       *download
	f       *os.File
	pos     int64
	end     int64
	release func()
	closed  bool
}

func (r *streamReader) Read(p []byte) (int, error) {
	if r.pos >= r.end {
		return 0, io.EOF
	}
	avail, err := r.d.wait(r.ctx, r.pos)
	if err != nil {
		return 0, err
	}
	n := int64(len(p))
	if left := r.end - r.pos; left < n {
		n = left
	}
	if ready := avail - r.pos; ready < n {
		n = ready
	}
	m, err := r.f.ReadAt(p[:n], r.pos)
	r.pos += int64(m)
	if int64(m) == n {
		err = nil
	}
	return m, err
}

func (r *streamReader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	err := r.f.Close()
	r.release()
	return err
}
