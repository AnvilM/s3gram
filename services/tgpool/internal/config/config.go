// Package config loads the tgpool configuration from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"project/tgpool/internal/keys"
	"project/tgpool/internal/platform/envcfg"
	"project/tgpool/internal/platform/stats"
)

// hardMaxFileBytes is the largest allowed stored file: a bot downloads files below 20 MB only.
const hardMaxFileBytes = 19999999

// Config is the tgpool configuration.
type Config struct {
	envcfg.Common
	ListenAddr        string
	ReadHeaderTimeout time.Duration
	// DatabaseURL is secret: it holds the database password.
	DatabaseURL       string
	// RedisURL is the address of Redis, which carries the event streams between services and the wake-up signals.
	RedisURL          string
	DBMaxConns        int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations     bool
	// MasterKey is secret: 32 bytes decoded from standard base64. It seals the bot tokens of the registry.
	MasterKey         []byte
	// DataDir holds cache/ and tmp/.
	DataDir           string
	// MaxFileBytes is the largest stored file; a larger upload is refused.
	MaxFileBytes      int64
	// CacheMaxBytes limits the download cache; 0 disables it.
	CacheMaxBytes     int64
	Telegram          Telegram

	// RecheckMinInterval is the first delay of the check of a broken link, RecheckMaxInterval the longest one.
	RecheckMinInterval time.Duration
	RecheckMaxInterval time.Duration

	// Stats configures the flushing and the retention of the counters.
	Stats stats.Options
}

// Telegram is the configuration of the Bot API access.
type Telegram struct {
	APIBase               string
	BotMessagesPerSecond  int
	PairMinInterval       time.Duration
	ChatMinInterval       time.Duration
	PairMessagesPerMinute int
	// ForwardBotSharePercent is the share of the rate of a bot that forwards may use, from 1 to 100.
	ForwardBotSharePercent int
	MaxAttempts           int
	RetryBaseDelay        time.Duration
	APITimeout            time.Duration
	TransferTimeout       time.Duration
}

// CacheDir is the directory of the download cache.
func (c Config) CacheDir() string { return filepath.Join(c.DataDir, "cache") }

// TmpDir is the directory of spool and temporary files.
func (c Config) TmpDir() string { return filepath.Join(c.DataDir, "tmp") }

// Load reads TGPOOL_* and common variables and validates them. Its errors never quote a token or the master key.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:            r.Common(),
		ListenAddr:        r.String("TGPOOL_LISTEN_ADDR"),
		ReadHeaderTimeout: r.Duration("TGPOOL_READ_HEADER_TIMEOUT"),
		DatabaseURL:       r.String("TGPOOL_DATABASE_URL"),
		RedisURL:          r.String("TGPOOL_REDIS_URL"),
		DBMaxConns:        r.Int("TGPOOL_DB_MAX_CONNS"),
		RunMigrations:     r.Bool("TGPOOL_RUN_MIGRATIONS"),
		DataDir:           r.StringOr("TGPOOL_DATA_DIR", "/data"),
		MaxFileBytes:      r.Int64Or("TGPOOL_MAX_FILE_BYTES", 19990000),
		CacheMaxBytes:     r.Int64Or("TGPOOL_CACHE_MAX_BYTES", 536870912),
		Stats:             stats.LoadOptions(r, "TGPOOL"),

		RecheckMinInterval: r.DurationOr("TGPOOL_RECHECK_MIN_INTERVAL", time.Minute),
		RecheckMaxInterval: r.DurationOr("TGPOOL_RECHECK_MAX_INTERVAL", 6*time.Hour),
	}
	masterKey := r.String("TGPOOL_MASTER_KEY")
	var telegramErrs []error
	c.Telegram, telegramErrs = loadTelegram(r)
	errs := append([]error{}, telegramErrs...)
	errs = append(errs, r.Err())

	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("TGPOOL_DB_MAX_CONNS must be positive"))
	}
	// INV TGP-2: the stored file limit stays below the 20,000,000 bytes a bot can download.
	if c.MaxFileBytes <= 0 || c.MaxFileBytes > hardMaxFileBytes {
		errs = append(errs, fmt.Errorf("TGPOOL_MAX_FILE_BYTES must be between 1 and %d", hardMaxFileBytes))
	}
	if c.CacheMaxBytes < 0 {
		errs = append(errs, errors.New("TGPOOL_CACHE_MAX_BYTES must not be negative"))
	}

	if c.RecheckMinInterval <= 0 {
		errs = append(errs, errors.New("TGPOOL_RECHECK_MIN_INTERVAL must be positive"))
	}
	if c.RecheckMaxInterval < c.RecheckMinInterval {
		errs = append(errs, errors.New("TGPOOL_RECHECK_MAX_INTERVAL must not be below TGPOOL_RECHECK_MIN_INTERVAL"))
	}

	if err := c.Stats.Validate("TGPOOL"); err != nil {
		errs = append(errs, err)
	}

	// A secret must not be left as the CHANGE_ME placeholder of an env example.
	if strings.Contains(c.DatabaseURL, "CHANGE_ME") {
		errs = append(errs, errors.New("TGPOOL_DATABASE_URL contains CHANGE_ME"))
	}
	switch {
	case strings.Contains(masterKey, "CHANGE_ME"):
		errs = append(errs, errors.New("TGPOOL_MASTER_KEY contains CHANGE_ME"))
	case masterKey != "":
		// The error names the variable, never the value.
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(masterKey))
		if err != nil || len(key) != keys.MasterKeySize {
			errs = append(errs, fmt.Errorf("TGPOOL_MASTER_KEY must be %d bytes in standard base64", keys.MasterKeySize))
		}
		c.MasterKey = key
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

