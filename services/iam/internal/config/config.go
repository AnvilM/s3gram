// Package config loads the iam service configuration from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"project/iam/internal/platform/envcfg"
	"project/iam/internal/platform/stats"
)

const (
	// Lengths of an access key id, of its secret and of the master key.
	accessKeyIDLength = 20
	secretLength      = 40
	masterKeyLength   = 32
)

// Config is the iam service configuration.
type Config struct {
	envcfg.Common
	ListenAddr  string
	DatabaseURL string
	DBMaxConns  int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations     bool
	ReadHeaderTimeout time.Duration
	// Region is the one region that signatures must name.
	Region string
	// BaseDomain enables virtual-host addressing (<bucket>.<BaseDomain>); empty means path-style only.
	BaseDomain string
	// MaxClockSkew bounds the difference between a request date and the clock.
	MaxClockSkew time.Duration
	// MasterKey is the decoded 32-byte master key; access key secrets are encrypted with a key derived from it.
	MasterKey []byte
	// MasterToken is the secret of the master caller kind.
	MasterToken string
	// RootAccessKeyID and RootSecretAccessKey are the credentials of the root access key created at first start.
	RootAccessKeyID     string
	RootSecretAccessKey string

	// Stats configures the flushing and the retention of the counters.
	Stats stats.Options
}

// Load reads IAM_* and common variables and validates them.
func Load() (Config, error) {
	r := envcfg.New()
	// INV IAM-7: the master key and the master token are read from the environment of this service only.
	rawKey := r.String("IAM_MASTER_KEY")
	c := Config{
		Common:              r.Common(),
		ListenAddr:          r.String("IAM_LISTEN_ADDR"),
		DatabaseURL:         r.String("IAM_DATABASE_URL"),
		DBMaxConns:          r.Int("IAM_DB_MAX_CONNS"),
		RunMigrations:       r.Bool("IAM_RUN_MIGRATIONS"),
		ReadHeaderTimeout:   r.Duration("IAM_READ_HEADER_TIMEOUT"),
		Region:              r.StringOr("IAM_REGION", "us-east-1"),
		BaseDomain:          strings.TrimSpace(r.StringOr("IAM_BASE_DOMAIN", "")),
		MaxClockSkew:        r.DurationOr("IAM_MAX_CLOCK_SKEW", 15*time.Minute),
		MasterToken:         r.String("IAM_MASTER_TOKEN"),
		RootAccessKeyID:     r.String("IAM_ROOT_ACCESS_KEY_ID"),
		RootSecretAccessKey: r.String("IAM_ROOT_SECRET_ACCESS_KEY"),
		Stats:               stats.LoadOptions(r, "IAM"),
	}
	if err := r.Err(); err != nil {
		return Config{}, err
	}

	var errs []error
	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("IAM_DB_MAX_CONNS must be positive"))
	}
	if strings.TrimSpace(c.Region) == "" || strings.ContainsAny(c.Region, " /\t") {
		errs = append(errs, errors.New("IAM_REGION must be a region name without spaces or slashes"))
	}
	if c.BaseDomain != "" && (c.BaseDomain != strings.ToLower(c.BaseDomain) ||
		strings.ContainsAny(c.BaseDomain, ":/ ") || strings.HasPrefix(c.BaseDomain, ".") || strings.HasSuffix(c.BaseDomain, ".")) {
		errs = append(errs, errors.New("IAM_BASE_DOMAIN must be a lower-case host name without port, slashes or surrounding dots"))
	}
	if c.MaxClockSkew <= 0 {
		errs = append(errs, errors.New("IAM_MAX_CLOCK_SKEW must be positive"))
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawKey))
	if err != nil || len(key) != masterKeyLength {
		errs = append(errs, errors.New("IAM_MASTER_KEY must be 32 bytes in standard base64"))
	}
	c.MasterKey = key
	if strings.TrimSpace(c.MasterToken) == "" {
		errs = append(errs, errors.New("IAM_MASTER_TOKEN must not be empty"))
	}
	if len(c.RootAccessKeyID) != accessKeyIDLength || !isAlphanumeric(c.RootAccessKeyID) {
		errs = append(errs, errors.New("IAM_ROOT_ACCESS_KEY_ID must be 20 letters or digits"))
	}
	if len(c.RootSecretAccessKey) != secretLength || strings.ContainsAny(c.RootSecretAccessKey, " \t\r\n") {
		errs = append(errs, errors.New("IAM_ROOT_SECRET_ACCESS_KEY must be 40 characters without whitespace"))
	}
	if err := c.Stats.Validate("IAM"); err != nil {
		errs = append(errs, err)
	}

	// A secret must not be left as the CHANGE_ME placeholder of an env example.
	for name, v := range map[string]string{
		"IAM_DATABASE_URL":           c.DatabaseURL,
		"IAM_MASTER_KEY":             rawKey,
		"IAM_MASTER_TOKEN":           c.MasterToken,
		"IAM_ROOT_SECRET_ACCESS_KEY": c.RootSecretAccessKey,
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

func isAlphanumeric(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			return false
		}
	}
	return true
}
