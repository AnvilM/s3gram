// Package config loads the configuration of the application from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"s3gram/internal/blobstore/sealed"
	"s3gram/internal/platform/envcfg"
)

const (
	// hardMaxStoredFileBytes is the largest allowed stored file: a bot downloads files below 20 MB only.
	hardMaxStoredFileBytes = 19999999
	minChunkSize           = 1 << 20
	maxChunkSize           = 19 << 20
	// Lengths of the master key, of an access key id and of its secret.
	masterKeyLength   = 32
	accessKeyIDLength = 20
	secretLength      = 40
)

// Config is the configuration of the application.
type Config struct {
	envcfg.Common
	// HTTPListenAddr serves the health, auth and management routes.
	HTTPListenAddr string
	// S3ListenAddr serves the S3 protocol.
	S3ListenAddr      string
	ReadHeaderTimeout time.Duration
	// DatabaseURL is secret: it holds the database password.
	DatabaseURL string
	DBMaxConns  int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations bool
	// MasterKey is secret: 32 bytes decoded from standard base64. Every domain derives its own key from it.
	MasterKey []byte

	Telegram Telegram
	Storage  Storage
	S3       S3
	Auth     Auth
}

// Telegram is the configuration of the Bot API access and of the link checks.
type Telegram struct {
	APIBase              string
	BotMessagesPerSecond int
	ChatMinInterval      time.Duration
	PairMinInterval      time.Duration
	// PairMessagesPerMinute limits the messages of one bot in one chat.
	PairMessagesPerMinute int
	// ForwardBotSharePercent is the share of the rate of a bot that forwards may use, from 1 to 100.
	ForwardBotSharePercent int
	MaxAttempts            int
	RetryBaseDelay         time.Duration
	APITimeout             time.Duration
	TransferTimeout        time.Duration
	// RecheckMinInterval is the first delay of the check of a broken link, RecheckMaxInterval the longest one.
	RecheckMinInterval time.Duration
	RecheckMaxInterval time.Duration
}

// Storage is the configuration of stored files and blobs.
type Storage struct {
	// DataDir holds cache/ and tmp/.
	DataDir string
	// CacheMaxBytes limits the download cache; 0 disables it.
	CacheMaxBytes int64
	// MaxStoredFileBytes is the largest stored file; a larger upload is refused.
	MaxStoredFileBytes int64
	// ChunkSize is the plaintext size of a chunk.
	ChunkSize           int
	MaxConcurrentWrites int
	// PackMaxBlobBytes is the largest blob that is packed with others into one stored file; 0 disables packing.
	PackMaxBlobBytes int
	// ReplicateConcurrency is the number of groups the replicator repairs at the same time.
	ReplicateConcurrency int
	// PurgeBatch is the number of blobs one purge round clears.
	PurgeBatch int
	// MaxLimitWait is the longest total wait for send limits of one stored file, or of one chunk of a running read.
	MaxLimitWait time.Duration
}

// CacheDir is the directory of the download cache.
func (s Storage) CacheDir() string { return filepath.Join(s.DataDir, "cache") }

// TmpDir is the directory of spool and temporary files.
func (s Storage) TmpDir() string { return filepath.Join(s.DataDir, "tmp") }

// S3 is the configuration of the S3 protocol and of the catalog.
type S3 struct {
	// Region is the one region name that signatures must name and GetBucketLocation reports.
	Region string
	// BaseDomain enables virtual-host addressing (<bucket>.<BaseDomain>); empty means path-style only.
	BaseDomain string
	// MaxObjectBytes is the largest object a single put accepts.
	MaxObjectBytes int64
	// AdmissionMaxWait is the longest wait for a send limit with which an upload is accepted.
	AdmissionMaxWait time.Duration
	// IntentTTL is the age after which an upload intent is considered abandoned.
	IntentTTL time.Duration
	// MultipartTTL is the age after which an unfinished multipart upload is aborted.
	MultipartTTL time.Duration
}

// Auth is the configuration of the callers and their credentials.
type Auth struct {
	// MasterToken is the secret of the master caller kind.
	MasterToken string
	// RootAccessKeyID and RootSecretAccessKey are the credentials of the root access key created at first start.
	RootAccessKeyID     string
	RootSecretAccessKey string
	// MaxClockSkew bounds the difference between a request date and the clock.
	MaxClockSkew time.Duration
}

