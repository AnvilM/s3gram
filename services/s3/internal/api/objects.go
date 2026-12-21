package api

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"project/s3/internal/repo"
	"project/s3/internal/s3err"
	"project/s3/internal/service"
)

// objectOp handles the requests addressed to an object.
func (a *handler) objectOp(w http.ResponseWriter, r *http.Request, t target) error {
	if t.Query.Has("uploads") || t.Query.Has("uploadId") || t.Query.Has("partNumber") {
		return a.multipartOp(w, r, t)
	}
	if subresource(t.Query) != "" {
		return notImplemented()
	}
	switch r.Method {
	case http.MethodPut:
		if r.Header.Get("x-amz-copy-source") != "" {
			recordOf(r).op = "CopyObject"
			return a.copyObject(w, r, t)
		}
		recordOf(r).op = "PutObject"
		return a.putObject(w, r, t)
	case http.MethodGet, http.MethodHead:
		recordOf(r).op = "GetObject"
		if r.Method == http.MethodHead {
			recordOf(r).op = "HeadObject"
		}
		return a.getObject(w, r, t)
	case http.MethodDelete:
		recordOf(r).op = "DeleteObject"
		return a.deleteObject(w, r, t)
	}
	return methodNotAllowed()
}

// putObject serves PutObject.
func (a *handler) putObject(w http.ResponseWriter, r *http.Request, t target) error {
	req, err := newPutRequest(r)
	if err != nil {
		return err
	}
	res, err := a.svc.PutObject(r.Context(), service.PutParams{
		Bucket: t.Bucket,
		Key:    t.Key,
		Attrs:  req.attrs,
		Body:   req.body,
		Size:   req.size,
		Check:  req.check,
	})
	if err != nil {
		return err
	}
	w.Header().Set("ETag", quoteETag(res.ETag))
	w.WriteHeader(http.StatusOK)
	return nil
}

// deleteObject serves DeleteObject: 204 whether or not the key existed.
func (a *handler) deleteObject(w http.ResponseWriter, r *http.Request, t target) error {
	if err := a.svc.DeleteObject(r.Context(), t.Bucket, t.Key); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// getObject serves GetObject and HeadObject.
func (a *handler) getObject(w http.ResponseWriter, r *http.Request, t target) error {
	head := r.Method == http.MethodHead
	obj, manifest, err := a.svc.Object(r.Context(), t.Bucket, t.Key, !head)
	if err != nil {
		return err
	}
	h := w.Header()

	switch evaluateConditions(r.Header, r.Method, obj.ETag, obj.LastModified) {
	case notModified:
		h.Set("ETag", quoteETag(obj.ETag))
		h.Set("Last-Modified", httpTime(obj))
		return s3err.New(s3err.NotModified, "Not Modified")
	case preconditionFailed:
		return s3err.New(s3err.PreconditionFailed, "At least one of the pre-conditions you specified did not hold.")
	}

	start, length, partial, err := parseRange(r.Header.Get("Range"), obj.Size)
	if err != nil {
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", obj.Size))
		return err
	}

	// The first blob is opened before any header is written, so that a failure here is an error answer.
	var body io.ReadCloser = http.NoBody
	if !head {
		if body, err = a.svc.OpenRange(r.Context(), obj, manifest, start, length); err != nil {
			return err
		}
	}
	defer body.Close()
	// A download is counted with the bytes sent, an aborted one too.
	var n int64
	if !head {
		defer func() { a.svc.Downloaded(obj, n) }()
	}

	setObjectHeaders(h, obj)
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if partial {
		status = http.StatusPartialContent
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+length-1, obj.Size))
	}
	w.WriteHeader(status)
	if head {
		return nil
	}

	// INV OBJ-5: the response body is streamed, never held in memory.
	n, err = io.Copy(&flushWriter{w: w, rc: http.NewResponseController(w)}, body)
	// INV OBJ-12: a failure after the first byte aborts the connection; a short body is never a complete answer.
	if err != nil || n != length {
		slog.ErrorContext(r.Context(), "object read aborted", "bucket", t.Bucket, "written", n, "length", length, "err", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

// setObjectHeaders writes the headers that describe a stored object.
func setObjectHeaders(h http.Header, o repo.Object) {
	h.Set("Accept-Ranges", "bytes")
	h.Set("ETag", quoteETag(o.ETag))
	h.Set("Last-Modified", httpTime(o))
	h.Set("Content-Type", o.Attrs.ContentType)
	for name, v := range o.Attrs.Headers {
		h.Set(name, v)
	}
	for name, v := range o.Attrs.Metadata {
		h.Set(metaPrefix+name, v)
	}
}

// httpTime is the Last-Modified value of an object.
func httpTime(o repo.Object) string { return o.LastModified.UTC().Format(http.TimeFormat) }

// flushWriter flushes after every write so that the first bytes of an object reach the client at once.
type flushWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func (f *flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err == nil {
		_ = f.rc.Flush()
	}
	return n, err
}
