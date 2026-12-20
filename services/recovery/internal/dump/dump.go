// Package dump takes the logical dump of one database with pg_dump and reads its
// schema version. Both use the connection of the read-only dump role.
package dump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// maxStderr bounds the pg_dump diagnostics kept for an error text.
	maxStderr      = 2048
	connectTimeout = 15 * time.Second
	waitDelay      = 10 * time.Second
)

// Dumper dumps databases with the dump role.
type Dumper struct {
	host     string
	port     int
	user     string
	password string
}

// New creates a Dumper for the connection of the dump role.
func New(host string, port int, user, password string) *Dumper {
	return &Dumper{host: host, port: port, user: user, password: password}
}

// Dump reads the schema version of database, then writes its custom-format dump
// to path, and returns the version. Errors never contain the password.
func (d *Dumper) Dump(ctx context.Context, database, path string) (int64, error) {
	version, err := d.schemaVersion(ctx, database)
	if err != nil {
		return 0, err
	}

	// INV RCV-1: the dump connects with the read-only dump role, never with the credentials of a service.
	cmd := exec.CommandContext(ctx, "pg_dump", "-Fc", "--no-owner", "--no-privileges", "--no-password",
		"-h", d.host, "-p", strconv.Itoa(d.port), "-U", d.user, "-d", database, "-f", path)
	// INV RCV-9: the password reaches the child only through its environment, never through arguments or logs.
	cmd.Env = append(os.Environ(), "PGPASSWORD="+d.password)
	cmd.WaitDelay = waitDelay
	stderr := &tail{max: maxStderr}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("pg_dump %s: %w: %s", database, err, d.redact(stderr.String()))
	}
	return version, nil
}

// schemaVersion returns the highest applied goose version of database.
func (d *Dumper) schemaVersion(ctx context.Context, database string) (int64, error) {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.User(d.user),
		Host:     net.JoinHostPort(d.host, strconv.Itoa(d.port)),
		Path:     "/" + database,
		RawQuery: "sslmode=disable",
	}
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return 0, errors.New("build dump connection: invalid host, port or user")
	}
	cfg.Password = d.password
	cfg.ConnectTimeout = connectTimeout

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return 0, fmt.Errorf("connect to %s: %s", database, d.redact(err.Error()))
	}
	defer conn.Close(context.WithoutCancel(ctx))

	var version int64
	if err := conn.QueryRow(ctx, `SELECT COALESCE(max(version_id), 0) FROM goose_db_version`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version of %s: %s", database, d.redact(err.Error()))
	}
	return version, nil
}

// redact removes the password from a diagnostic text.
func (d *Dumper) redact(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, d.password, "***"))
}

// tail keeps the last max bytes written to it.
type tail struct {
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(bytes.TrimSpace(t.buf)) }
