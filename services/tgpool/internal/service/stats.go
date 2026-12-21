package service

import (
	"cmp"
	"context"
	"slices"
	"time"

	"project/tgpool/internal/cache"
	"project/tgpool/internal/platform/stats"
	"project/tgpool/internal/registry"
	"project/tgpool/internal/repo"
)

// CacheStats reads the use of the download cache.
type CacheStats interface {
	CacheStats() (cache.Stats, error)
}

// Stats answers the statistics about the data that tgpool owns. It only reads.
type Stats struct {
	repo     *repo.Repo
	reg      *registry.Registry
	cache    CacheStats
	recorder *stats.Recorder
}

// NewStats creates a Stats.
func NewStats(r *repo.Repo, reg *registry.Registry, cache CacheStats, recorder *stats.Recorder) *Stats {
	return &Stats{repo: r, reg: reg, cache: cache, recorder: recorder}
}

// Series returns the history of a metric: of a sampled gauge, or of a counter of traffic.
func (s *Stats) Series(ctx context.Context, q stats.Query) (stats.Answer, error) {
	if slices.Contains(SnapshotMetrics, q.Metric) {
		return s.repo.Snapshots(ctx, q)
	}
	return s.repo.Series(ctx, trafficMetrics, q)
}

// PoolStats is the current state of the pool.
type PoolStats struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Bots and Chats count the registered entities.
	Bots        []BotCount   `json:"bots"`
	Chats       []ChatCount  `json:"chats"`
	Links       LinkStats    `json:"links"`
	Deletes     DeleteStats  `json:"deletes"`
	EventOutbox QueueStats   `json:"event_outbox"`
	Limiter     LimiterStats `json:"limiter"`
	Cache       CacheUse     `json:"cache"`
	// DroppedRecords counts the records of traffic that were dropped since the start of the process.
	DroppedRecords int64 `json:"dropped_records"`
}

// BotCount is the number of bots with one health.
type BotCount struct {
	Health string `json:"health"`
	Count  int64  `json:"count"`
}

// ChatCount is the number of chats with one type and health.
type ChatCount struct {
	Type   string `json:"type"`
	Health string `json:"health"`
	Count  int64  `json:"count"`
}

// LinkStats counts the links.
type LinkStats struct {
	Counts []LinkCount `json:"counts"`
	// OldestCheckedAt is the oldest time of a check among the links that were checked; null when none was.
	OldestCheckedAt *time.Time `json:"oldest_checked_at"`
}

// LinkCount is the number of links with one health and rights.
type LinkCount struct {
	Health    string `json:"health"`
	CanPost   bool   `json:"can_post"`
	CanDelete bool   `json:"can_delete"`
	Count     int64  `json:"count"`
}

// DeleteStats describes the queue of accepted deletions.
type DeleteStats struct {
	ByState map[string]int64 `json:"by_state"`
	// OldestAgeSeconds is the age of the oldest row; null when the queue is empty.
	OldestAgeSeconds *float64     `json:"oldest_age_seconds"`
	Attempts         int64        `json:"attempts"`
	TopErrors        []ErrorCount `json:"top_errors"`
}

// ErrorCount is how many rows of the deletion queue carry one last error.
type ErrorCount struct {
	Error string `json:"error"`
	Count int64  `json:"count"`
}

// QueueStats is the size of a queue and the age of its oldest row.
type QueueStats struct {
	Rows int64 `json:"rows"`
	// OldestAgeSeconds is null when the queue is empty.
	OldestAgeSeconds *float64 `json:"oldest_age_seconds"`
}

// LimiterStats is the state of the send limits, for the bots and pairs that have sent or were asked about.
type LimiterStats struct {
	ForwardSharePercent int         `json:"forward_share_percent"`
	Pairs               []PairLimit `json:"pairs"`
	Bots                []BotLimit  `json:"bots"`
}

// PairLimit is the state of the send limits of one (bot, chat) pair.
type PairLimit struct {
	BotID           int64     `json:"bot_id"`
	ChatID          int64     `json:"chat_id"`
	SendsLastMinute int       `json:"sends_last_minute"`
	LimitPerMinute  int       `json:"limit_per_minute"`
	AvailableAt     time.Time `json:"available_at"`
}

// BotLimit is the block of one bot.
type BotLimit struct {
	BotID int64 `json:"bot_id"`
	// BlockedUntil is null when the bot is not blocked.
	BlockedUntil *time.Time `json:"blocked_until"`
}

// CacheUse is the use of the download cache.
type CacheUse struct {
	UsedBytes         int64 `json:"used_bytes"`
	MaxBytes          int64 `json:"max_bytes"`
	Files             int   `json:"files"`
	DownloadsInFlight int   `json:"downloads_in_flight"`
}

// DeleteItem is one row of the deletion queue.
type DeleteItem struct {
	ID            int64     `json:"id"`
	BotID         int64     `json:"bot_id"`
	ChatID        int64     `json:"chat_id"`
	MessageID     int64     `json:"message_id"`
	State         string    `json:"state"`
	Attempts      int       `json:"attempts"`
	NextAttemptAt time.Time `json:"next_attempt_at"`
	LastError     string    `json:"last_error"`
	CreatedAt     time.Time `json:"created_at"`
}

