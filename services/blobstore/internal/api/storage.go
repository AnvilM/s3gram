package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/repo"
	"project/blobstore/internal/service"
)

// listResponse is the answer of a list.
type listResponse[T any] struct {
	Items []T `json:"items"`
}

type historyResponse struct {
	Points []service.HistoryPoint `json:"points"`
}

// requireMaster refuses a request whose trusted identity header is not "master".
func requireMaster(r *http.Request) error {
	switch r.Header.Get("X-Owner-Id") {
	case "":
		return httpx.Unauthorized("authentication required")
	case "master":
		return nil
	}
	return httpx.Forbidden("forbidden")
}

// storageRoutes adds the routes that answer what is computed from the data of the storage.
func (a *handler) storageRoutes(mux *http.ServeMux) {
	route := func(path string, h httpx.HandlerFunc) {
		mux.HandleFunc("GET /ctl/v1/storage"+path, httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			if err := requireMaster(r); err != nil {
				return err
			}
			return h(w, r)
		}))
	}
	route("/files", a.files)
	route("/files/pending-groups", serveList(a.svc.PendingGroups))
	route("/blobs/counts", serveList(a.svc.BlobCounts))
	route("/replication/copies", serveList(a.svc.CopyCounts))
	route("/replication/missing", serveObject(a.svc.MissingCopies))
	route("/replication/namespaces", serveList(a.svc.NamespaceReplication))
	route("/repair", serveObject(a.svc.Repair))
	route("/purge", serveObject(a.svc.Purge))
	route("/packing", serveObject(a.svc.Packing))
	route("/bytes", serveObject(a.svc.Bytes))
	route("/outbox", serveObject(a.svc.EventOutbox))
	route("/history", a.history)
}

// serveList answers with the items that read returns.
func serveList[T any](read func(context.Context) ([]T, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		items, err := read(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, listResponse[T]{Items: items})
		return nil
	}
}

// serveObject answers with what read returns.
func serveObject[T any](read func(context.Context) (T, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		out, err := read(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, out)
		return nil
	}
}

// parseFileFilter reads the optional query parameters bot_id, chat_id and state.
func parseFileFilter(q url.Values) (repo.FileFilter, error) {
	var out repo.FileFilter
	var problems httpx.Problems
	id := func(name string) *int64 {
		v := q.Get(name)
		if v == "" {
			return nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			problems.Add(name, "must be an integer")
		}
		return &n
	}
	out.BotID, out.ChatID = id("bot_id"), id("chat_id")
	switch out.State = q.Get("state"); out.State {
	case "", repo.FileOK, repo.FileBad:
	default:
		problems.Add("state", "must be ok or bad")
	}
	return out, problems.Err()
}

func (a *handler) files(w http.ResponseWriter, r *http.Request) error {
	filter, err := parseFileFilter(r.URL.Query())
	if err != nil {
		return err
	}
	items, err := a.svc.Files(r.Context(), filter)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse[service.FileCount]{Items: items})
	return nil
}

func (a *handler) history(w http.ResponseWriter, r *http.Request) error {
	values := r.URL.Query()
	query := service.HistoryQuery{Metric: values.Get("metric"), Step: values.Get("step")}
	for _, field := range []struct {
		name string
		into *time.Time
	}{{"from", &query.From}, {"to", &query.To}} {
		t, err := time.Parse(time.RFC3339, values.Get(field.name))
		if err != nil {
			return httpx.ValidationFailed(httpx.Problem{Field: field.name, Problem: "must be an RFC 3339 time"})
		}
		*field.into = t
	}
	points, err := a.svc.History(r.Context(), query)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, historyResponse{Points: points})
	return nil
}
