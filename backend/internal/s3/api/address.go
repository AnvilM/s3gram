package api

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// target is what a request addresses: a bucket, and inside it a key.
type target struct {
	// Bucket is empty for the service root.
	Bucket string
	// Key is the decoded object key; it is meaningful when HasKey is set.
	Key    []byte
	HasKey bool
	Query  url.Values
}

// address reads the bucket and key of a request. Virtual-host addressing
// applies when a base domain is configured and the Host is <bucket>.<base domain>;
// otherwise the first path segment is the bucket and the rest is the key.
func (a *handler) address(r *http.Request) target {
	t := target{Query: r.URL.Query()}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if bucket, ok := a.virtualHost(r.Host); ok {
		t.Bucket = bucket
		if path != "" {
			t.Key, t.HasKey = []byte(path), true
		}
		return t
	}
	bucket, key, _ := strings.Cut(path, "/")
	t.Bucket = bucket
	if key != "" {
		t.Key, t.HasKey = []byte(key), true
	}
	return t
}

// virtualHost returns the bucket named by a Host of the form <bucket>.<base domain>.
func (a *handler) virtualHost(host string) (string, bool) {
	if a.baseDomain == "" {
		return "", false
	}
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	suffix := "." + a.baseDomain
	if len(host) <= len(suffix) || !strings.HasSuffix(host, suffix) {
		return "", false
	}
	return host[:len(host)-len(suffix)], true
}
