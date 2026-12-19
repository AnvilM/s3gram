// Package config loads the template service configuration from the environment.
package config

import (
	"errors"
	"strings"
	"time"

	"project/template/internal/platform/envcfg"
)

// Config is the template service configuration.
type Config struct {
	envcfg.Common
	ListenAddr  string
	DatabaseURL string
	DBMaxConns  int
	// RunMigrations applies the embedded goose migrations at startup.
	RunMigrations     bool
	ReadHeaderTimeout time.Duration
}

// Load reads TEMPLATE_* and common variables and validates them.
func Load() (Config, error) {
	r := envcfg.New()
	c := Config{
		Common:            r.Common(),
		ListenAddr:        r.String("TEMPLATE_LISTEN_ADDR"),
		DatabaseURL:       r.String("TEMPLATE_DATABASE_URL"),
		DBMaxConns:        r.Int("TEMPLATE_DB_MAX_CONNS"),
		RunMigrations:     r.Bool("TEMPLATE_RUN_MIGRATIONS"),
		ReadHeaderTimeout: r.Duration("TEMPLATE_READ_HEADER_TIMEOUT"),
	}
	if err := r.Err(); err != nil {
		return Config{}, err
	}

	var errs []error
	if c.DBMaxConns <= 0 {
		errs = append(errs, errors.New("TEMPLATE_DB_MAX_CONNS must be positive"))
	}
	// In prod a secret must not be left as the CHANGE_ME placeholder of env/prod.example.
	// Add every secret variable of a service to this check.
	if c.IsProd() && strings.Contains(c.DatabaseURL, "CHANGE_ME") {
		errs = append(errs, errors.New("TEMPLATE_DATABASE_URL contains CHANGE_ME"))
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}
