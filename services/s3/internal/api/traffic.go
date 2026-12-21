package api

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"project/s3/internal/platform/httpx"
	"project/s3/internal/platform/stats"
	"project/s3/internal/s3err"
	"project/s3/internal/service"
)

// opUnknown is the operation of a request that matched none.
const opUnknown = "Unknown"

// ownerPrefix precedes the access key id in the identity header of an S3 request.
const ownerPrefix = "account:"

// requestRecord collects what is counted about one request.
type requestRecord struct {
	op     string
	bucket string
	// code is the S3 error code of an error answer.
	code string
	// bucketSeen is set when an operation found its bucket.
	bucketSeen bool
	// decoded counts the bytes of an aws-chunked body after decoding; nil for any other body.
	decoded *countingReader
	// skip leaves the request out.
	skip bool
}

type recordKey struct{}

// recordOf returns the record of a request; one that nobody reads when the request is not counted.
func recordOf(r *http.Request) *requestRecord {
	if rec, ok := r.Context().Value(recordKey{}).(*requestRecord); ok {
		return rec
	}
	return &requestRecord{}
}

type countingReader struct {
	io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += int64(n)
	return n, err
}

type countingBody struct {
	countingReader
	io.Closer
}

type countingWriter struct {
	http.ResponseWriter
	status int
	n      int64
}

func (w *countingWriter) WriteHeader(status int) {
	if w.status == 0 && status >= http.StatusOK {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *countingWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.n += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the flushing of the underlying writer.
func (w *countingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// RecordRequests counts every S3 request in table, one whose answer is aborted included.
func RecordRequests(recorder *stats.Recorder, table *stats.Table) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &requestRecord{op: opUnknown}
			ctx := context.WithValue(r.Context(), recordKey{}, rec)
			r = r.WithContext(service.WithBucketSeen(ctx, &rec.bucketSeen))
			body := &countingBody{countingReader: countingReader{Reader: r.Body}, Closer: r.Body}
			r.Body = body
			cw := &countingWriter{ResponseWriter: w}
			completed := false
			defer func() {
				if rec.skip {
					return
				}
				status := cw.status
				if status == 0 {
					status = http.StatusOK
					if !completed {
						status = http.StatusInternalServerError
					}
				}
				in := body.n
				if rec.decoded != nil {
					in = rec.decoded.n
				}
				// The key id is only recorded; it decides nothing (OBJ-7).
				keyID, ok := strings.CutPrefix(r.Header.Get("X-Owner-Id"), ownerPrefix)
				if !ok {
					keyID = ""
				}
				bucket := ""
				if rec.bucketExists(status) {
					bucket = rec.bucket
				}
				// INV OBJ-18: a record does no I/O and returns no error.
				recorder.Record(table, stats.Entry{
					Dimensions: []string{keyID, bucket, rec.op, strconv.Itoa(status), rec.code},
					Counters:   []int64{1, in, cw.n},
					Latency:    time.Since(start),
				})
			}()
			next.ServeHTTP(cw, r)
			completed = true
		})
	}
}

// bucketExists reports whether the answer shows that the named bucket exists.
func (rec *requestRecord) bucketExists(status int) bool {
	if rec.bucketSeen || status < http.StatusBadRequest {
		return true
	}
	switch rec.code {
	case s3err.NoSuchKey, s3err.NoSuchUpload, s3err.BucketNotEmpty, s3err.BucketAlreadyOwnedByYou:
		return true
	}
	return false
}
