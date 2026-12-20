// Package config loads the blobstore configuration from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"project/blobstore/internal/keys"
	"project/blobstore/internal/platform/envcfg"
	"project/blobstore/internal/sealed"
)

const (
	// hardMaxStoredFileBytes is the largest allowed stored file: a bot downloads files below 20 MB only.
	hardMaxStoredFileBytes = 19999999
	minChunkSize           = 1 << 20
	maxChunkSize           = 19 << 20
)

// Config is the blobstore configuration.
type Config struct {
	envcfg.Common
	ListenAddr  string
	DatabaseURL string
	DBMaxConns  int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations     bool
	ReadHeaderTimeout time.Duration
	// TgpoolURL is the base URL of tgpool.
	TgpoolURL string
	// UpstreamTimeout bounds calls without large bodies; TransferTimeout bounds streams.
	UpstreamTimeout time.Duration
	TransferTimeout time.Duration
	// MasterKey is secret: 32 bytes decoded from standard base64.
	MasterKey []byte
	// ChunkSize is the plaintext size of a chunk.
	ChunkSize int
	// MaxStoredFileBytes is the largest stored file.
	MaxStoredFileBytes  int64
	MaxConcurrentWrites int
	// Replicas is the number of copies of every stored file, at least 1.
	Replicas int
	// ScrubBytesPerSecond is the read rate of the scrub; 0 disables it. ScrubPassInterval is the time from the start of one pass to the start of the next.
	ScrubBytesPerSecond int64
	ScrubPassInterval   time.Duration
	// PackMaxBlobBytes is the largest blob that is packed with others into one stored file; 0 disables packing.
	PackMaxBlobBytes int
	// RecoveryURL is the base URL of recovery, which tells when the last snapshot started.
	RecoveryURL string
	// PurgeInterval is the time between purge rounds; PurgeBatch is the number of blobs one round clears.
	PurgeInterval time.Duration
	PurgeBatch    int
}

