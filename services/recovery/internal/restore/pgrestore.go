package restore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

const (
	// maxStderr bounds the pg_restore diagnostics kept for an error text.
	maxStderr = 2048
	waitDelay = 10 * time.Second
)

// pgRestore loads the custom-format dump at path into the empty database, owned by the role of the same name.
// The restore is one transaction, so a failure leaves the database empty.
func (a admin) pgRestore(ctx context.Context, database, path string) error {
	cmd := exec.CommandContext(ctx, "pg_restore", "--no-owner", "--role="+database, "--single-transaction", "--exit-on-error",
		"--no-password", "-h", a.host, "-p", a.port, "-U", a.user, "-d", database, path)
	// INV RCV-1: the restore credentials come from the invocation, reach the child only through its environment
	// and are never stored or logged.
	cmd.Env = a.childEnv(os.Environ())
	cmd.WaitDelay = waitDelay
	stderr := &tail{max: maxStderr}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pg_restore %s: %w: %s", database, err, a.redact(stderr.String()))
	}
	return nil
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
