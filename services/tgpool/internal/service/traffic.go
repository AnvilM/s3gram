package service

import (
	"strconv"
	"time"

	"project/tgpool/internal/driver/telegram"
	"project/tgpool/internal/platform/stats"
)

// The tables of counters; their columns are those of the migration.
var (
	// TGStats counts the Bot API attempts.
	TGStats = &stats.Table{
		Name:       "tg_stats",
		Dimensions: []stats.Dimension{{Name: "bot_id", Int: true}, {Name: "chat_id", Int: true}, {Name: "op"}, {Name: "outcome"}},
		Counters:   []string{"calls", "bytes", "retry_after_sum"},
		Latency:    true,
	}
	// LocalStats counts what tgpool does without asking Telegram, and the bytes it serves.
	LocalStats = &stats.Table{
		Name:       "tg_local_stats",
		Dimensions: []stats.Dimension{{Name: "event"}},
		Counters:   []string{"count", "bytes"},
	}
)

// Traffic records what the Telegram driver reports.
type Traffic struct{ recorder *stats.Recorder }

// NewTraffic creates a Traffic.
func NewTraffic(recorder *stats.Recorder) Traffic { return Traffic{recorder: recorder} }

// Attempt records one Bot API attempt.
func (t Traffic) Attempt(c telegram.Call) {
	// INV TGP-18: a record does no I/O and returns no error, here and for transfers and events.
	t.recorder.Record(TGStats, callEntry(c, 1, false))
}

// Transferred records the bytes of an attempt that was recorded before.
func (t Traffic) Transferred(c telegram.Call) {
	t.recorder.Record(TGStats, callEntry(c, 0, true))
}

// Event records something that tgpool does without asking Telegram, or the bytes it serves.
func (t Traffic) Event(event string, bytes int64) {
	t.recorder.Record(LocalStats, stats.Entry{Dimensions: []string{event}, Counters: []int64{1, bytes}})
}

func callEntry(c telegram.Call, calls int64, untimed bool) stats.Entry {
	return stats.Entry{
		Dimensions: []string{strconv.FormatInt(c.BotID, 10), strconv.FormatInt(c.ChatID, 10), c.Op, c.Outcome},
		Counters:   []int64{calls, c.Bytes, int64(c.RetryAfter / time.Second)},
		Latency:    c.Latency,
		Untimed:    untimed,
	}
}

// trafficMetrics are the series of the counters.
var trafficMetrics = map[string]stats.Metric{
	"calls":       {Table: TGStats, Column: "calls"},
	"bytes":       {Table: TGStats, Column: "bytes"},
	"retry_after": {Table: TGStats, Column: "retry_after_sum"},
	"latency":     {Table: TGStats, Latency: true},
	"events":      {Table: LocalStats, Column: "count"},
	"event_bytes": {Table: LocalStats, Column: "bytes"},
}