// Pool returns the current state of the pool.
func (s *Stats) Pool(ctx context.Context) (PoolStats, error) {
	deletes, err := s.repo.DeleteStats(ctx)
	if err != nil {
		return PoolStats{}, err
	}
	outbox, err := s.repo.EventOutboxStats(ctx)
	if err != nil {
		return PoolStats{}, err
	}
	used, err := s.cache.CacheStats()
	if err != nil {
		return PoolStats{}, err
	}
	view := s.reg.Load()
	out := PoolStats{
		GeneratedAt:    time.Now().UTC(),
		DroppedRecords: s.recorder.Dropped(),
		Bots:        botCounts(view.Bots()),
		Chats:       chatCounts(view.Chats()),
		Links:       linkStats(view.Links()),
		Deletes: DeleteStats{
			ByState:          map[string]int64{repo.DeletePending: 0, repo.DeleteParked: 0, repo.DeleteFailed: 0},
			OldestAgeSeconds: deletes.Age.OldestSeconds,
			Attempts:         deletes.Attempts,
			TopErrors:        make([]ErrorCount, 0, len(deletes.TopErrors)),
		},
		EventOutbox: QueueStats{Rows: outbox.Rows, OldestAgeSeconds: outbox.OldestSeconds},
		Limiter:     limiterStats(s.reg),
		Cache: CacheUse{
			UsedBytes:         used.UsedBytes,
			MaxBytes:          used.MaxBytes,
			Files:             used.Files,
			DownloadsInFlight: used.DownloadsInFlight,
		},
	}
	for state, count := range deletes.ByState {
		out.Deletes.ByState[state] = count
	}
	for _, e := range deletes.TopErrors {
		out.Deletes.TopErrors = append(out.Deletes.TopErrors, ErrorCount{Error: e.Error, Count: e.Count})
	}
	return out, nil
}

// Deletes returns up to limit rows of the deletion queue in one state whose id is above after. next is the value
// of after for the next page; 0 on the last page.
func (s *Stats) Deletes(ctx context.Context, state string, after int64, limit int) (items []DeleteItem, next int64, err error) {
	rows, err := s.repo.ListDeletes(ctx, state, after, limit+1)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1].ID
	}
	items = make([]DeleteItem, 0, len(rows))
	for _, d := range rows {
		items = append(items, DeleteItem{
			ID:            d.ID,
			BotID:         d.BotID,
			ChatID:        d.ChatID,
			MessageID:     d.MessageID,
			State:         d.State,
			Attempts:      d.Attempts,
			NextAttemptAt: d.NextAttemptAt,
			LastError:     d.LastError,
			CreatedAt:     d.CreatedAt,
		})
	}
	return items, next, nil
}

func botCounts(bots []registry.Bot) []BotCount {
	counts := map[BotCount]int64{}
	for _, b := range bots {
		counts[BotCount{Health: b.Health}]++
	}
	out := make([]BotCount, 0, len(counts))
	for key, n := range counts {
		key.Count = n
		out = append(out, key)
	}
	slices.SortFunc(out, func(a, b BotCount) int { return cmp.Compare(a.Health, b.Health) })
	return out
}

func chatCounts(chats []registry.Chat) []ChatCount {
	counts := map[ChatCount]int64{}
	for _, c := range chats {
		counts[ChatCount{Type: c.Type, Health: c.Health}]++
	}
	out := make([]ChatCount, 0, len(counts))
	for key, n := range counts {
		key.Count = n
		out = append(out, key)
	}
	slices.SortFunc(out, func(a, b ChatCount) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Health, b.Health))
	})
	return out
}

func linkStats(links []registry.Link) LinkStats {
	counts := map[LinkCount]int64{}
	var oldest *time.Time
	for _, l := range links {
		counts[LinkCount{Health: l.Health, CanPost: l.CanPost, CanDelete: l.CanDelete}]++
		if l.CheckedAt != nil && (oldest == nil || l.CheckedAt.Before(*oldest)) {
			oldest = l.CheckedAt
		}
	}
	out := make([]LinkCount, 0, len(counts))
	for key, n := range counts {
		key.Count = n
		out = append(out, key)
	}
	slices.SortFunc(out, func(a, b LinkCount) int {
		return cmp.Or(cmp.Compare(a.Health, b.Health), compareBool(a.CanPost, b.CanPost), compareBool(a.CanDelete, b.CanDelete))
	})
	return LinkStats{Counts: out, OldestCheckedAt: oldest}
}

// compareBool orders false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

func limiterStats(reg *registry.Registry) LimiterStats {
	snapshot := reg.LimiterSnapshot()
	out := LimiterStats{
		ForwardSharePercent: snapshot.ForwardSharePercent,
		Pairs:               make([]PairLimit, 0, len(snapshot.Pairs)),
		Bots:                make([]BotLimit, 0, len(snapshot.Bots)),
	}
	for _, p := range snapshot.Pairs {
		out.Pairs = append(out.Pairs, PairLimit{
			BotID:           p.Pair.BotID,
			ChatID:          p.Pair.ChatID,
			SendsLastMinute: p.SendsLastMinute,
			LimitPerMinute:  snapshot.LimitPerMinute,
			AvailableAt:     p.AvailableAt.UTC(),
		})
	}
	for _, b := range snapshot.Bots {
		bot := BotLimit{BotID: b.BotID}
		if !b.BlockedUntil.IsZero() {
			until := b.BlockedUntil.UTC()
			bot.BlockedUntil = &until
		}
		out.Bots = append(out.Bots, bot)
	}
	return out
}
