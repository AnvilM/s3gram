// Package stats collects counters of a service in memory, stores them in its own database and reads them back
// as series. Collecting never fails and never waits for the database.
package stats

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// maxDimensions and maxCounters are the most dimensions and counters that a table may have.
	maxDimensions = 6
	maxCounters   = 4
	// maxKeys bounds the rows that wait for a flush.
	maxKeys = 20000
	// flushTimeout bounds one flush, finalTimeout the flush of a shutdown.
	flushTimeout = 30 * time.Second
	finalTimeout = 5 * time.Second
)

// The resolutions of a table: every record is counted in one row of each.
const (
	resolutionMinute = "minute"
	resolutionHour   = "hour"
	resolutionDay    = "day"
)

var resolutions = [...]struct {
	name string
	step time.Duration
}{{resolutionMinute, time.Minute}, {resolutionHour, time.Hour}, {resolutionDay, 24 * time.Hour}}

// latencyBounds are the upper bounds of the latency buckets; the last bucket has none.
var latencyBounds = [...]time.Duration{
	50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2500 * time.Millisecond, 5 * time.Second, 10 * time.Second, 30 * time.Second,
}

// latencyColumns are the columns of the latency buckets, which are not cumulative.
var latencyColumns = [...]string{
	"le_50", "le_100", "le_250", "le_500", "le_1000", "le_2500", "le_5000", "le_10000", "le_30000", "le_inf",
}

const durationColumn = "duration_ms_sum"

// Dimension is a column that tells rows apart. An absent value is stored as an empty string or 0.
type Dimension struct {
	Name string
	// Int marks a bigint column; other columns are text.
	Int bool
}

// Table describes a table of counters. Its primary key is resolution, ts and the dimensions.
type Table struct {
	Name       string
	Dimensions []Dimension
	Counters   []string
	// Latency adds the columns of the sum of the durations and of the latency buckets.
	Latency bool
}

// Entry is what one record adds to a table.
type Entry struct {
	// Dimensions and Counters follow the order of the table; a missing one is empty or 0.
	Dimensions []string
	Counters   []int64
	// Latency is counted when the table has latency columns.
	Latency time.Duration
	// Untimed adds the counters only: the entry completes one that was already timed.
	Untimed bool
}

// Options configure the flushing and the pruning of a Recorder.
type Options struct {
	FlushInterval time.Duration
	// The retentions bound the age of the rows of a resolution; 0 keeps them for ever.
	RetentionMinute time.Duration
	RetentionHour   time.Duration
	RetentionDay    time.Duration
}

type durationReader interface {
	DurationOr(key string, def time.Duration) time.Duration
}

// LoadOptions reads <prefix>_STATS_FLUSH_INTERVAL and <prefix>_STATS_RETENTION_{MINUTE,HOUR,DAY}.
func LoadOptions(r durationReader, prefix string) Options {
	return Options{
		FlushInterval:   r.DurationOr(prefix+"_STATS_FLUSH_INTERVAL", 15*time.Second),
		RetentionMinute: r.DurationOr(prefix+"_STATS_RETENTION_MINUTE", 48*time.Hour),
		RetentionHour:   r.DurationOr(prefix+"_STATS_RETENTION_HOUR", 2160*time.Hour),
		RetentionDay:    r.DurationOr(prefix+"_STATS_RETENTION_DAY", 0),
	}
}

// Validate checks the options read by LoadOptions with the same prefix.
func (o Options) Validate(prefix string) error {
	var errs []error
	if o.FlushInterval <= 0 {
		errs = append(errs, fmt.Errorf("%s_STATS_FLUSH_INTERVAL must be positive", prefix))
	}
	if o.RetentionMinute < 0 || o.RetentionHour < 0 || o.RetentionDay < 0 {
		errs = append(errs, fmt.Errorf("%s_STATS_RETENTION_* must not be negative", prefix))
	}
	return errors.Join(errs...)
}

type key struct {
	table      *Table
	resolution string
	// ts is the Unix time of the start of the bucket.
	ts   int64
	dims [maxDimensions]string
}

type value struct {
	counters   [maxCounters]int64
	durationMS int64
	latency    [len(latencyColumns)]int64
}

func (v *value) add(o *value) {
	for i := range v.counters {
		v.counters[i] += o.counters[i]
	}
	v.durationMS += o.durationMS
	for i := range v.latency {
		v.latency[i] += o.latency[i]
	}
}

// Recorder collects records and writes them to their tables. A nil Recorder drops everything.
type Recorder struct {
	db     *pgxpool.Pool
	opts   Options
	tables []*Table
	logger *slog.Logger

	mu      sync.Mutex
	pending map[key]*value
	dropped atomic.Int64
}

// NewRecorder creates a Recorder of the given tables. Run writes what it collects.
func NewRecorder(db *pgxpool.Pool, opts Options, logger *slog.Logger, tables ...*Table) *Recorder {
	return &Recorder{db: db, opts: opts, tables: tables, logger: logger, pending: map[key]*value{}}
}

// Dropped is the number of records dropped because too many rows waited for a flush.
func (r *Recorder) Dropped() int64 {
	if r == nil {
		return 0
	}
	return r.dropped.Load()
}

