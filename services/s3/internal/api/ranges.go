package api

import (
	"errors"
	"strconv"
	"strings"

	"project/s3/internal/s3err"
)

// parseRange reads the Range header for an object of size bytes. It returns
// the first byte and the number of bytes to serve; partial is set when the
// answer is a 206. An absent, malformed or multi-range header is ignored: the
// whole object is served. A well-formed range that no byte satisfies is InvalidRange.
func parseRange(header string, size int64) (start, length int64, partial bool, err error) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(header), "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, size, false, nil
	}
	first, last, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok {
		return 0, size, false, nil
	}
	first, last = strings.TrimSpace(first), strings.TrimSpace(last)
	unsatisfiable := s3err.New(s3err.InvalidRange, "The requested range is not satisfiable")

	switch {
	case first == "" && last != "":
		// Suffix range: the last n bytes.
		n, perr := strconv.ParseInt(last, 10, 64)
		switch {
		case errors.Is(perr, strconv.ErrRange):
			return 0, size, true, nil
		case perr != nil || n < 0:
			return 0, size, false, nil
		case n == 0 || size == 0:
			return 0, 0, false, unsatisfiable
		}
		n = min(n, size)
		return size - n, n, true, nil
	case first != "":
		a, perr := strconv.ParseInt(first, 10, 64)
		switch {
		case errors.Is(perr, strconv.ErrRange):
			return 0, 0, false, unsatisfiable
		case perr != nil || a < 0:
			return 0, size, false, nil
		}
		b := size - 1
		if last != "" {
			v, perr := strconv.ParseInt(last, 10, 64)
			switch {
			case errors.Is(perr, strconv.ErrRange):
				v = size - 1
			case perr != nil || v < a:
				return 0, size, false, nil
			}
			b = min(v, size-1)
		}
		if a >= size {
			return 0, 0, false, unsatisfiable
		}
		return a, b - a + 1, true, nil
	}
	return 0, size, false, nil
}
