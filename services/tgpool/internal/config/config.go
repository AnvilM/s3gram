// Package config loads the tgpool configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"project/tgpool/internal/platform/envcfg"
)

// hardMaxFileBytes is the largest allowed stored file: a bot downloads files below 20 MB only.
const hardMaxFileBytes = 19999999

// Config is the tgpool configuration.
type Config struct {
	envcfg.Common
	ListenAddr        string
	ReadHeaderTimeout time.Duration
	// DataDir holds cache/ and tmp/.
	DataDir string
	// MaxFileBytes is the largest stored file; a larger upload is refused.
	MaxFileBytes  int64
	TmpMaxAge     time.Duration
	SweepInterval time.Duration
	// CacheMaxBytes limits the download cache; 0 disables it.
	CacheMaxBytes int64
	Telegram      Telegram
}

// Telegram is the configuration of the Bot API access.
type Telegram struct {
	APIBase string
	// BotTokens is secret. BotIDs[i] is the id of BotTokens[i].
	BotTokens []string
	BotIDs    []int64
	DataChats []int64
	// ControlChat receives control documents; ControlBotID defaults to the first bot.
	ControlChat           int64
	ControlBotID          int64
	BotMessagesPerSecond  int
	ChatMinInterval       time.Duration
	ChatMessagesPerMinute int
	MaxAttempts           int
	RetryBaseDelay        time.Duration
	RetryAfterMax         time.Duration
	APITimeout            time.Duration
	TransferTimeout       time.Duration
}

// CacheDir is the directory of the download cache.
func (c Config) CacheDir() string { return filepath.Join(c.DataDir, "cache") }

// TmpDir is the directory of spool and temporary files.
func (c Config) TmpDir() string { return filepath.Join(c.DataDir, "tmp") }

