package api

import (
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
	"time"

	"project/s3/internal/repo"
	"project/s3/internal/s3err"
	"project/s3/internal/service"
)

type copyObjectResult struct {
	XMLName      xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ CopyObjectResult"`
	LastModified string   `xml:"LastModified"`
	ETag         string   `xml:"ETag"`
}

// copyObject serves CopyObject: PUT with x-amz-copy-source.
func (a *handler) copyObject(w http.ResponseWriter, r *http.Request, t target) error {
	srcBucket, srcKey, err := parseCopySource(r.Header.Get("x-amz-copy-source"))
	if err != nil {
		return err
	}
	var replace bool
	switch strings.ToUpper(strings.TrimSpace(r.Header.Get("x-amz-metadata-directive"))) {
	case "", "COPY":
	case "REPLACE":
		replace = true
	default:
		return invalidArgument("Unknown metadata directive.")
	}
	var attrs repo.Attrs
	if replace {
		if attrs, err = attrsOf(r.Header); err != nil {
			return err
		}
	}
	res, err := a.svc.CopyObject(r.Context(), service.CopyParams{
		SrcBucket: srcBucket,
		SrcKey:    srcKey,
		Bucket:    t.Bucket,
		Key:       t.Key,
		Replace:   replace,
		Attrs:     attrs,
		Check:     func(src repo.Object) error { return evaluateCopyConditions(r.Header, src.ETag, src.LastModified) },
	})
	if err != nil {
		return err
	}
	return writeXML(w, http.StatusOK, copyObjectResult{LastModified: formatTime(res.LastModified), ETag: quoteETag(res.ETag)})
}

// parseCopySource reads x-amz-copy-source: a URL-encoded /bucket/key, with or without the leading slash.
func parseCopySource(v string) (string, []byte, error) {
	raw, query, _ := strings.Cut(strings.TrimSpace(v), "?")
	if strings.Contains(query, "versionId") {
		return "", nil, notImplemented()
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "", nil, invalidArgument("Copy Source must mention the source bucket and key: sourcebucket/sourcekey")
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(decoded, "/"), "/")
	if bucket == "" || key == "" {
		return "", nil, invalidArgument("Copy Source must mention the source bucket and key: sourcebucket/sourcekey")
	}
	return bucket, []byte(key), nil
}

// evaluateCopyConditions applies the x-amz-copy-source-if-* headers to the source; every failed one is PreconditionFailed.
func evaluateCopyConditions(h http.Header, etag string, modified time.Time) error {
	modified = modified.UTC().Truncate(time.Second)
	failed := s3err.New(s3err.PreconditionFailed, "At least one of the pre-conditions you specified did not hold.")

	if v := h.Get("x-amz-copy-source-if-match"); v != "" {
		if !etagListMatches(v, etag, true) {
			return failed
		}
	} else if t, ok := parseHTTPDate(h.Get("x-amz-copy-source-if-unmodified-since")); ok && modified.After(t) {
		return failed
	}
	if v := h.Get("x-amz-copy-source-if-none-match"); v != "" {
		if etagListMatches(v, etag, false) {
			return failed
		}
	} else if t, ok := parseHTTPDate(h.Get("x-amz-copy-source-if-modified-since")); ok && !modified.After(t) {
		return failed
	}
	return nil
}
