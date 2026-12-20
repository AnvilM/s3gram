// Package config loads the recovery service configuration from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"project/recovery/internal/platform/envcfg"
)

const (
	masterKeySize = 32
	// minPartPlaintext and maxPartPlaintext bound the plaintext of one snapshot part:
	// a stored part must stay below the 20,000,000 bytes a bot can download.
	minPartPlaintext = 1 << 20
	maxPartPlaintext = 19 << 20
)

var databaseName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// Config is the recovery service configuration.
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
	// SnapshotInterval is the time between the starts of two scheduled snapshots.
	SnapshotInterval time.Duration
	// KeepSnapshots is the number of succeeded snapshots that retention keeps.
	KeepSnapshots int
	// PartPlaintextBytes is the largest plaintext of one snapshot part.
	PartPlaintextBytes int
	// WorkDir holds the spooled dumps and parts.
	WorkDir string
	// ShutdownSnapshotTimeout bounds the snapshot taken when the service stops.
	ShutdownSnapshotTimeout time.Duration
	// DumpHost, DumpPort, DumpUser and DumpPassword are the connection of the read-only dump role.
	DumpHost     string
	DumpPort     int
	DumpUser     string
	DumpPassword string
	// DumpDatabases are the databases to dump, in dump order.
	DumpDatabases []string
}

// Load reads RECOVERY_* and common variables and validates them. Its errors never quote a secret.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:                  r.Common(),
		ListenAddr:              r.String("RECOVERY_LISTEN_ADDR"),
		DatabaseURL:             r.String("RECOVERY_DATABASE_URL"),
		DBMaxConns:              r.Int("RECOVERY_DB_MAX_CONNS"),
		RunMigrations:           r.Bool("RECOVERY_RUN_MIGRATIONS"),
		ReadHeaderTimeout:       r.Duration("RECOVERY_READ_HEADER_TIMEOUT"),
		TgpoolURL:               strings.TrimRight(r.String("RECOVERY_TGPOOL_URL"), "/"),
		UpstreamTimeout:         r.DurationOr("RECOVERY_UPSTREAM_TIMEOUT", 30*time.Second),
		TransferTimeout:         r.DurationOr("RECOVERY_TRANSFER_TIMEOUT", 10*time.Minute),
		SnapshotInterval:        r.DurationOr("RECOVERY_SNAPSHOT_INTERVAL", time.Hour),
		KeepSnapshots:           r.IntOr("RECOVERY_KEEP_SNAPSHOTS", 5),
		PartPlaintextBytes:      r.IntOr("RECOVERY_PART_PLAINTEXT_BYTES", 16777216),
		WorkDir:                 r.StringOr("RECOVERY_WORK_DIR", "/data/work"),
		ShutdownSnapshotTimeout: r.DurationOr("RECOVERY_SHUTDOWN_SNAPSHOT_TIMEOUT", 5*time.Minute),
		DumpHost:                r.StringOr("RECOVERY_DUMP_HOST", "postgres"),
		DumpPort:                r.IntOr("RECOVERY_DUMP_PORT", 5432),
		DumpUser:                r.StringOr("RECOVERY_DUMP_USER", "recovery_dump"),
		DumpPassword:            r.String("RECOVERY_DUMP_PASSWORD"),
	}
	rawDatabases := r.StringOr("RECOVERY_DUMP_DATABASES", "s3,blobstore,iam,recovery")
	rawKey := r.String("RECOVERY_MASTER_KEY")
	if err := r.Err(); err != nil {
		return Config{}, err
	}

	var errs []error
	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("RECOVERY_DB_MAX_CONNS must be positive"))
	}
	errs = append(errs, validateTgpool(c.TgpoolURL, c.UpstreamTimeout, c.TransferTimeout)...)
	if c.SnapshotInterval <= 0 {
		errs = append(errs, errors.New("RECOVERY_SNAPSHOT_INTERVAL must be positive"))
	}
	if c.KeepSnapshots < 1 {
		errs = append(errs, errors.New("RECOVERY_KEEP_SNAPSHOTS must be at least 1"))
	}
	// INV RCV-12: a snapshot part stays below the 20,000,000 bytes a bot can download.
	if c.PartPlaintextBytes < minPartPlaintext || c.PartPlaintextBytes > maxPartPlaintext {
		errs = append(errs, fmt.Errorf("RECOVERY_PART_PLAINTEXT_BYTES must be between %d and %d", minPartPlaintext, maxPartPlaintext))
	}
	if !filepath.IsAbs(c.WorkDir) {
		errs = append(errs, errors.New("RECOVERY_WORK_DIR must be an absolute path"))
	}
	if c.ShutdownSnapshotTimeout <= 0 {
		errs = append(errs, errors.New("RECOVERY_SHUTDOWN_SNAPSHOT_TIMEOUT must be positive"))
	}
	if strings.TrimSpace(c.DumpHost) == "" {
		errs = append(errs, errors.New("RECOVERY_DUMP_HOST must not be empty"))
	}
	if c.DumpPort <= 0 || c.DumpPort > 65535 {
		errs = append(errs, errors.New("RECOVERY_DUMP_PORT must be a port number"))
	}
	if strings.TrimSpace(c.DumpUser) == "" {
		errs = append(errs, errors.New("RECOVERY_DUMP_USER must not be empty"))
	}
	if strings.TrimSpace(c.DumpPassword) == "" {
		errs = append(errs, errors.New("RECOVERY_DUMP_PASSWORD must not be empty"))
	}
	c.DumpDatabases = splitList(rawDatabases)
	errs = append(errs, validateDumpDatabases(c.DumpDatabases)...)

	key, keyErr := decodeMasterKey(rawKey)
	if keyErr != nil {
		errs = append(errs, keyErr)
	}
	c.MasterKey = key

	// A secret must not be left as the CHANGE_ME placeholder of an env example.
	for name, v := range map[string]string{
		"RECOVERY_DATABASE_URL":  c.DatabaseURL,
		"RECOVERY_MASTER_KEY":    rawKey,
		"RECOVERY_DUMP_PASSWORD": c.DumpPassword,
	} {
		if strings.Contains(v, "CHANGE_ME") {
			errs = append(errs, errors.New(name+" contains CHANGE_ME"))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

// RestoreConfig is the configuration of the restore command.
type RestoreConfig struct {
	envcfg.Common
	TgpoolURL       string
	UpstreamTimeout time.Duration
	TransferTimeout time.Duration
	// MasterKey is secret: 32 bytes decoded from standard base64.
	MasterKey []byte
	WorkDir   string
	// AdminURL is a superuser connection URL given at the invocation; it is never stored in an env file.
	AdminURL string
}

// LoadRestore reads the variables of the restore command and validates them. Its errors never quote a secret.
func LoadRestore() (RestoreConfig, error) {
	r := envcfg.New()
	c := RestoreConfig{
		Common:          r.Common(),
		TgpoolURL:       strings.TrimRight(r.String("RECOVERY_TGPOOL_URL"), "/"),
		UpstreamTimeout: r.DurationOr("RECOVERY_UPSTREAM_TIMEOUT", 30*time.Second),
		TransferTimeout: r.DurationOr("RECOVERY_TRANSFER_TIMEOUT", 10*time.Minute),
		WorkDir:         r.StringOr("RECOVERY_WORK_DIR", "/data/work"),
		AdminURL:        r.String("RECOVERY_RESTORE_ADMIN_URL"),
	}
	rawKey := r.String("RECOVERY_MASTER_KEY")
	if err := r.Err(); err != nil {
		return RestoreConfig{}, err
	}

	errs := validateTgpool(c.TgpoolURL, c.UpstreamTimeout, c.TransferTimeout)
	if !filepath.IsAbs(c.WorkDir) {
		errs = append(errs, errors.New("RECOVERY_WORK_DIR must be an absolute path"))
	}
	if u, err := url.Parse(c.AdminURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		errs = append(errs, errors.New("RECOVERY_RESTORE_ADMIN_URL must be a postgres URL"))
	}
	key, keyErr := decodeMasterKey(rawKey)
	if keyErr != nil {
		errs = append(errs, keyErr)
	}
	c.MasterKey = key
	if strings.Contains(rawKey, "CHANGE_ME") {
		errs = append(errs, errors.New("RECOVERY_MASTER_KEY contains CHANGE_ME"))
	}
	if err := errors.Join(errs...); err != nil {
		return RestoreConfig{}, err
	}
	return c, nil
}

func validateTgpool(base string, upstream, transfer time.Duration) []error {
	var errs []error
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, errors.New("RECOVERY_TGPOOL_URL must be an http or https URL"))
	}
	if upstream <= 0 {
		errs = append(errs, errors.New("RECOVERY_UPSTREAM_TIMEOUT must be positive"))
	}
	if transfer <= 0 {
		errs = append(errs, errors.New("RECOVERY_TRANSFER_TIMEOUT must be positive"))
	}
	return errs
}

