// Package config loads the s3 service configuration from the environment.
package config

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"project/s3/internal/platform/envcfg"
)

// Config is the s3 service configuration.
type Config struct {
	envcfg.Common
	ListenAddr  string
	DatabaseURL string
	DBMaxConns  int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations     bool
	ReadHeaderTimeout time.Duration
	// BlobstoreURL is the base URL of blobstore.
	BlobstoreURL string
	// UpstreamTimeout bounds calls without large bodies; TransferTimeout bounds streams.
	UpstreamTimeout time.Duration
	TransferTimeout time.Duration
	// Region is the one region name that GetBucketLocation reports.
	Region string
	// BaseDomain enables virtual-host addressing (<bucket>.<BaseDomain>); empty means path-style only.
	BaseDomain string
	// MaxObjectBytes is the largest object a single put accepts.
	MaxObjectBytes int64
	// IntentTTL is the age after which an upload intent is considered abandoned.
	IntentTTL time.Duration
	// IntentSweepInterval is the period of the intent cleaner.
	IntentSweepInterval time.Duration
	// MultipartTTL is the age after which an unfinished multipart upload is aborted.
	MultipartTTL time.Duration
	// OutboxInterval is the period of the outbox worker; OutboxBatch is the number of rows it takes per round.
	OutboxInterval time.Duration
	OutboxBatch    int
}

// Load reads S3_* and common variables and validates them.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:              r.Common(),
		ListenAddr:          r.String("S3_LISTEN_ADDR"),
		DatabaseURL:         r.String("S3_DATABASE_URL"),
		DBMaxConns:          r.Int("S3_DB_MAX_CONNS"),
		RunMigrations:       r.Bool("S3_RUN_MIGRATIONS"),
		ReadHeaderTimeout:   r.Duration("S3_READ_HEADER_TIMEOUT"),
		BlobstoreURL:        strings.TrimRight(r.String("S3_BLOBSTORE_URL"), "/"),
		UpstreamTimeout:     r.DurationOr("S3_UPSTREAM_TIMEOUT", 30*time.Second),
		TransferTimeout:     r.DurationOr("S3_TRANSFER_TIMEOUT", 10*time.Minute),
		Region:              r.StringOr("S3_REGION", "us-east-1"),
		BaseDomain:          strings.TrimSpace(r.StringOr("S3_BASE_DOMAIN", "")),
		MaxObjectBytes:      r.Int64Or("S3_MAX_OBJECT_BYTES", 5368709120),
		IntentTTL:           r.DurationOr("S3_INTENT_TTL", 24*time.Hour),
		IntentSweepInterval: r.DurationOr("S3_INTENT_SWEEP_INTERVAL", time.Minute),
		MultipartTTL:        r.DurationOr("S3_MULTIPART_TTL", 168*time.Hour),
		OutboxInterval:      r.DurationOr("S3_OUTBOX_INTERVAL", 10*time.Second),
		OutboxBatch:         r.IntOr("S3_OUTBOX_BATCH", 50),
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
	if c.TransferTimeout <= 0 {
		errs = append(errs, errors.New("S3_TRANSFER_TIMEOUT must be positive"))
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
	if c.IntentSweepInterval <= 0 {
		errs = append(errs, errors.New("S3_INTENT_SWEEP_INTERVAL must be positive"))
	}
	if c.MultipartTTL <= 0 {
		errs = append(errs, errors.New("S3_MULTIPART_TTL must be positive"))
	}
	if c.OutboxInterval <= 0 {
		errs = append(errs, errors.New("S3_OUTBOX_INTERVAL must be positive"))
	}
	if c.OutboxBatch <= 0 {
		errs = append(errs, errors.New("S3_OUTBOX_BATCH must be positive"))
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
