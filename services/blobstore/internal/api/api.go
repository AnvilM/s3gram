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
	svc      *service.Service
	pingWait time.Duration
}

// New builds the blobstore HTTP handler.
func New(svc *service.Service) http.Handler {
	a := &handler{svc: svc, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	mux.HandleFunc("PUT /internal/v1/blobs/{id}", httpx.Handle(a.putBlob))
	mux.HandleFunc("GET /internal/v1/blobs/{id}", httpx.Handle(a.getBlob))
	mux.HandleFunc("DELETE /internal/v1/blobs/{id}", httpx.Handle(a.deleteBlob))
	mux.HandleFunc("GET /admin/v1/storage/usage", httpx.Handle(a.usage))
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

func (a *handler) putBlob(w http.ResponseWriter, r *http.Request) error {
	id, err := blobID(r)
	if err != nil {
		return err
	}
	res, err := a.svc.Write(r.Context(), id, r.Body)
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
