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

	"project/tgpool/internal/driver"
	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/service"
)

// maxJSONBody bounds the JSON bodies of the API.
const maxJSONBody = 4096

type handler struct {
	svc      *service.Service
	pingWait time.Duration
}

// New builds the tgpool HTTP handler.
func New(svc *service.Service) http.Handler {
	a := &handler{svc: svc, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	// INV TGP-7: every route except /healthz is under /internal/v1/ and is never published.
	mux.HandleFunc("POST /internal/v1/files", httpx.Handle(a.putFile))
	mux.HandleFunc("POST /internal/v1/files/read", httpx.Handle(a.readFile))
	mux.HandleFunc("POST /internal/v1/files/delete", httpx.Handle(a.deleteFile))
	mux.HandleFunc("POST /internal/v1/control/files", httpx.Handle(a.putControlFile))
	mux.HandleFunc("POST /internal/v1/control/pin", httpx.Handle(a.pin))
	mux.HandleFunc("POST /internal/v1/control/unpin", httpx.Handle(a.unpin))
	mux.HandleFunc("GET /internal/v1/control/pinned", httpx.Handle(a.pinned))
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
	exclude, err := parseExclude(r.URL.Query()["exclude"])
	if err != nil {
		return err
	}
	st, err := a.svc.Put(r.Context(), r.Body, r.ContentLength, exclude)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

func (a *handler) putControlFile(w http.ResponseWriter, r *http.Request) error {
	st, err := a.svc.PutControl(r.Context(), r.Body, r.ContentLength)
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

func (a *handler) pin(w http.ResponseWriter, r *http.Request) error {
	var req locationRequest
	if err := httpx.DecodeJSON(w, r, &req, maxJSONBody); err != nil {
		return err
	}
	if err := a.svc.Pin(r.Context(), req.Location); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

func (a *handler) unpin(w http.ResponseWriter, r *http.Request) error {
	var req locationRequest
	if err := httpx.DecodeJSON(w, r, &req, maxJSONBody); err != nil {
		return err
	}
	if err := a.svc.Unpin(r.Context(), req.Location); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

func (a *handler) pinned(w http.ResponseWriter, r *http.Request) error {
	st, err := a.svc.Pinned(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

// parseExclude reads the repeated exclude=<bot_id>:<chat_id> query parameter.
func parseExclude(values []string) ([]driver.Pair, error) {
	var out []driver.Pair
	var problems httpx.Problems
	for _, v := range values {
		bot, chat, ok := strings.Cut(v, ":")
		b, errBot := strconv.ParseInt(bot, 10, 64)
		c, errChat := strconv.ParseInt(chat, 10, 64)
		if !ok || errBot != nil || errChat != nil {
			problems.Add("exclude", "must be <bot_id>:<chat_id>")
			continue
		}
		out = append(out, driver.Pair{BotID: b, ChatID: c})
	}
	return out, problems.Err()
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
