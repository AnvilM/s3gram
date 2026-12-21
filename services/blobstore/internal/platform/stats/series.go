package stats

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Bounds of an answer with series.
const (
	MaxPoints = 1500
	MaxSeries = 100
)

// Metric is a series that is read from a table of counters. Its dimensions are those of the table.
type Metric struct {
	Table *Table
	// Column is the counter whose sum is the value of a point; unused for latency.
	Column string
	// Latency makes the points hold the latency distribution.
	Latency bool
}

// Query asks for the history of one metric over [From, To).
type Query struct {
	Metric  string
	From    time.Time
	To      time.Time
	Step    string
	GroupBy []string
}

// QueryError says which parameter of a Query cannot be answered.
type QueryError struct {
	Field   string
	Problem string
}

func (e *QueryError) Error() string { return e.Field + " " + e.Problem }

// Answer is the history of one metric.
type Answer struct {
	Metric string    `json:"metric"`
	Step   string    `json:"step"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Series []Series  `json:"series"`
}

// Series are the points of one combination of dimension values.
type Series struct {
	Group  map[string]any `json:"group"`
	Points []Point        `json:"points"`
}

// Point describes the bucket that starts at TS. It holds either Value or, for latency, the other fields.
type Point struct {
	TS            time.Time        `json:"ts"`
	Value         *int64           `json:"value,omitempty"`
	Count         *int64           `json:"count,omitempty"`
	DurationMSSum *int64           `json:"duration_ms_sum,omitempty"`
	Buckets       map[string]int64 `json:"buckets,omitempty"`
}

// ParseQuery reads metric, from, to, step and group_by. The reader of the series judges metric, step and group_by.
func ParseQuery(values url.Values) (Query, error) {
	q := Query{Metric: values.Get("metric"), Step: values.Get("step")}
	if v := values.Get("group_by"); v != "" {
		q.GroupBy = strings.Split(v, ",")
	}
	for _, field := range []struct {
		name string
		into *time.Time
	}{{"from", &q.From}, {"to", &q.To}} {
		t, err := time.Parse(time.RFC3339, values.Get(field.name))
		if err != nil {
			return Query{}, &QueryError{field.name, "must be an RFC 3339 time"}
		}
		*field.into = t
	}
	return q, nil
}

// Window checks the step, which must be one of steps, and the time range. It returns the start of the first
// bucket, the end of the range and the length of a bucket.
func (q Query) Window(steps ...string) (start, end time.Time, step time.Duration, err error) {
	for _, res := range resolutions {
		if res.name == q.Step && slices.Contains(steps, q.Step) {
			step = res.step
		}
	}
	if step == 0 {
		return start, end, 0, &QueryError{"step", "must be one of " + strings.Join(steps, ", ")}
	}
	if !q.To.After(q.From) {
		return start, end, 0, &QueryError{"to", "must be after from"}
	}
	start, end = q.From.UTC().Truncate(step), q.To.UTC()
	if end.Sub(start) > MaxPoints*step {
		return start, end, 0, &QueryError{"to", fmt.Sprintf("asks for more than %d points", MaxPoints)}
	}
	return start, end, step, nil
}

// Read returns the history of a metric of a table of counters. It has one point for every bucket of every series.
func Read(ctx context.Context, db *pgxpool.Pool, metrics map[string]Metric, q Query) (Answer, error) {
	metric, ok := metrics[q.Metric]
	if !ok {
		return Answer{}, &QueryError{"metric", "is not a metric"}
	}
	dims := make([]Dimension, 0, len(q.GroupBy))
	for _, name := range q.GroupBy {
		i := slices.IndexFunc(metric.Table.Dimensions, func(d Dimension) bool { return d.Name == name })
		if i < 0 || slices.Contains(dims, metric.Table.Dimensions[i]) {
			return Answer{}, &QueryError{"group_by", "is not a list of distinct dimensions of the metric"}
		}
		dims = append(dims, metric.Table.Dimensions[i])
	}
	start, end, step, err := q.Window(resolutionMinute, resolutionHour, resolutionDay)
	if err != nil {
		return Answer{}, err
	}

	columns := []string{metric.Column}
	if metric.Latency {
		columns = append([]string{durationColumn}, latencyColumns[:]...)
	}
	selected := []string{"ts"}
	grouped := []string{}
	for _, d := range dims {
		selected = append(selected, d.Name)
		grouped = append(grouped, d.Name)
	}
	for _, c := range columns {
		selected = append(selected, "sum("+c+")::bigint")
	}
	grouped = append(grouped, "ts")
	rows, err := db.Query(ctx, "SELECT "+strings.Join(selected, ", ")+" FROM "+metric.Table.Name+
		" WHERE resolution = $1 AND ts >= $2 AND ts < $3 GROUP BY "+strings.Join(grouped, ", ")+
		" ORDER BY "+strings.Join(grouped, ", "), q.Step, start, end)
	if err != nil {
		return Answer{}, fmt.Errorf("select series of %s: %w", metric.Table.Name, err)
	}
	defer rows.Close()

	type group struct {
		labels map[string]any
		sums   map[int64][]int64
	}
	groups := []*group{}
	byName := map[string]*group{}
	for rows.Next() {
		var ts time.Time
		texts := make([]string, len(dims))
		numbers := make([]int64, len(dims))
		sums := make([]int64, len(columns))
		dest := []any{&ts}
		for i, d := range dims {
			if d.Int {
				dest = append(dest, &numbers[i])
			} else {
				dest = append(dest, &texts[i])
			}
		}
		for i := range sums {
			dest = append(dest, &sums[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return Answer{}, fmt.Errorf("scan series of %s: %w", metric.Table.Name, err)
		}
		name := fmt.Sprintf("%q %v", texts, numbers)
		g := byName[name]
		if g == nil {
			if len(groups) == MaxSeries {
				return Answer{}, &QueryError{"group_by", fmt.Sprintf("asks for more than %d series", MaxSeries)}
			}
			g = &group{labels: map[string]any{}, sums: map[int64][]int64{}}
			for i, d := range dims {
				if d.Int {
					g.labels[d.Name] = numbers[i]
				} else {
					g.labels[d.Name] = texts[i]
				}
			}
			groups = append(groups, g)
			byName[name] = g
		}
		g.sums[ts.Unix()] = sums
	}
	if err := rows.Err(); err != nil {
		return Answer{}, fmt.Errorf("read series of %s: %w", metric.Table.Name, err)
	}
	// A metric without grouping is one series, also when nothing was counted.
	if len(dims) == 0 && len(groups) == 0 {
		groups = append(groups, &group{labels: map[string]any{}})
	}

	out := Answer{Metric: q.Metric, Step: q.Step, From: q.From.UTC(), To: end, Series: make([]Series, 0, len(groups))}
	for _, g := range groups {
		series := Series{Group: g.labels, Points: []Point{}}
		for ts := start; ts.Before(end); ts = ts.Add(step) {
			sums := g.sums[ts.Unix()]
			if sums == nil {
				sums = make([]int64, len(columns))
			}
			if !metric.Latency {
				series.Points = append(series.Points, Point{TS: ts, Value: &sums[0]})
				continue
			}
			point := Point{TS: ts, Count: new(int64), DurationMSSum: &sums[0], Buckets: map[string]int64{}}
			for i, column := range latencyColumns {
				point.Buckets[column] = sums[i+1]
				*point.Count += sums[i+1]
			}
			series.Points = append(series.Points, point)
		}
		out.Series = append(out.Series, series)
	}
	return out, nil
}
