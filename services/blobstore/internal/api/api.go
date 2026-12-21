// Package api exposes the internal HTTP API of blobstore.
package api

import (
	"context"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/service"
)

type handler struct {
	svc        *service.Service
	namespaces *service.PoolHealth
	stats      *service.Stats
	pingWait   time.Duration
}

// New builds the blobstore HTTP handler.
func New(svc *service.Service, namespaces *service.PoolHealth, stats *service.Stats) http.Handler {
	a := &handler{svc: svc, namespaces: namespaces, stats: stats, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	mux.HandleFunc("PUT /internal/v1/blobs/{id}", httpx.Handle(a.putBlob))
	mux.HandleFunc("GET /internal/v1/blobs/{id}", httpx.Handle(a.getBlob))
	mux.HandleFunc("DELETE /internal/v1/blobs/{id}", httpx.Handle(a.deleteBlob))
	mux.HandleFunc("GET /internal/v1/capacity", httpx.Handle(a.capacity))
	mux.HandleFunc("GET /internal/v1/blob-states", httpx.Handle(a.blobStates))
	mux.HandleFunc("GET /ctl/v1/storage/namespaces", httpx.Handle(a.listNamespaces))
	mux.HandleFunc("GET /ctl/v1/storage/namespaces/default", httpx.Handle(a.getNamespace))
	mux.HandleFunc("PUT /ctl/v1/storage/namespaces/default", httpx.Handle(a.putNamespace))
	mux.HandleFunc("GET /ctl/v1/storage/namespaces/buckets/{bucket}", httpx.Handle(a.getNamespace))
	mux.HandleFunc("PUT /ctl/v1/storage/namespaces/buckets/{bucket}", httpx.Handle(a.putNamespace))
	mux.HandleFunc("DELETE /ctl/v1/storage/namespaces/buckets/{bucket}", httpx.Handle(a.deleteNamespace))
	mux.HandleFunc("GET /ctl/v1/storage/usage", httpx.Handle(a.usage))
	mux.HandleFunc("GET /ctl/v1/storage/stats", httpx.Handle(a.storageStats))
	mux.HandleFunc("GET /ctl/v1/storage/stats/series", httpx.Handle(a.statsSeries))
	mux.Handle("/", httpx.NotFoundHandler())
	return mux
}

type putResponse struct {
	ID     string `json:"id"`
	Size   int64  `json:"size"`
	MD5    string `json:"md5"`
	SHA256 string `json:"sha256"`
}

func (a *handler) healthz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), a.pingWait)
	defer cancel()
	if err := a.svc.Health(ctx); err != nil {
		slog.ErrorContext(r.Context(), "health check failed", "err", err)
		return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "database unavailable")
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

type capacityResponse struct {
	// RetryAfterMS is the wait until a new write can be sent; 0 when it can be sent now.
	RetryAfterMS int64 `json:"retry_after_ms"`
}

// queryBucket reads the required query parameter bucket.
func queryBucket(r *http.Request) (string, error) {
	var problems httpx.Problems
	bucket := r.URL.Query().Get("bucket")
	service.ValidateBucket(&problems, "bucket", bucket)
	return bucket, problems.Err()
}

func (a *handler) capacity(w http.ResponseWriter, r *http.Request) error {
	bucket, err := queryBucket(r)
	if err != nil {
		return err
	}
	wait, err := a.svc.Capacity(r.Context(), bucket)
	if err != nil {
		return err
	}
	ms := int64((wait + time.Millisecond - 1) / time.Millisecond)
	httpx.WriteJSON(w, http.StatusOK, capacityResponse{RetryAfterMS: ms})
	return nil
}

func (a *handler) putBlob(w http.ResponseWriter, r *http.Request) error {
	id, err := blobID(r)
	if err != nil {
		return err
	}
	bucket, err := queryBucket(r)
	if err != nil {
		return err
	}
	res, err := a.svc.Write(r.Context(), bucket, id, r.Body)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, putResponse{
		ID:     id.String(),
		Size:   res.Size,
		MD5:    hex.EncodeToString(res.MD5),
		SHA256: hex.EncodeToString(res.SHA256),
	})
	return nil
}

func (a *handler) getBlob(w http.ResponseWriter, r *http.Request) error {
	id, err := blobID(r)
	if err != nil {
		return err
	}
	offset, length, err := parseRange(r)
	if err != nil {
		return err
	}
	stream, err := a.svc.Read(r.Context(), id, offset, length)
	if err != nil {
		return err
	}
	defer stream.Body.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(stream.Length, 10))
	w.WriteHeader(http.StatusOK)
	n, err := io.Copy(&flushWriter{w: w, rc: http.NewResponseController(w)}, stream.Body)
	// A failure after the first byte aborts the connection: the caller never sees a short body as complete.
	if err != nil || n != stream.Length {
		slog.ErrorContext(r.Context(), "blob read aborted", "blob_id", id, "written", n, "length", stream.Length, "err", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (a *handler) deleteBlob(w http.ResponseWriter, r *http.Request) error {
	id, err := blobID(r)
	if err != nil {
		return err
	}
	if err := a.svc.Delete(r.Context(), id); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

// blobID reads the blob id of the path; only the canonical lower-case form is accepted.
func blobID(r *http.Request) (uuid.UUID, error) {
	s := r.PathValue("id")
	id, err := uuid.Parse(s)
	if err != nil || id.String() != s {
		return uuid.Nil, httpx.NotFound("not found")
	}
	return id, nil
}

// parseRange reads the offset and length query parameters; length is -1 when absent.
func parseRange(r *http.Request) (offset, length int64, err error) {
	q := r.URL.Query()
	length = -1
	var problems httpx.Problems
	if v := q.Get("offset"); v != "" {
		n, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || n < 0 {
			problems.Add("offset", "must be a non-negative integer")
		}
		offset = n
	}
	if v := q.Get("length"); v != "" {
		n, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || n <= 0 {
			problems.Add("length", "must be a positive integer")
		}
		length = n
	}
	return offset, length, problems.Err()
}

// flushWriter flushes after every write so that the first bytes of a read reach the caller at once.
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

// maxStatesLimit is the largest and the default page of blob states.
const maxStatesLimit = 500

type blobStateItem struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Revision int64  `json:"revision"`
}

type blobStatesResponse struct {
	Items []blobStateItem `json:"items"`
	// Next is the value of after for the next page; empty on the last page.
	Next string `json:"next"`
	// Watermark is set on the first page: every change up to this revision is visible in the pages.
	Watermark int64 `json:"watermark"`
}

func (a *handler) blobStates(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	after, limit := uuid.Nil, maxStatesLimit
	var problems httpx.Problems
	if v := q.Get("after"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			problems.Add("after", "must be a UUID")
		}
		after = id
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxStatesLimit {
			problems.Addf("limit", "must be between 1 and %d", maxStatesLimit)
		}
		limit = n
	}
	if err := problems.Err(); err != nil {
		return err
	}
	page, err := a.svc.BlobStates(r.Context(), after, limit)
	if err != nil {
		return err
	}
	out := blobStatesResponse{Items: make([]blobStateItem, len(page.Items)), Watermark: page.Watermark}
	for i, s := range page.Items {
		out.Items[i] = blobStateItem{ID: s.ID.String(), State: s.State, Revision: s.Revision}
	}
	if page.Next != uuid.Nil {
		out.Next = page.Next.String()
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