// Record adds an entry to the current minute, hour and day of a table. It does no I/O.
func (r *Recorder) Record(t *Table, e Entry) {
	if r == nil {
		return
	}
	var add value
	copy(add.counters[:], e.Counters)
	if t.Latency && !e.Untimed {
		add.durationMS = e.Latency.Milliseconds()
		i := 0
		for i < len(latencyBounds) && e.Latency > latencyBounds[i] {
			i++
		}
		add.latency[i] = 1
	}
	var dims [maxDimensions]string
	for i := range min(len(e.Dimensions), len(t.Dimensions)) {
		// A value that the database refuses would fail every later flush.
		dims[i] = strings.ReplaceAll(strings.ToValidUTF8(e.Dimensions[i], "\uFFFD"), "\x00", "")
	}
	now := time.Now().UTC()
	var keys [len(resolutions)]key
	for i, res := range resolutions {
		keys[i] = key{table: t, resolution: res.name, ts: now.Truncate(res.step).Unix(), dims: dims}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	missing := 0
	for _, k := range keys {
		if r.pending[k] == nil {
			missing++
		}
	}
	// The record is counted in every resolution or in none.
	if len(r.pending)+missing > maxKeys {
		r.dropped.Add(1)
		return
	}
	for _, k := range keys {
		r.addLocked(k, &add)
	}
}

func (r *Recorder) addLocked(k key, add *value) {
	v := r.pending[k]
	if v == nil {
		v = &value{}
		r.pending[k] = v
	}
	v.add(add)
}

// Run writes the collected records and prunes old rows every flush interval until ctx is done, and writes once
// more before it returns.
func (r *Recorder) Run(ctx context.Context) {
	ticker := time.NewTicker(r.opts.FlushInterval)
	defer ticker.Stop()
	var reported int64
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalTimeout)
			defer cancel()
			if err := r.flush(final); err != nil {
				r.logger.Warn("flush statistics at shutdown", "err", err)
			}
			return
		case <-ticker.C:
			round, cancel := context.WithTimeout(ctx, flushTimeout)
			if err := r.flush(round); err != nil {
				r.logger.Warn("flush statistics", "err", err)
			}
			if err := r.prune(round); err != nil {
				r.logger.Warn("prune statistics", "err", err)
			}
			cancel()
			if n := r.Dropped(); n > reported {
				r.logger.Warn("statistics records dropped", "dropped_records", n)
				reported = n
			}
		}
	}
}

// flush writes the pending rows in one transaction. A failed flush keeps them.
func (r *Recorder) flush(ctx context.Context) error {
	r.mu.Lock()
	rows := r.pending
	r.pending = map[key]*value{}
	r.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		statements := map[*Table]string{}
		for k, v := range rows {
			query, ok := statements[k.table]
			if !ok {
				query = upsert(k.table)
				statements[k.table] = query
			}
			batch.Queue(query, arguments(k, v)...)
		}
		return tx.SendBatch(ctx, batch).Close()
	})
	if err != nil {
		r.restore(rows)
		return fmt.Errorf("write statistics: %w", err)
	}
	return nil
}

// restore puts the rows of a failed flush back, as far as the bound allows.
func (r *Recorder) restore(rows map[key]*value) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range rows {
		if r.pending[k] == nil && len(r.pending) >= maxKeys {
			r.dropped.Add(1)
			continue
		}
		r.addLocked(k, v)
	}
}

func (r *Recorder) prune(ctx context.Context) error {
	retentions := map[string]time.Duration{
		resolutionMinute: r.opts.RetentionMinute,
		resolutionHour:   r.opts.RetentionHour,
		resolutionDay:    r.opts.RetentionDay,
	}
	for _, t := range r.tables {
		for resolution, keep := range retentions {
			if keep == 0 {
				continue
			}
			if _, err := r.db.Exec(ctx, "DELETE FROM "+t.Name+" WHERE resolution = $1 AND ts < $2",
				resolution, time.Now().Add(-keep)); err != nil {
				return fmt.Errorf("prune %s: %w", t.Name, err)
			}
		}
	}
	return nil
}

// valueColumns are the columns that a flush adds up.
func valueColumns(t *Table) []string {
	columns := append([]string{}, t.Counters...)
	if t.Latency {
		columns = append(columns, durationColumn)
		columns = append(columns, latencyColumns[:]...)
	}
	return columns
}

// upsert is the statement that adds one row to a table.
func upsert(t *Table) string {
	keys := []string{"resolution", "ts"}
	for _, d := range t.Dimensions {
		keys = append(keys, d.Name)
	}
	values := valueColumns(t)
	columns := append(append([]string{}, keys...), values...)
	params := make([]string, len(columns))
	for i := range params {
		params[i] = "$" + strconv.Itoa(i+1)
	}
	sets := make([]string, len(values))
	for i, c := range values {
		sets[i] = c + " = t." + c + " + excluded." + c
	}
	return "INSERT INTO " + t.Name + " AS t (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(params, ", ") +
		") ON CONFLICT (" + strings.Join(keys, ", ") + ") DO UPDATE SET " + strings.Join(sets, ", ")
}

// arguments are the parameters of upsert for one row.
func arguments(k key, v *value) []any {
	args := []any{k.resolution, time.Unix(k.ts, 0).UTC()}
	for i, d := range k.table.Dimensions {
		if !d.Int {
			args = append(args, k.dims[i])
			continue
		}
		n, err := strconv.ParseInt(k.dims[i], 10, 64)
		if err != nil {
			n = 0
		}
		args = append(args, n)
	}
	for i := range k.table.Counters {
		args = append(args, v.counters[i])
	}
	if k.table.Latency {
		args = append(args, v.durationMS)
		for _, n := range v.latency {
			args = append(args, n)
		}
	}
	return args
}
