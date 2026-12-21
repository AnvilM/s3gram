// Package config loads the s3 service configuration from the environment.
package config

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"project/s3/internal/platform/envcfg"
	"project/s3/internal/platform/stats"
)

// Config is the s3 service configuration.
type Config struct {
	envcfg.Common
	ListenAddr        string
	// CtlListenAddr is the address of the server of the management routes.
	CtlListenAddr     string
	DatabaseURL       string
	// RedisURL is the address of Redis, which carries the event streams between services and the wake-up signals.
	RedisURL          string
	DBMaxConns        int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations     bool
	ReadHeaderTimeout time.Duration
	// BlobstoreURL is the base URL of blobstore.
	BlobstoreURL      string
	// UpstreamTimeout bounds calls without large bodies; IdleTimeout bounds the time in which a stream makes no progress.
	UpstreamTimeout   time.Duration
	IdleTimeout       time.Duration
	// AdmissionMaxWait is the longest wait for a send limit with which an upload is accepted.
	AdmissionMaxWait  time.Duration
	// Region is the one region name that GetBucketLocation reports.
	Region            string
	// BaseDomain enables virtual-host addressing (<bucket>.<BaseDomain>); empty means path-style only.
	BaseDomain        string
	// MaxObjectBytes is the largest object a single put accepts.
	MaxObjectBytes    int64
	// IntentTTL is the age after which an upload intent is considered abandoned.
	IntentTTL         time.Duration
	// MultipartTTL is the age after which an unfinished multipart upload is aborted.
	MultipartTTL      time.Duration
	// OutboxBatch is the number of rows the outbox worker takes per round.
	OutboxBatch       int

	// Stats configures the flushing and the retention of the counters.
	Stats stats.Options
}

// Load reads S3_* and common variables and validates them.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:            r.Common(),
		ListenAddr:        r.String("S3_LISTEN_ADDR"),
		CtlListenAddr:     r.String("S3_CTL_LISTEN_ADDR"),
		DatabaseURL:       r.String("S3_DATABASE_URL"),
		RedisURL:          r.String("S3_REDIS_URL"),
		DBMaxConns:        r.Int("S3_DB_MAX_CONNS"),
		RunMigrations:     r.Bool("S3_RUN_MIGRATIONS"),
		ReadHeaderTimeout: r.Duration("S3_READ_HEADER_TIMEOUT"),
		BlobstoreURL:      strings.TrimRight(r.String("S3_BLOBSTORE_URL"), "/"),
		UpstreamTimeout:   r.DurationOr("S3_UPSTREAM_TIMEOUT", 30*time.Second),
		IdleTimeout:       r.DurationOr("S3_IDLE_TIMEOUT", 10*time.Minute),
		AdmissionMaxWait:  r.DurationOr("S3_ADMISSION_MAX_WAIT", 10*time.Second),
		Region:            r.StringOr("S3_REGION", "us-east-1"),
		BaseDomain:        strings.TrimSpace(r.StringOr("S3_BASE_DOMAIN", "")),
		MaxObjectBytes:    r.Int64Or("S3_MAX_OBJECT_BYTES", 5368709120),
		IntentTTL:         r.DurationOr("S3_INTENT_TTL", 24*time.Hour),
		MultipartTTL:      r.DurationOr("S3_MULTIPART_TTL", 168*time.Hour),
		OutboxBatch:       r.IntOr("S3_OUTBOX_BATCH", 50),
		Stats:             stats.LoadOptions(r, "S3"),
	}
	if err := r.Err(); err != nil {
		return Config{}, err
	}

	var errs []error
	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("S3_DB_MAX_CONNS must be positive"))
	}
	if u, err := url.Parse(c.BlobstoreURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("S3_BLOBSTORE_URL must be an http or https URL"))
	}
	if c.UpstreamTimeout <= 0 {
		errs = append(errs, errors.New("S3_UPSTREAM_TIMEOUT must be positive"))
	}
	if c.IdleTimeout <= 0 {
		errs = append(errs, errors.New("S3_IDLE_TIMEOUT must be positive"))
	}
	if c.AdmissionMaxWait < 0 {
		errs = append(errs, errors.New("S3_ADMISSION_MAX_WAIT must not be negative"))
	}
	if strings.TrimSpace(c.Region) == "" || strings.ContainsAny(c.Region, " /\t") {
		errs = append(errs, errors.New("S3_REGION must be a region name without spaces or slashes"))
	}
	if c.BaseDomain != "" && (c.BaseDomain != strings.ToLower(c.BaseDomain) ||
		strings.ContainsAny(c.BaseDomain, ":/ ") || strings.HasPrefix(c.BaseDomain, ".") || strings.HasSuffix(c.BaseDomain, ".")) {
		errs = append(errs, errors.New("S3_BASE_DOMAIN must be a lower-case host name without port, slashes or surrounding dots"))
	}
	if c.MaxObjectBytes <= 0 {
		errs = append(errs, errors.New("S3_MAX_OBJECT_BYTES must be positive"))
	}
	if c.IntentTTL <= 0 {
		errs = append(errs, errors.New("S3_INTENT_TTL must be positive"))
	}
	if c.MultipartTTL <= 0 {
		errs = append(errs, errors.New("S3_MULTIPART_TTL must be positive"))
	}
	if c.OutboxBatch <= 0 {
		errs = append(errs, errors.New("S3_OUTBOX_BATCH must be positive"))
	}
	if err := c.Stats.Validate("S3"); err != nil {
		errs = append(errs, err)
	}

	// A secret must not be left as the CHANGE_ME placeholder of an env example.
	if strings.Contains(c.DatabaseURL, "CHANGE_ME") {
		errs = append(errs, errors.New("S3_DATABASE_URL contains CHANGE_ME"))
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}