// Load reads BLOBSTORE_* and common variables and validates them. Its errors never quote the master key.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:              r.Common(),
		ListenAddr:          r.String("BLOBSTORE_LISTEN_ADDR"),
		DatabaseURL:         r.String("BLOBSTORE_DATABASE_URL"),
		DBMaxConns:          r.Int("BLOBSTORE_DB_MAX_CONNS"),
		RunMigrations:       r.Bool("BLOBSTORE_RUN_MIGRATIONS"),
		ReadHeaderTimeout:   r.Duration("BLOBSTORE_READ_HEADER_TIMEOUT"),
		TgpoolURL:           strings.TrimRight(r.String("BLOBSTORE_TGPOOL_URL"), "/"),
		UpstreamTimeout:     r.DurationOr("BLOBSTORE_UPSTREAM_TIMEOUT", 30*time.Second),
		TransferTimeout:     r.DurationOr("BLOBSTORE_TRANSFER_TIMEOUT", 10*time.Minute),
		ChunkSize:           r.IntOr("BLOBSTORE_CHUNK_SIZE", 16777216),
		MaxStoredFileBytes:  r.Int64Or("BLOBSTORE_MAX_STORED_FILE_BYTES", 19990000),
		MaxConcurrentWrites: r.IntOr("BLOBSTORE_MAX_CONCURRENT_WRITES", 4),
		Replicas:            r.IntOr("BLOBSTORE_REPLICAS", 1),
		PackMaxBlobBytes:    r.IntOr("BLOBSTORE_PACK_MAX_BLOB_BYTES", 262144),
		ScrubBytesPerSecond: r.Int64Or("BLOBSTORE_SCRUB_BYTES_PER_SECOND", 1048576),
		ScrubPassInterval:   r.DurationOr("BLOBSTORE_SCRUB_PASS_INTERVAL", 24*time.Hour),
		RecoveryURL:         strings.TrimRight(r.String("BLOBSTORE_RECOVERY_URL"), "/"),
		PurgeInterval:       r.DurationOr("BLOBSTORE_PURGE_INTERVAL", time.Minute),
		PurgeBatch:          r.IntOr("BLOBSTORE_PURGE_BATCH", 100),
	}
	masterKey := r.String("BLOBSTORE_MASTER_KEY")
	if err := r.Err(); err != nil {
		return Config{}, err
	}

	var errs []error
	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_DB_MAX_CONNS must be positive"))
	}
	if u, err := url.Parse(c.TgpoolURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("BLOBSTORE_TGPOOL_URL must be an http or https URL"))
	}
	if u, err := url.Parse(c.RecoveryURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("BLOBSTORE_RECOVERY_URL must be an http or https URL"))
	}
	if c.PurgeInterval <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_PURGE_INTERVAL must be positive"))
	}
	if c.PurgeBatch <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_PURGE_BATCH must be positive"))
	}
	if c.UpstreamTimeout <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_UPSTREAM_TIMEOUT must be positive"))
	}
	if c.TransferTimeout <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_TRANSFER_TIMEOUT must be positive"))
	}
	if c.MaxConcurrentWrites <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_MAX_CONCURRENT_WRITES must be positive"))
	}
	if c.PackMaxBlobBytes < 0 || c.PackMaxBlobBytes > c.ChunkSize {
		errs = append(errs, errors.New("BLOBSTORE_PACK_MAX_BLOB_BYTES must be between 0 and BLOBSTORE_CHUNK_SIZE"))
	}
	if c.ScrubBytesPerSecond < 0 {
		errs = append(errs, errors.New("BLOBSTORE_SCRUB_BYTES_PER_SECOND must not be negative"))
	}
	if c.ScrubBytesPerSecond > 0 && c.MaxStoredFileBytes > c.ScrubBytesPerSecond*int64(c.TransferTimeout/time.Second) {
		errs = append(errs, errors.New("BLOBSTORE_SCRUB_BYTES_PER_SECOND is too low to read a whole stored file within BLOBSTORE_TRANSFER_TIMEOUT"))
	}
	if c.ScrubPassInterval <= 0 {
		errs = append(errs, errors.New("BLOBSTORE_SCRUB_PASS_INTERVAL must be positive"))
	}
	if c.Replicas < 1 {
		errs = append(errs, errors.New("BLOBSTORE_REPLICAS must be at least 1"))
	}

	// INV BLB-1: a stored file stays below the 20,000,000 bytes a bot can download.
	if c.MaxStoredFileBytes <= 0 || c.MaxStoredFileBytes > hardMaxStoredFileBytes {
		errs = append(errs, fmt.Errorf("BLOBSTORE_MAX_STORED_FILE_BYTES must be between 1 and %d", hardMaxStoredFileBytes))
	}
	if c.ChunkSize < minChunkSize || c.ChunkSize > maxChunkSize {
		errs = append(errs, fmt.Errorf("BLOBSTORE_CHUNK_SIZE must be between %d and %d", minChunkSize, maxChunkSize))
	} else if sealed.StoredSize(int64(c.ChunkSize)) > c.MaxStoredFileBytes {
		errs = append(errs, errors.New("BLOBSTORE_CHUNK_SIZE plus the header and tags exceeds BLOBSTORE_MAX_STORED_FILE_BYTES"))
	}

	// A secret must not be left as the CHANGE_ME placeholder of an env example.
	if strings.Contains(c.DatabaseURL, "CHANGE_ME") {
		errs = append(errs, errors.New("BLOBSTORE_DATABASE_URL contains CHANGE_ME"))
	}
	if strings.Contains(masterKey, "CHANGE_ME") {
		errs = append(errs, errors.New("BLOBSTORE_MASTER_KEY contains CHANGE_ME"))
	} else {
		// INV BLB-7: the error names the variable, never the value.
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(masterKey))
		if err != nil || len(key) != keys.MasterKeySize {
			errs = append(errs, fmt.Errorf("BLOBSTORE_MASTER_KEY must be %d bytes in standard base64", keys.MasterKeySize))
		}
		c.MasterKey = key
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}