// decodeMasterKey decodes the master key; the error names the variable, never the value.
func decodeMasterKey(raw string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	// INV RCV-9: the error names the variable, never the value.
	if err != nil || len(key) != masterKeySize {
		return nil, fmt.Errorf("RECOVERY_MASTER_KEY must be %d bytes in standard base64", masterKeySize)
	}
	return key, nil
}

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func validateDumpDatabases(names []string) []error {
	var errs []error
	if len(names) == 0 {
		return []error{errors.New("RECOVERY_DUMP_DATABASES must list at least one database")}
	}
	seen := map[string]bool{}
	for _, n := range names {
		if !databaseName.MatchString(n) {
			errs = append(errs, fmt.Errorf("RECOVERY_DUMP_DATABASES: %q is not a database name", n))
		}
		if seen[n] {
			errs = append(errs, fmt.Errorf("RECOVERY_DUMP_DATABASES: %q is listed twice", n))
		}
		seen[n] = true
	}
	// INV RCV-2: s3 is dumped before blobstore, so a blobstore dump holds every blob that an earlier s3 dump references.
	if s, b := slices.Index(names, "s3"), slices.Index(names, "blobstore"); s >= 0 && b >= 0 && s > b {
		errs = append(errs, errors.New("RECOVERY_DUMP_DATABASES must list s3 before blobstore"))
	}
	return errs
}