// Load reads the variables and validates them. It reports all errors at once and never quotes a secret.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:            r.Common(),
		HTTPListenAddr:    r.String("HTTP_LISTEN_ADDR"),
		S3ListenAddr:      r.String("S3_LISTEN_ADDR"),
		ReadHeaderTimeout: r.Duration("READ_HEADER_TIMEOUT"),
		DatabaseURL:       r.String("DATABASE_URL"),
		DBMaxConns:        r.Int("DB_MAX_CONNS"),
		RunMigrations:     r.Bool("RUN_MIGRATIONS"),
		Telegram: Telegram{
			APIBase:                strings.TrimRight(r.StringOr("TELEGRAM_API_BASE", "https://api.telegram.org"), "/"),
			BotMessagesPerSecond:   r.IntOr("TELEGRAM_BOT_MESSAGES_PER_SECOND", 20),
			ChatMinInterval:        r.DurationOr("TELEGRAM_CHAT_MIN_INTERVAL", time.Second),
			PairMinInterval:        r.DurationOr("TELEGRAM_PAIR_MIN_INTERVAL", 3*time.Second),
			PairMessagesPerMinute:  r.IntOr("TELEGRAM_PAIR_MESSAGES_PER_MINUTE", 20),
			ForwardBotSharePercent: r.IntOr("TELEGRAM_FORWARD_BOT_SHARE_PERCENT", 50),
			MaxAttempts:            r.IntOr("TELEGRAM_MAX_ATTEMPTS", 5),
			RetryBaseDelay:         r.DurationOr("TELEGRAM_RETRY_BASE_DELAY", 500*time.Millisecond),
			APITimeout:             r.DurationOr("TELEGRAM_API_TIMEOUT", 30*time.Second),
			TransferTimeout:        r.DurationOr("TELEGRAM_TRANSFER_TIMEOUT", 10*time.Minute),
			RecheckMinInterval:     r.DurationOr("TELEGRAM_RECHECK_MIN_INTERVAL", time.Minute),
			RecheckMaxInterval:     r.DurationOr("TELEGRAM_RECHECK_MAX_INTERVAL", 6*time.Hour),
		},
		Storage: Storage{
			DataDir:              r.StringOr("DATA_DIR", "/data"),
			CacheMaxBytes:        r.Int64Or("CACHE_MAX_BYTES", 536870912),
			MaxStoredFileBytes:   r.Int64Or("MAX_STORED_FILE_BYTES", 19990000),
			ChunkSize:            r.IntOr("CHUNK_SIZE", 16777216),
			MaxConcurrentWrites:  r.IntOr("MAX_CONCURRENT_WRITES", 4),
			PackMaxBlobBytes:     r.IntOr("PACK_MAX_BLOB_BYTES", 262144),
			ReplicateConcurrency: r.IntOr("REPLICATE_CONCURRENCY", 2),
			PurgeBatch:           r.IntOr("PURGE_BATCH", 100),
			MaxLimitWait:         r.DurationOr("MAX_LIMIT_WAIT", 5*time.Minute),
		},
		S3: S3{
			Region:           r.StringOr("S3_REGION", "us-east-1"),
			BaseDomain:       strings.TrimSpace(r.StringOr("S3_BASE_DOMAIN", "")),
			MaxObjectBytes:   r.Int64Or("S3_MAX_OBJECT_BYTES", 5368709120),
			AdmissionMaxWait: r.DurationOr("ADMISSION_MAX_WAIT", 10*time.Second),
			IntentTTL:        r.DurationOr("INTENT_TTL", 24*time.Hour),
			MultipartTTL:     r.DurationOr("MULTIPART_TTL", 168*time.Hour),
		},
		Auth: Auth{
			MasterToken:         r.String("MASTER_TOKEN"),
			RootAccessKeyID:     r.String("ROOT_ACCESS_KEY_ID"),
			RootSecretAccessKey: r.String("ROOT_SECRET_ACCESS_KEY"),
			MaxClockSkew:        r.DurationOr("S3_MAX_CLOCK_SKEW", 15*time.Minute),
		},
	}
	rawKey := r.String("MASTER_KEY")

	errs := []error{r.Err()}
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if c.DBMaxConns <= 0 {
		fail("DB_MAX_CONNS must be positive")
	}
	c.Telegram.validate(fail)
	c.Storage.validate(fail)
	c.S3.validate(fail)
	c.Auth.validate(fail)

	// A secret must not be left as the CHANGE_ME placeholder of an env example. The error names the variable,
	// never the value.
	for _, secret := range []struct{ name, value string }{
		{"DATABASE_URL", c.DatabaseURL},
		{"MASTER_KEY", rawKey},
		{"MASTER_TOKEN", c.Auth.MasterToken},
		{"ROOT_SECRET_ACCESS_KEY", c.Auth.RootSecretAccessKey},
	} {
		if strings.Contains(secret.value, "CHANGE_ME") {
			fail("%s contains CHANGE_ME", secret.name)
		}
	}
	if rawKey != "" && !strings.Contains(rawKey, "CHANGE_ME") {
		// INV BLB-7: the error names the variable, never the value.
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawKey))
		if err != nil || len(key) != masterKeyLength {
			fail("MASTER_KEY must be %d bytes in standard base64", masterKeyLength)
		}
		c.MasterKey = key
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (t Telegram) validate(fail func(string, ...any)) {
	if u, err := url.Parse(t.APIBase); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fail("TELEGRAM_API_BASE must be an http or https URL")
	}
	if t.BotMessagesPerSecond <= 0 {
		fail("TELEGRAM_BOT_MESSAGES_PER_SECOND must be positive")
	}
	if t.ChatMinInterval < 0 {
		fail("TELEGRAM_CHAT_MIN_INTERVAL must not be negative")
	}
	if t.PairMinInterval < 0 {
		fail("TELEGRAM_PAIR_MIN_INTERVAL must not be negative")
	}
	if t.PairMessagesPerMinute <= 0 {
		fail("TELEGRAM_PAIR_MESSAGES_PER_MINUTE must be positive")
	}
	if t.ForwardBotSharePercent < 1 || t.ForwardBotSharePercent > 100 {
		fail("TELEGRAM_FORWARD_BOT_SHARE_PERCENT must be between 1 and 100")
	}
	if t.MaxAttempts < 1 {
		fail("TELEGRAM_MAX_ATTEMPTS must be at least 1")
	}
	if t.RetryBaseDelay <= 0 {
		fail("TELEGRAM_RETRY_BASE_DELAY must be positive")
	}
	if t.APITimeout <= 0 {
		fail("TELEGRAM_API_TIMEOUT must be positive")
	}
	if t.TransferTimeout <= 0 {
		fail("TELEGRAM_TRANSFER_TIMEOUT must be positive")
	}
	if t.RecheckMinInterval <= 0 {
		fail("TELEGRAM_RECHECK_MIN_INTERVAL must be positive")
	}
	if t.RecheckMaxInterval < t.RecheckMinInterval {
		fail("TELEGRAM_RECHECK_MAX_INTERVAL must not be below TELEGRAM_RECHECK_MIN_INTERVAL")
	}
}

