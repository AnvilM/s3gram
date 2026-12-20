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
	"project/tgpool/internal/registry"
	"project/tgpool/internal/service"
)

// maxJSONBody bounds the JSON bodies of the API.
const maxJSONBody = 4096

// maxRegistryBody bounds a registry document that is imported.
const maxRegistryBody = 8 << 20

type handler struct {
	svc      *service.Service
	admin    *service.Admin
	pingWait time.Duration
}

// New builds the tgpool HTTP handler.
func New(svc *service.Service, admin *service.Admin) http.Handler {
	a := &handler{svc: svc, admin: admin, pingWait: 3 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.Handle(a.healthz))
	// INV TGP-7: every route except /healthz is under /internal/v1/ or /admin/v1/pool; only /admin/v1/pool is published by the gateway.
	mux.HandleFunc("POST /internal/v1/files", httpx.Handle(a.putFile))
	mux.HandleFunc("POST /internal/v1/files/copy", httpx.Handle(a.copyFile))
	mux.HandleFunc("POST /internal/v1/files/read", httpx.Handle(a.readFile))
	mux.HandleFunc("POST /internal/v1/files/delete", httpx.Handle(a.deleteFile))
	mux.HandleFunc("GET /internal/v1/pool/health", httpx.Handle(a.poolHealth))
	mux.HandleFunc("GET /internal/v1/control/targets", httpx.Handle(a.controlTargets))
	mux.HandleFunc("POST /internal/v1/control/files", httpx.Handle(a.putControlFile))
	mux.HandleFunc("POST /internal/v1/control/pin", httpx.Handle(a.pin))
	mux.HandleFunc("POST /internal/v1/control/unpin", httpx.Handle(a.unpin))
	mux.HandleFunc("GET /internal/v1/control/pinned", httpx.Handle(a.pinned))
	mux.HandleFunc("GET /internal/v1/registry", httpx.Handle(a.exportRegistry))
	mux.HandleFunc("PUT /internal/v1/registry", httpx.Handle(a.importRegistry))
	a.registerAdmin(mux)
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

type avoidPair struct {
	BotID  int64 `json:"bot_id"`
	ChatID int64 `json:"chat_id"`
}

type copyRequest struct {
	Source driver.Location `json:"source"`
	Size   int64           `json:"size"`
	Pool   string          `json:"pool"`
	Avoid  []avoidPair     `json:"avoid"`
}

type controlTargetsResponse struct {
	Items []driver.ControlTarget `json:"items"`
}

type pinnedResponse struct {
	Items    []driver.PinnedFile    `json:"items"`
	Failures []driver.PinnedFailure `json:"failures"`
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
	opts, err := parsePutOptions(r)
	if err != nil {
		return err
	}
	st, err := a.svc.Put(r.Context(), r.Body, r.ContentLength, opts)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

func (a *handler) poolHealth(w http.ResponseWriter, r *http.Request) error {
	httpx.WriteJSON(w, http.StatusOK, a.admin.PoolHealth())
	return nil
}

func (a *handler) copyFile(w http.ResponseWriter, r *http.Request) error {
	var req copyRequest
	if err := httpx.DecodeJSON(w, r, &req, maxJSONBody); err != nil {
		return err
	}
	avoid := make([]driver.Pair, len(req.Avoid))
	for i, p := range req.Avoid {
		avoid[i] = driver.Pair{BotID: p.BotID, ChatID: p.ChatID}
	}
	st, err := a.svc.Copy(r.Context(), service.CopyRequest{Source: req.Source, Size: req.Size, Pool: req.Pool, Avoid: avoid})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

func (a *handler) controlTargets(w http.ResponseWriter, r *http.Request) error {
	items := a.svc.ControlTargets()
	if items == nil {
		items = []driver.ControlTarget{}
	}
	httpx.WriteJSON(w, http.StatusOK, controlTargetsResponse{Items: items})
	return nil
}

func (a *handler) putControlFile(w http.ResponseWriter, r *http.Request) error {
	chatID, err := strconv.ParseInt(r.URL.Query().Get("chat_id"), 10, 64)
	if err != nil {
		var problems httpx.Problems
		problems.Add("chat_id", "required, a control chat id")
		return problems.Err()
	}
	st, err := a.svc.PutControl(r.Context(), chatID, r.Body, r.ContentLength)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, storedResponse{Location: st.Location, Size: st.Size})
	return nil
}

func (a *handler) exportRegistry(w http.ResponseWriter, r *http.Request) error {
	httpx.WriteJSON(w, http.StatusOK, a.admin.ExportRegistry())
	return nil
}

func (a *handler) importRegistry(w http.ResponseWriter, r *http.Request) error {
	var doc registry.Document
	if err := httpx.DecodeJSON(w, r, &doc, maxRegistryBody); err != nil {
		return err
	}
	if err := a.admin.ImportRegistry(r.Context(), doc); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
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
	items, failures := a.svc.Pinned(r.Context())
	httpx.WriteJSON(w, http.StatusOK, pinnedResponse{Items: items, Failures: failures})
	return nil
}

// parsePutOptions reads the purpose, pool and avoid query parameters of an upload.
func parsePutOptions(r *http.Request) (driver.PutOptions, error) {
	q := r.URL.Query()
	var problems httpx.Problems
	purpose := driver.Purpose(q.Get("purpose"))
	switch purpose {
	case driver.PurposeIngest, driver.PurposeReplicate:
	default:
		problems.Add("purpose", "must be ingest or replicate")
	}
	pool := q.Get("pool")
	registry.ValidateRole(&problems, "pool", pool)
	avoid, avoidProblems := parseAvoid(q["avoid"])
	problems = append(problems, avoidProblems...)
	if err := problems.Err(); err != nil {
		return driver.PutOptions{}, err
	}
	return driver.PutOptions{Purpose: purpose, Pool: pool, Avoid: avoid}, nil
}

// parseAvoid reads the repeated avoid=<bot_id>:<chat_id> query parameter.
func parseAvoid(values []string) ([]driver.Pair, httpx.Problems) {
	var out []driver.Pair
	var problems httpx.Problems
	for _, v := range values {
		bot, chat, ok := strings.Cut(v, ":")
		b, errBot := strconv.ParseInt(bot, 10, 64)
		c, errChat := strconv.ParseInt(chat, 10, 64)
		if !ok || errBot != nil || errChat != nil {
			problems.Add("avoid", "must be <bot_id>:<chat_id>")
			continue
		}
		out = append(out, driver.Pair{BotID: b, ChatID: c})
	}
	return out, problems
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
