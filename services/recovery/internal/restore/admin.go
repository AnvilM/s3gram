package restore

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const connectTimeout = 15 * time.Second

// admin is the superuser connection given at the invocation of the restore.
type admin struct {
	host     string
	port     string
	user     string
	password string
	sslmode  string
}

// parseAdmin reads the connection parameters of the admin URL. Its errors never quote the URL.
func parseAdmin(raw string) (admin, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User == nil || u.User.Username() == "" {
		return admin{}, errors.New("the admin URL needs a host and a user")
	}
	a := admin{host: u.Hostname(), port: u.Port(), user: u.User.Username(), sslmode: u.Query().Get("sslmode")}
	a.password, _ = u.User.Password()
	if a.port == "" {
		a.port = "5432"
	}
	return a, nil
}

// connString returns the connection string of database. It holds the password and is never logged.
func (a admin) connString(database string) string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(a.user, a.password),
		Host:   net.JoinHostPort(a.host, a.port),
		Path:   "/" + database,
	}
	if a.sslmode != "" {
		u.RawQuery = "sslmode=" + url.QueryEscape(a.sslmode)
	}
	return u.String()
}

// childEnv returns the environment of a postgres client program: the password and the SSL mode travel
// only through it, never through the arguments.
func (a admin) childEnv(base []string) []string {
	env := append(base, "PGPASSWORD="+a.password)
	if a.sslmode != "" {
		env = append(env, "PGSSLMODE="+a.sslmode)
	}
	return env
}

// redact removes the password from a diagnostic text.
func (a admin) redact(text string) string {
	if a.password == "" {
		return strings.TrimSpace(text)
	}
	return strings.TrimSpace(strings.ReplaceAll(text, a.password, "***"))
}

// hasTables reports whether schema public of database holds any table.
func (a admin) hasTables(ctx context.Context, database string) (bool, error) {
	// The connection string is parsed with the password in it; a parse error is replaced by a fixed text.
	cfg, err := pgx.ParseConfig(a.connString(database))
	if err != nil {
		return false, errors.New("build admin connection: invalid host, port or user")
	}
	cfg.ConnectTimeout = connectTimeout
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return false, fmt.Errorf("connect to %s: %s", database, a.redact(err.Error()))
	}
	defer conn.Close(context.WithoutCancel(ctx))

	var found bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_tables WHERE schemaname = 'public')`).Scan(&found); err != nil {
		return false, fmt.Errorf("list tables of %s: %s", database, a.redact(err.Error()))
	}
	return found, nil
}