// loadTelegram reads the Telegram variables.
func loadTelegram(r *envcfg.Reader) (Telegram, []error) {
	t := Telegram{
		APIBase:               strings.TrimRight(r.StringOr("TGPOOL_API_BASE", "https://api.telegram.org"), "/"),
		BotMessagesPerSecond:  r.IntOr("TGPOOL_BOT_MESSAGES_PER_SECOND", 20),
		ChatMinInterval:       r.DurationOr("TGPOOL_CHAT_MIN_INTERVAL", time.Second),
		PairMessagesPerMinute: r.IntOr("TGPOOL_PAIR_MESSAGES_PER_MINUTE", 20),
		PairMinInterval:       r.DurationOr("TGPOOL_PAIR_MIN_INTERVAL", 3*time.Second),
		ForwardBotSharePercent: r.IntOr("TGPOOL_FORWARD_BOT_SHARE_PERCENT", 50),
		MaxAttempts:           r.IntOr("TGPOOL_MAX_ATTEMPTS", 5),
		RetryBaseDelay:        r.DurationOr("TGPOOL_RETRY_BASE_DELAY", 500*time.Millisecond),
		APITimeout:            r.DurationOr("TGPOOL_API_TIMEOUT", 30*time.Second),
		TransferTimeout:       r.DurationOr("TGPOOL_TRANSFER_TIMEOUT", 10*time.Minute),
	}
	var errs []error
	if u, err := url.Parse(t.APIBase); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("TGPOOL_API_BASE must be an http or https URL"))
	}
	if t.BotMessagesPerSecond <= 0 {
		errs = append(errs, errors.New("TGPOOL_BOT_MESSAGES_PER_SECOND must be positive"))
	}
	if t.ChatMinInterval < 0 {
		errs = append(errs, errors.New("TGPOOL_CHAT_MIN_INTERVAL must not be negative"))
	}
	if t.PairMinInterval < 0 {
		errs = append(errs, errors.New("TGPOOL_PAIR_MIN_INTERVAL must not be negative"))
	}
	if t.PairMessagesPerMinute <= 0 {
		errs = append(errs, errors.New("TGPOOL_PAIR_MESSAGES_PER_MINUTE must be positive"))
	}
	if t.ForwardBotSharePercent < 1 || t.ForwardBotSharePercent > 100 {
		errs = append(errs, errors.New("TGPOOL_FORWARD_BOT_SHARE_PERCENT must be between 1 and 100"))
	}
	if t.MaxAttempts < 1 {
		errs = append(errs, errors.New("TGPOOL_MAX_ATTEMPTS must be at least 1"))
	}
	if t.RetryBaseDelay <= 0 {
		errs = append(errs, errors.New("TGPOOL_RETRY_BASE_DELAY must be positive"))
	}
	if t.APITimeout <= 0 {
		errs = append(errs, errors.New("TGPOOL_API_TIMEOUT must be positive"))
	}
	if t.TransferTimeout <= 0 {
		errs = append(errs, errors.New("TGPOOL_TRANSFER_TIMEOUT must be positive"))
	}
	return t, errs
}
