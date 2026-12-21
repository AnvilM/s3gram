// Package snapshot keeps hourly samples of the gauges of a service in its own database and reads them back as
// series.
package snapshot

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"project/blobstore/internal/platform/stats"
)

const (
	resolutionHour = "hour"
	resolutionDay  = "day"
	// dimensionName is the only dimension of a metric.
	dimensionName = "dimension"
	// sampleTimeout bounds one sample with its pruning.
	sampleTimeout = 5 * time.Minute
	// retryDelay is the wait before a sample that failed or missed a metric is taken again within its hour.
	retryDelay = time.Minute
)

// Sample holds the values of the gauges by metric and dimension. A metric without a dimension has the dimension
// "". A metric that cannot be measured now is left out; one with nothing to report has no dimensions.
type Sample map[string]map[string]int64

// Source measures the gauges.
type Source func(ctx context.Context) (Sample, error)

// Worker writes one sample for every hour into stats_snapshots.
type Worker struct {
	db      *pgxpool.Pool
	opts    stats.Options
	metrics []string
	source  Source
	logger  *slog.Logger
}

// NewWorker creates a Worker of the metrics that source measures. The retentions of opts bound the age of the
// samples.
func NewWorker(db *pgxpool.Pool, opts stats.Options, logger *slog.Logger, metrics []string, source Source) *Worker {
	return &Worker{db: db, opts: opts, metrics: metrics, source: source, logger: logger}
}

// Run takes the sample of the current hour and then of every following hour until ctx is done.
func (w *Worker) Run(ctx context.Context) {
	for {
		hour := time.Now().UTC().Truncate(time.Hour)
		round, cancel := context.WithTimeout(ctx, sampleTimeout)
		complete, err := w.take(round, hour)
		if err == nil {
			err = w.prune(round)
		}
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			w.logger.Warn("snapshot statistics", "err", err)
		}
		wait := time.Until(hour.Add(time.Hour))
		if err != nil || !complete {
			wait = min(wait, retryDelay)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// take writes the metrics that the hour does not hold yet, so that a sample is idempotent for its hour. They are
// written as the sample of the day too, which therefore keeps the latest one. complete is false when the source
// left a metric out.
func (w *Worker) take(ctx context.Context, hour time.Time) (complete bool, err error) {
	sample, err := w.source(ctx)
	if err != nil {
		return false, fmt.Errorf("measure: %w", err)
	}
	complete = !slices.ContainsFunc(w.metrics, func(m string) bool { _, ok := sample[m]; return !ok })
	err = pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT metric FROM stats_snapshots WHERE resolution = $1 AND ts = $2`,
			resolutionHour, hour)
		if err != nil {
			return fmt.Errorf("select sampled metrics: %w", err)
		}
		held, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("read sampled metrics: %w", err)
		}
		day := hour.Truncate(24 * time.Hour)
		for metric, values := range sample {
			if slices.Contains(held, metric) {
				continue
			}
			if _, err := tx.Exec(ctx, `DELETE FROM stats_snapshots WHERE resolution = $1 AND ts = $2 AND metric = $3`,
				resolutionDay, day, metric); err != nil {
				return fmt.Errorf("replace the sample of the day: %w", err)
			}
			for dimension, value := range values {
				if _, err := tx.Exec(ctx, `
INSERT INTO stats_snapshots (resolution, ts, metric, dimension, value)
VALUES ($1, $2, $5, $6, $7), ($3, $4, $5, $6, $7)`,
					resolutionHour, hour, resolutionDay, day, metric, dimension, value); err != nil {
					return fmt.Errorf("insert sample: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("write the sample: %w", err)
	}
	return complete, nil
}

func (w *Worker) prune(ctx context.Context) error {
	for resolution, keep := range map[string]time.Duration{
		resolutionHour: w.opts.RetentionHour,
		resolutionDay:  w.opts.RetentionDay,
	} {
		if keep == 0 {
			continue
		}
		if _, err := w.db.Exec(ctx, `DELETE FROM stats_snapshots WHERE resolution = $1 AND ts < $2`,
			resolution, time.Now().Add(-keep)); err != nil {
			return fmt.Errorf("prune samples: %w", err)
		}
	}
	return nil
}

// Read returns the history of one metric of the samples. A bucket in which the metric has no sample has no point;
// a dimension that a sample lacks is 0 there. Without group_by the dimensions are summed up.
func Read(ctx context.Context, db *pgxpool.Pool, q stats.Query) (stats.Answer, error) {
	grouped := len(q.GroupBy) > 0
	if grouped && !slices.Equal(q.GroupBy, []string{dimensionName}) {
		return stats.Answer{}, &stats.QueryError{Field: "group_by", Problem: "is not a list of distinct dimensions of the metric"}
	}
	start, end, _, err := q.Window(resolutionHour, resolutionDay)
	if err != nil {
		return stats.Answer{}, err
	}
	// The second column is the dimension of the series of a row.
	columns := []string{"ts", "''", "sum(value)::bigint"}
	group := []string{"ts"}
	if grouped {
		columns[1] = dimensionName
		group = []string{dimensionName, "ts"}
	}
	rows, err := db.Query(ctx, "SELECT "+strings.Join(columns, ", ")+" FROM stats_snapshots"+
		" WHERE metric = $1 AND resolution = $2 AND ts >= $3 AND ts < $4 GROUP BY "+strings.Join(group, ", ")+
		" ORDER BY "+strings.Join(group, ", "), q.Metric, q.Step, start, end)
	if err != nil {
		return stats.Answer{}, fmt.Errorf("select samples of %s: %w", q.Metric, err)
	}
	defer rows.Close()

	values := map[string]map[int64]int64{}
	dimensions := []string{}
	sampled := map[int64]time.Time{}
	for rows.Next() {
		var ts time.Time
		var dimension string
		var value int64
		if err := rows.Scan(&ts, &dimension, &value); err != nil {
			return stats.Answer{}, fmt.Errorf("scan samples of %s: %w", q.Metric, err)
		}
		if values[dimension] == nil {
			if len(dimensions) == stats.MaxSeries {
				return stats.Answer{}, &stats.QueryError{Field: "group_by",
					Problem: "asks for more than " + strconv.Itoa(stats.MaxSeries) + " series"}
			}
			values[dimension] = map[int64]int64{}
			dimensions = append(dimensions, dimension)
		}
		values[dimension][ts.Unix()] = value
		sampled[ts.Unix()] = ts.UTC()
	}
	if err := rows.Err(); err != nil {
		return stats.Answer{}, fmt.Errorf("read samples of %s: %w", q.Metric, err)
	}
	// A metric without grouping is one series, also when nothing was sampled.
	if !grouped && len(dimensions) == 0 {
		dimensions = append(dimensions, "")
	}
	times := make([]int64, 0, len(sampled))
	for ts := range sampled {
		times = append(times, ts)
	}
	slices.Sort(times)

	out := stats.Answer{Metric: q.Metric, Step: q.Step, From: q.From.UTC(), To: end, Series: make([]stats.Series, 0, len(dimensions))}
	for _, dimension := range dimensions {
		series := stats.Series{Group: map[string]any{}, Points: make([]stats.Point, 0, len(times))}
		if grouped {
			series.Group[dimensionName] = dimension
		}
		for _, ts := range times {
			value := values[dimension][ts]
			series.Points = append(series.Points, stats.Point{TS: sampled[ts], Value: &value})
		}
		out.Series = append(out.Series, series)
	}
	return out, nil
}