// Load reads TGPOOL_* and common variables and validates them.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:            r.Common(),
		ListenAddr:        r.String("TGPOOL_LISTEN_ADDR"),
		ReadHeaderTimeout: r.Duration("TGPOOL_READ_HEADER_TIMEOUT"),
		DataDir:           r.StringOr("TGPOOL_DATA_DIR", "/data"),
		MaxFileBytes:      r.Int64Or("TGPOOL_MAX_FILE_BYTES", 19990000),
		TmpMaxAge:         r.DurationOr("TGPOOL_TMP_MAX_AGE", time.Hour),
		SweepInterval:     r.DurationOr("TGPOOL_SWEEP_INTERVAL", 10*time.Minute),
		CacheMaxBytes:     r.Int64Or("TGPOOL_CACHE_MAX_BYTES", 536870912),
	}
	var tgErrs []error
	c.Telegram, tgErrs = loadTelegram(r)
	errs := append([]error{}, tgErrs...)
	errs = append(errs, r.Err())

	// INV TGP-2: the stored file limit stays below the 20,000,000 bytes a bot can download.
	if c.MaxFileBytes <= 0 || c.MaxFileBytes > hardMaxFileBytes {
		errs = append(errs, fmt.Errorf("TGPOOL_MAX_FILE_BYTES must be between 1 and %d", hardMaxFileBytes))
	}
	if c.TmpMaxAge <= 0 {
		errs = append(errs, errors.New("TGPOOL_TMP_MAX_AGE must be positive"))
	}
	if c.SweepInterval <= 0 {
		errs = append(errs, errors.New("TGPOOL_SWEEP_INTERVAL must be positive"))
	}
	if c.CacheMaxBytes < 0 {
		errs = append(errs, errors.New("TGPOOL_CACHE_MAX_BYTES must not be negative"))
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

// loadTelegram reads the Telegram variables. Its errors never quote a token.
// A token that still holds the CHANGE_ME placeholder is an error.
func loadTelegram(r *envcfg.Reader) (Telegram, []error) {
	t := Telegram{
		APIBase:               strings.TrimRight(r.StringOr("TGPOOL_API_BASE", "https://api.telegram.org"), "/"),
		BotMessagesPerSecond:  r.IntOr("TGPOOL_BOT_MESSAGES_PER_SECOND", 20),
		ChatMinInterval:       r.DurationOr("TGPOOL_CHAT_MIN_INTERVAL", time.Second),
		ChatMessagesPerMinute: r.IntOr("TGPOOL_CHAT_MESSAGES_PER_MINUTE", 20),
		MaxAttempts:           r.IntOr("TGPOOL_MAX_ATTEMPTS", 5),
		RetryBaseDelay:        r.DurationOr("TGPOOL_RETRY_BASE_DELAY", 500*time.Millisecond),
		RetryAfterMax:         r.DurationOr("TGPOOL_RETRY_AFTER_MAX", 120*time.Second),
		APITimeout:            r.DurationOr("TGPOOL_API_TIMEOUT", 30*time.Second),
		TransferTimeout:       r.DurationOr("TGPOOL_TRANSFER_TIMEOUT", 10*time.Minute),
		ControlBotID:          r.Int64Or("TGPOOL_CONTROL_BOT_ID", 0),
	}
	var errs []error

	if u, err := url.Parse(t.APIBase); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("TGPOOL_API_BASE must be an http or https URL"))
	}

	tokens := splitList(r.String("TGPOOL_BOT_TOKENS"))
	seen := make(map[int64]bool)
	for i, tok := range tokens {
		if strings.Contains(tok, "CHANGE_ME") {
			errs = append(errs, fmt.Errorf("TGPOOL_BOT_TOKENS entry %d contains CHANGE_ME", i+1))
			continue
		}
		id, ok := botID(tok)
		if !ok {
			errs = append(errs, fmt.Errorf("TGPOOL_BOT_TOKENS entry %d: expected <bot id>:<secret>", i+1))
			continue
		}
		if seen[id] {
			errs = append(errs, fmt.Errorf("TGPOOL_BOT_TOKENS entry %d: duplicate bot id %d", i+1, id))
			continue
		}
		seen[id] = true
		t.BotTokens = append(t.BotTokens, tok)
		t.BotIDs = append(t.BotIDs, id)
	}
	if len(tokens) == 0 {
		errs = append(errs, errors.New("TGPOOL_BOT_TOKENS must list at least one bot"))
	}

	chats, chatErrs := parseInt64List("TGPOOL_DATA_CHATS", splitList(r.String("TGPOOL_DATA_CHATS")))
	errs = append(errs, chatErrs...)
	if len(chats) == 0 {
		errs = append(errs, errors.New("TGPOOL_DATA_CHATS must list at least one chat id"))
	}
	t.DataChats = chats

	controlRaw := r.String("TGPOOL_CONTROL_CHAT")
	control, err := strconv.ParseInt(strings.TrimSpace(controlRaw), 10, 64)
	if controlRaw != "" && (err != nil || control == 0) {
		errs = append(errs, errors.New("TGPOOL_CONTROL_CHAT must be a non-zero integer chat id"))
	}
	t.ControlChat = control

	if t.ControlBotID == 0 && len(t.BotIDs) > 0 {
		t.ControlBotID = t.BotIDs[0]
	}
	if t.ControlBotID != 0 && !seen[t.ControlBotID] {
		errs = append(errs, errors.New("TGPOOL_CONTROL_BOT_ID is not the id of a configured bot"))
	}

	if t.BotMessagesPerSecond <= 0 {
		errs = append(errs, errors.New("TGPOOL_BOT_MESSAGES_PER_SECOND must be positive"))
	}
	if t.ChatMinInterval < 0 {
		errs = append(errs, errors.New("TGPOOL_CHAT_MIN_INTERVAL must not be negative"))
	}
	if t.ChatMessagesPerMinute <= 0 {
		errs = append(errs, errors.New("TGPOOL_CHAT_MESSAGES_PER_MINUTE must be positive"))
	}
	if t.MaxAttempts < 1 {
		errs = append(errs, errors.New("TGPOOL_MAX_ATTEMPTS must be at least 1"))
	}
	if t.RetryBaseDelay <= 0 {
		errs = append(errs, errors.New("TGPOOL_RETRY_BASE_DELAY must be positive"))
	}
	if t.RetryAfterMax <= 0 {
		errs = append(errs, errors.New("TGPOOL_RETRY_AFTER_MAX must be positive"))
	}
	if t.APITimeout <= 0 {
		errs = append(errs, errors.New("TGPOOL_API_TIMEOUT must be positive"))
	}
	if t.TransferTimeout <= 0 {
		errs = append(errs, errors.New("TGPOOL_TRANSFER_TIMEOUT must be positive"))
	}
	return t, errs
}

// botID returns the bot id of a token: the digits before the first colon.
func botID(token string) (int64, bool) {
	head, _, ok := strings.Cut(token, ":")
	if !ok || head == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(head, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseInt64List(name string, items []string) ([]int64, []error) {
	var out []int64
	var errs []error
	for i, it := range items {
		v, err := strconv.ParseInt(it, 10, 64)
		if err != nil || v == 0 {
			errs = append(errs, fmt.Errorf("%s entry %d: expected a non-zero integer", name, i+1))
			continue
		}
		out = append(out, v)
	}
	return out, errs
}
