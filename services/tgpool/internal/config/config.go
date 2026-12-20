// Package config loads the tgpool configuration from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"project/tgpool/internal/keys"
	"project/tgpool/internal/platform/envcfg"
	"project/tgpool/internal/registry"
)

// hardMaxFileBytes is the largest allowed stored file: a bot downloads files below 20 MB only.
const hardMaxFileBytes = 19999999

// Config is the tgpool configuration.
type Config struct {
	envcfg.Common
	ListenAddr        string
	ReadHeaderTimeout time.Duration
	// DatabaseURL is secret: it holds the database password.
	DatabaseURL string
	DBMaxConns  int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations bool
	// MasterKey is secret: 32 bytes decoded from standard base64. It seals the bot tokens of the registry.
	MasterKey []byte
	// DataDir holds cache/ and tmp/.
	DataDir string
	// MaxFileBytes is the largest stored file; a larger upload is refused.
	MaxFileBytes  int64
	TmpMaxAge     time.Duration
	SweepInterval time.Duration
	// CacheMaxBytes limits the download cache; 0 disables it.
	CacheMaxBytes int64
	// ProbeInterval is the time between probe rounds over the bots and links of the registry.
	ProbeInterval time.Duration
	// Bootstrap seeds an empty registry.
	Bootstrap Bootstrap
	Telegram  Telegram
}

// Bootstrap is the seed of an empty registry: the bots and chats of a first start or of a restore.
type Bootstrap struct {
	// Bots are the entries of TGPOOL_BOOTSTRAP_BOT_TOKENS.
	Bots []BootstrapBot
	// Chats are the entries of TGPOOL_BOOTSTRAP_CHATS.
	Chats []BootstrapChat
}

// BootstrapBot is a bot of the seed.
type BootstrapBot struct {
	// ID is the digits before the first colon of the token.
	ID int64
	// Token is secret.
	Token string
}

// BootstrapChat is a chat of the seed.
type BootstrapChat struct {
	// ID is the Telegram chat id.
	ID int64
	// Role is the role of the chat; see the registry model.
	Role string
}

// Telegram is the configuration of the Bot API access.
type Telegram struct {
	APIBase               string
	BotMessagesPerSecond  int
	ChatMinInterval       time.Duration
	PairMessagesPerMinute int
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

// Load reads TGPOOL_* and common variables and validates them. Its errors never quote a token or the master key.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:            r.Common(),
		ListenAddr:        r.String("TGPOOL_LISTEN_ADDR"),
		ReadHeaderTimeout: r.Duration("TGPOOL_READ_HEADER_TIMEOUT"),
		DatabaseURL:       r.String("TGPOOL_DATABASE_URL"),
		DBMaxConns:        r.Int("TGPOOL_DB_MAX_CONNS"),
		RunMigrations:     r.Bool("TGPOOL_RUN_MIGRATIONS"),
		DataDir:           r.StringOr("TGPOOL_DATA_DIR", "/data"),
		MaxFileBytes:      r.Int64Or("TGPOOL_MAX_FILE_BYTES", 19990000),
		TmpMaxAge:         r.DurationOr("TGPOOL_TMP_MAX_AGE", time.Hour),
		SweepInterval:     r.DurationOr("TGPOOL_SWEEP_INTERVAL", 10*time.Minute),
		CacheMaxBytes:     r.Int64Or("TGPOOL_CACHE_MAX_BYTES", 536870912),
		ProbeInterval:     r.DurationOr("TGPOOL_PROBE_INTERVAL", time.Minute),
	}
	masterKey := r.String("TGPOOL_MASTER_KEY")
	var bootstrapErrs, telegramErrs []error
	c.Bootstrap, bootstrapErrs = loadBootstrap(r)
	c.Telegram, telegramErrs = loadTelegram(r)
	errs := append([]error{}, bootstrapErrs...)
	errs = append(errs, telegramErrs...)
	errs = append(errs, r.Err())

	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("TGPOOL_DB_MAX_CONNS must be positive"))
	}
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
	if c.ProbeInterval <= 0 {
		errs = append(errs, errors.New("TGPOOL_PROBE_INTERVAL must be positive"))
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

// loadBootstrap reads the seed variables. Its errors never quote a token.
// A token that still holds the CHANGE_ME placeholder is an error.
func loadBootstrap(r *envcfg.Reader) (Bootstrap, []error) {
	var b Bootstrap
	var errs []error

	seenBots := make(map[int64]bool)
	for i, token := range splitList(r.StringOr("TGPOOL_BOOTSTRAP_BOT_TOKENS", "")) {
		if strings.Contains(token, "CHANGE_ME") {
			errs = append(errs, fmt.Errorf("TGPOOL_BOOTSTRAP_BOT_TOKENS entry %d contains CHANGE_ME", i+1))
			continue
		}
		id, ok := registry.BotID(token)
		if !ok {
			errs = append(errs, fmt.Errorf("TGPOOL_BOOTSTRAP_BOT_TOKENS entry %d: expected <bot id>:<secret>", i+1))
			continue
		}
		if seenBots[id] {
			errs = append(errs, fmt.Errorf("TGPOOL_BOOTSTRAP_BOT_TOKENS entry %d: duplicate bot id %d", i+1, id))
			continue
		}
		seenBots[id] = true
		b.Bots = append(b.Bots, BootstrapBot{ID: id, Token: token})
	}

	seenChats := make(map[int64]bool)
	for i, item := range splitList(r.StringOr("TGPOOL_BOOTSTRAP_CHATS", "")) {
		idText, role, ok := strings.Cut(item, ":")
		id, err := strconv.ParseInt(strings.TrimSpace(idText), 10, 64)
		role = strings.TrimSpace(role)
		if !ok || err != nil || id == 0 || !registry.ValidRole(role) {
			errs = append(errs, fmt.Errorf("TGPOOL_BOOTSTRAP_CHATS entry %d: expected <chat id>:<role> with a non-zero id and a valid role", i+1))
			continue
		}
		if seenChats[id] {
			errs = append(errs, fmt.Errorf("TGPOOL_BOOTSTRAP_CHATS entry %d: duplicate chat id %d", i+1, id))
			continue
		}
		seenChats[id] = true
		b.Chats = append(b.Chats, BootstrapChat{ID: id, Role: role})
	}
	return b, errs
}

// loadTelegram reads the Telegram variables.
func loadTelegram(r *envcfg.Reader) (Telegram, []error) {
	t := Telegram{
		APIBase:               strings.TrimRight(r.StringOr("TGPOOL_API_BASE", "https://api.telegram.org"), "/"),
		BotMessagesPerSecond:  r.IntOr("TGPOOL_BOT_MESSAGES_PER_SECOND", 20),
		ChatMinInterval:       r.DurationOr("TGPOOL_CHAT_MIN_INTERVAL", time.Second),
		PairMessagesPerMinute: r.IntOr("TGPOOL_PAIR_MESSAGES_PER_MINUTE", 20),
		MaxAttempts:           r.IntOr("TGPOOL_MAX_ATTEMPTS", 5),
		RetryBaseDelay:        r.DurationOr("TGPOOL_RETRY_BASE_DELAY", 500*time.Millisecond),
		RetryAfterMax:         r.DurationOr("TGPOOL_RETRY_AFTER_MAX", 120*time.Second),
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
	if t.PairMessagesPerMinute <= 0 {
		errs = append(errs, errors.New("TGPOOL_PAIR_MESSAGES_PER_MINUTE must be positive"))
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

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