func (s Storage) validate(fail func(string, ...any)) {
	// INV TGP-2, BLB-1: a stored file stays below the 20,000,000 bytes a bot can download.
	if s.MaxStoredFileBytes <= 0 || s.MaxStoredFileBytes > hardMaxStoredFileBytes {
		fail("MAX_STORED_FILE_BYTES must be between 1 and %d", hardMaxStoredFileBytes)
	}
	if s.CacheMaxBytes < 0 {
		fail("CACHE_MAX_BYTES must not be negative")
	}
	if s.ChunkSize < minChunkSize || s.ChunkSize > maxChunkSize {
		fail("CHUNK_SIZE must be between %d and %d", minChunkSize, maxChunkSize)
	} else if sealed.StoredSize(int64(s.ChunkSize)) > s.MaxStoredFileBytes {
		fail("CHUNK_SIZE plus the header and tags exceeds MAX_STORED_FILE_BYTES")
	}
	if s.MaxConcurrentWrites <= 0 {
		fail("MAX_CONCURRENT_WRITES must be positive")
	}
	if s.PackMaxBlobBytes < 0 || s.PackMaxBlobBytes > s.ChunkSize {
		fail("PACK_MAX_BLOB_BYTES must be between 0 and CHUNK_SIZE")
	}
	if s.ReplicateConcurrency <= 0 {
		fail("REPLICATE_CONCURRENCY must be positive")
	}
	if s.PurgeBatch <= 0 {
		fail("PURGE_BATCH must be positive")
	}
	if s.MaxLimitWait <= 0 {
		fail("MAX_LIMIT_WAIT must be positive")
	}
}

func (s S3) validate(fail func(string, ...any)) {
	if strings.TrimSpace(s.Region) == "" || strings.ContainsAny(s.Region, " /\t") {
		fail("S3_REGION must be a region name without spaces or slashes")
	}
	if s.BaseDomain != "" && (s.BaseDomain != strings.ToLower(s.BaseDomain) ||
		strings.ContainsAny(s.BaseDomain, ":/ ") || strings.HasPrefix(s.BaseDomain, ".") || strings.HasSuffix(s.BaseDomain, ".")) {
		fail("S3_BASE_DOMAIN must be a lower-case host name without port, slashes or surrounding dots")
	}
	if s.MaxObjectBytes <= 0 {
		fail("S3_MAX_OBJECT_BYTES must be positive")
	}
	if s.AdmissionMaxWait < 0 {
		fail("ADMISSION_MAX_WAIT must not be negative")
	}
	if s.IntentTTL <= 0 {
		fail("INTENT_TTL must be positive")
	}
	if s.MultipartTTL <= 0 {
		fail("MULTIPART_TTL must be positive")
	}
}

func (a Auth) validate(fail func(string, ...any)) {
	if a.MaxClockSkew <= 0 {
		fail("S3_MAX_CLOCK_SKEW must be positive")
	}
	// An unset variable is reported by the reader.
	if a.MasterToken != "" && strings.TrimSpace(a.MasterToken) == "" {
		fail("MASTER_TOKEN must not be empty")
	}
	if a.RootAccessKeyID != "" && (len(a.RootAccessKeyID) != accessKeyIDLength || !isAlphanumeric(a.RootAccessKeyID)) {
		fail("ROOT_ACCESS_KEY_ID must be %d letters or digits", accessKeyIDLength)
	}
	if a.RootSecretAccessKey != "" &&
		(len(a.RootSecretAccessKey) != secretLength || strings.ContainsAny(a.RootSecretAccessKey, " \t\r\n")) {
		fail("ROOT_SECRET_ACCESS_KEY must be %d characters without whitespace", secretLength)
	}
}

func isAlphanumeric(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			return false
		}
	}
	return true
}
