package driver

import (
	"context"
	"io"
	"time"
)

// Sleep waits for d or until ctx is done.
func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type limited struct {
	rc        io.ReadCloser
	remaining int64
}

// Limit returns a reader of exactly n bytes of rc: it stops after n bytes and
// reports io.ErrUnexpectedEOF when rc ends earlier. Close closes rc.
func Limit(rc io.ReadCloser, n int64) io.ReadCloser {
	return &limited{rc: rc, remaining: n}
}

func (l *limited) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.rc.Read(p)
	l.remaining -= int64(n)
	if err == io.EOF && l.remaining > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (l *limited) Close() error { return l.rc.Close() }
