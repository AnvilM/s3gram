package service

import "time"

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

// PairLimits returns the send limits of the pairs that have sent or were asked about. It creates no limit state.
func (ctl *Control) PairLimits() []PairLimit {
	snapshot := ctl.reg.LimiterSnapshot()
	out := make([]PairLimit, 0, len(snapshot.Pairs))
	for _, p := range snapshot.Pairs {
		out = append(out, PairLimit{
			BotID:           p.Pair.BotID,
			ChatID:          p.Pair.ChatID,
			SendsLastMinute: p.SendsLastMinute,
			LimitPerMinute:  snapshot.LimitPerMinute,
			AvailableAt:     p.AvailableAt.UTC(),
		})
	}
	return out
}

// BotLimits returns the blocks of the bots that have sent or were asked about. It creates no limit state.
func (ctl *Control) BotLimits() []BotLimit {
	snapshot := ctl.reg.LimiterSnapshot()
	out := make([]BotLimit, 0, len(snapshot.Bots))
	for _, b := range snapshot.Bots {
		bot := BotLimit{BotID: b.BotID}
		if !b.BlockedUntil.IsZero() {
			until := b.BlockedUntil.UTC()
			bot.BlockedUntil = &until
		}
		out = append(out, bot)
	}
	return out
}
