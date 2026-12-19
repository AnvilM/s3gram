// Package envcfg reads service configuration from environment variables.
//
// A Reader accumulates errors instead of failing on the first one, so a service
// can report every missing or malformed variable in a single start-up error.
package envcfg

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Reader reads typed values from the environment and collects errors.
// An empty variable is treated as unset.
type Reader struct {
	errs []error
}

// New returns an empty Reader.
func New() *Reader { return &Reader{} }

// Err returns all accumulated errors joined into one, or nil.
func (r *Reader) Err() error { return errors.Join(r.errs...) }

func (r *Reader) fail(format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, args...))
}

// get reads key. If the variable is unset and def is nil, the variable is required.
func get[T any](r *Reader, key string, def *T, parse func(string) (T, error)) T {
	var zero T
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		if def == nil {
			r.fail("%s is required", key)
			return zero
		}
		return *def
	}
	v, err := parse(raw)
	if err != nil {
		r.fail("%s: %v", key, err)
		return zero
	}
	return v
}

func parseString(s string) (string, error) { return s, nil }

func parseInt(s string) (int, error) { return strconv.Atoi(strings.TrimSpace(s)) }

func parseInt64(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}

func parseBool(s string) (bool, error) { return strconv.ParseBool(strings.TrimSpace(s)) }

func parseDuration(s string) (time.Duration, error) {
	return time.ParseDuration(strings.TrimSpace(s))
}

// String returns a required string variable.
func (r *Reader) String(key string) string { return get(r, key, nil, parseString) }

// StringOr returns a string variable or def when unset.
func (r *Reader) StringOr(key, def string) string { return get(r, key, &def, parseString) }

// Int returns a required integer variable.
func (r *Reader) Int(key string) int { return get(r, key, nil, parseInt) }

// IntOr returns an integer variable or def when unset.
func (r *Reader) IntOr(key string, def int) int { return get(r, key, &def, parseInt) }

// Int64 returns a required 64-bit integer variable.
func (r *Reader) Int64(key string) int64 { return get(r, key, nil, parseInt64) }

// Int64Or returns a 64-bit integer variable or def when unset.
func (r *Reader) Int64Or(key string, def int64) int64 { return get(r, key, &def, parseInt64) }

// Bool returns a required boolean variable.
func (r *Reader) Bool(key string) bool { return get(r, key, nil, parseBool) }

// BoolOr returns a boolean variable or def when unset.
func (r *Reader) BoolOr(key string, def bool) bool { return get(r, key, &def, parseBool) }

// Duration returns a required duration variable (e.g. "10s", "24h").
func (r *Reader) Duration(key string) time.Duration { return get(r, key, nil, parseDuration) }

// DurationOr returns a duration variable or def when unset.
func (r *Reader) DurationOr(key string, def time.Duration) time.Duration {
	return get(r, key, &def, parseDuration)
}

// Common holds the variables shared by all services.
type Common struct {
	AppEnv    string
	LogLevel  string
	LogFormat string
}

// IsProd reports whether APP_ENV is "prod".
func (c Common) IsProd() bool { return c.AppEnv == "prod" }

// Common reads APP_ENV, LOG_LEVEL and LOG_FORMAT.
func (r *Reader) Common() Common {
	c := Common{
		AppEnv:    r.String("APP_ENV"),
		LogLevel:  r.String("LOG_LEVEL"),
		LogFormat: strings.ToLower(r.String("LOG_FORMAT")),
	}
	if c.LogLevel != "" {
		var lv slog.Level
		if err := lv.UnmarshalText([]byte(c.LogLevel)); err != nil {
			r.fail("LOG_LEVEL: invalid level %q", c.LogLevel)
		}
	}
	if c.LogFormat != "" && c.LogFormat != "text" && c.LogFormat != "json" {
		r.fail("LOG_FORMAT: must be \"text\" or \"json\", got %q", c.LogFormat)
	}
	return c
}
