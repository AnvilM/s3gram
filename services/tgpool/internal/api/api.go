// Package api exposes the internal HTTP API of tgpool.
package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"project/tgpool/internal/cache"
	"project/tgpool/internal/driver"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/service"
)

// maxJSONBody bounds the JSON bodies of the API.
const maxJSONBody = 16 << 10

// CacheReader reads the use of the download cache.
type CacheReader interface {
	CacheUsage() (cache.Usage, error)
}

type handler struct {
	svc      *service.Service
	ctl      *service.Control
	cache    CacheReader
	pingWait time.Duration
}

// New builds the tgpool HTTP handler.
func New(svc *service.Service, ctl *service.Control, cache CacheReader) http.Handler {
	a := &handler{svc: svc, ctl: ctl, cache: cache, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	// INV TGP-7: every route except /healthz is under /internal/v1/ or /ctl/v1/pool; only /ctl/v1/pool is published by the gateway.
	mux.HandleFunc("POST /internal/v1/files", httpx.Handle(a.putFile))
	mux.HandleFunc("POST /internal/v1/files/copy", httpx.Handle(a.copyFile))
	mux.HandleFunc("POST /internal/v1/files/read", httpx.Handle(a.readFile))
	mux.HandleFunc("POST /internal/v1/files/delete", httpx.Handle(a.deleteFile))
	mux.HandleFunc("GET /internal/v1/pool/health", httpx.Handle(a.poolHealth))
	mux.HandleFunc("GET /internal/v1/capacity", httpx.Handle(a.capacity))
	a.registerCtl(mux)
	mux.Handle("/", httpx.NotFoundHandler())
	return mux
}

type locationRequest struct {
	Location driver.Location `json:"location"`
}

type readRequest struct {
	Location driver.Location `json:"location"`
	Offset   int64           `json:"offset"`
	Length   *int64          `json:"length"`
}

type copyRequest struct {
	Source        driver.Location `json:"source"`
	Size          int64           `json:"size"`
	BotIDs        []int64         `json:"bot_ids"`
	TargetChatIDs []int64         `json:"target_chat_ids"`
}

type storedResponse struct {
	Location driver.Location `json:"location"`
	Size     int64           `json:"size"`
}

func (a *handler) healthz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), a.pingWait)
	defer cancel()
	if err := a.svc.Health(ctx); err != nil {
		slog.ErrorContext(r.Context(), "health check failed", "err", err)
		return httpx.UpstreamUnavailable(http.StatusServiceUnavailable, "storage unavailable")
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

func (a *handler) putFile(w http.ResponseWriter, r *http.Request) error {
	to, err := queryLists(r)
	if err != nil {
		return err
	}
	st, err := a.svc.Put(r.Context(), r.Body, r.ContentLength, to)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

func (a *handler) poolHealth(w http.ResponseWriter, r *http.Request) error {
	httpx.WriteJSON(w, http.StatusOK, a.ctl.PoolHealth())
	return nil
}

// queryLists reads the required query parameters bot_ids and chat_ids, each a comma separated list of ids.
func queryLists(r *http.Request) (driver.Lists, error) {
	var problems httpx.Problems
	q := r.URL.Query()
	to := driver.Lists{
		BotIDs:  parseIDs(&problems, "bot_ids", q.Get("bot_ids")),
		ChatIDs: parseIDs(&problems, "chat_ids", q.Get("chat_ids")),
	}
	return to, problems.Err()
}

// parseIDs parses a comma separated list of non-zero ids and adds a problem when it is absent or malformed.
func parseIDs(problems *httpx.Problems, field, value string) []int64 {
	if value == "" {
		problems.Add(field, "required")
		return nil
	}
	var out []int64
	for _, part := range strings.Split(value, ",") {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id == 0 {
			problems.Add(field, "must be a comma separated list of ids")
			return nil
		}
		out = append(out, id)
	}
	return out
}

type capacityResponse struct {
	// RetryAfterMS is the wait until a send slot is free; 0 when one is free now.
	RetryAfterMS int64 `json:"retry_after_ms"`
}

func (a *handler) capacity(w http.ResponseWriter, r *http.Request) error {
	to, err := queryLists(r)
	if err != nil {
		return err
	}
	wait, err := a.ctl.Capacity(to)
	if err != nil {
		return err
	}
	ms := int64((wait + time.Millisecond - 1) / time.Millisecond)
	httpx.WriteJSON(w, http.StatusOK, capacityResponse{RetryAfterMS: ms})
	return nil
}

func (a *handler) copyFile(w http.ResponseWriter, r *http.Request) error {
	var req copyRequest
	if err := httpx.DecodeJSON(w, r, &req, maxJSONBody); err != nil {
		return err
	}
	st, err := a.svc.Copy(r.Context(), service.CopyRequest{Source: req.Source, Size: req.Size, BotIDs: req.BotIDs, TargetChatIDs: req.TargetChatIDs})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

func (a *handler) readFile(w http.ResponseWriter, r *http.Request) error {
	var req readRequest
	if err := httpx.DecodeJSON(w, r, &req, maxJSONBody); err != nil {
		return err
	}
	var problems httpx.Problems
	if req.Offset < 0 {
		problems.Add("offset", "must not be negative")
	}
	length := int64(-1)
	if req.Length != nil {
		if *req.Length <= 0 {
			problems.Add("length", "must be positive")
		} else {
			length = *req.Length
		}
	}
	if err := problems.Err(); err != nil {
		return err
	}
	stream, err := a.svc.Read(r.Context(), req.Location, req.Offset, length)
	if err != nil {
		return err
	}
	defer stream.Body.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(stream.Length, 10))
	w.WriteHeader(http.StatusOK)
	n, err := io.Copy(&flushWriter{w: w, rc: http.NewResponseController(w)}, stream.Body)
	// INV TGP-9: the answer has an exact Content-Length; a failure after the first byte aborts the connection.
	if err != nil || n != stream.Length {
		slog.ErrorContext(r.Context(), "read aborted", "written", n, "length", stream.Length, "err", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (a *handler) deleteFile(w http.ResponseWriter, r *http.Request) error {
	var req locationRequest
	if err := httpx.DecodeJSON(w, r, &req, maxJSONBody); err != nil {
		return err
	}
	if err := a.svc.Delete(r.Context(), req.Location); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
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
