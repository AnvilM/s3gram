package api

import (
	"net/http"
	"strings"
	"time"
)

// condition is the outcome of the conditional request headers.
type condition int

const (
	// proceed means the request is served.
	proceed condition = iota
	// notModified is the 304 answer.
	notModified
	// preconditionFailed is the 412 answer.
	preconditionFailed
)

// evaluateConditions applies If-Match, If-Unmodified-Since, If-None-Match and
// If-Modified-Since in the order of RFC 9110 section 13.2.2. etag is the stored
// ETag without quotes.
func evaluateConditions(h http.Header, method, etag string, modified time.Time) condition {
	modified = modified.UTC().Truncate(time.Second)
	read := method == http.MethodGet || method == http.MethodHead

	if v := h.Get("If-Match"); v != "" {
		if !etagListMatches(v, etag, true) {
			return preconditionFailed
		}
	} else if t, ok := parseHTTPDate(h.Get("If-Unmodified-Since")); ok && modified.After(t) {
		return preconditionFailed
	}

	if v := h.Get("If-None-Match"); v != "" {
		if etagListMatches(v, etag, false) {
			if read {
				return notModified
			}
			return preconditionFailed
		}
	} else if t, ok := parseHTTPDate(h.Get("If-Modified-Since")); ok && read && !modified.After(t) {
		return notModified
	}
	return proceed
}

// etagListMatches reports whether an If-Match or If-None-Match value names the
// ETag. The strong comparison of If-Match does not accept weak validators.
func etagListMatches(list, etag string, strong bool) bool {
	if strings.TrimSpace(list) == "*" {
		return true
	}
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if rest, weak := strings.CutPrefix(item, "W/"); weak {
			if strong {
				continue
			}
			item = rest
		}
		if strings.Trim(item, `"`) == etag {
			return true
		}
	}
	return false
}

// parseHTTPDate reads an HTTP date; an empty or malformed value is ignored.
func parseHTTPDate(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, false
	}
	t, err := http.ParseTime(v)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}
