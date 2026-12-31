package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"s3gram/internal/platform/httpx"
	"s3gram/internal/s3/repo"
	"s3gram/internal/s3/service"
)

// ctlPrefix is the prefix of the management routes of s3.
const ctlPrefix = "/ctl/v1/s3"

// Page sizes of the paginated management lists.
const (
	defaultListLimit = 100
	maxListLimit     = 1000
)

// CtlHandler serves the management routes of the catalog.
type CtlHandler struct {
	catalog *service.Catalog
}

// cachedList is a list that is answered from a cached query.
type cachedList[T any] struct {
	Items       []T       `json:"items"`
	GeneratedAt time.Time `json:"generated_at"`
}

type damagedResponse struct {
	Items []service.DamagedObject `json:"items"`
	// NextCursor is the cursor of the next page; empty on the last page.
	NextCursor string `json:"next_cursor"`
}

// NewCtl creates a CtlHandler.
func NewCtl(catalog *service.Catalog) *CtlHandler {
	return &CtlHandler{catalog: catalog}
}

// Register adds the management routes. They belong to the HTTP listener only: on the S3 listener every path can
// name an object, the ones below ctlPrefix included.
//
// INV OBJ-17: these routes are served only on the HTTP listener and require the master caller kind.
func (a *CtlHandler) Register(mux *http.ServeMux) {
	catalog := a.catalog
	route := func(path string, h httpx.HandlerFunc) {
		mux.HandleFunc("GET "+ctlPrefix+path, httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			if err := requireMaster(r); err != nil {
				return err
			}
			return h(w, r)
		}))
	}
	route("/buckets", serveCachedList(catalog.Buckets))
	route("/buckets/{bucket}", a.bucket)
	route("/dedup", serveObject(catalog.Dedup))
	route("/size-classes", serveCachedList(catalog.SizeClasses))
	route("/content-types", serveCachedList(catalog.ContentTypes))
	route("/largest-objects", serveCachedList(catalog.LargestObjects))
	route("/damaged-objects", a.damagedObjects)
	route("/availability", serveObject(catalog.Availability))
	route("/multipart", serveObject(catalog.Multipart))
	route("/intents", serveObject(catalog.Intents))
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

// serveCachedList answers with the items that read returns and the time they were computed.
func serveCachedList[T any](read func(context.Context) ([]T, time.Time, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		items, at, err := read(r.Context())
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, cachedList[T]{Items: items, GeneratedAt: at})
		return nil
	}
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

// parsePage reads limit and cursor of a list; after is 0 for the first page.
func parsePage(r *http.Request) (after int64, limit int, err error) {
	q := r.URL.Query()
	var problems httpx.Problems
	limit = defaultListLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxListLimit {
			problems.Addf("limit", "must be between 1 and %d", maxListLimit)
		}
		limit = n
	}
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			problems.Add("cursor", "is not a cursor of this list")
		}
		after = n
	}
	return after, limit, problems.Err()
}

func (a *CtlHandler) bucket(w http.ResponseWriter, r *http.Request) error {
	out, err := a.catalog.Bucket(r.Context(), r.PathValue("bucket"))
	if errors.Is(err, repo.ErrBucketNotFound) {
		return httpx.NotFound("bucket not found")
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *CtlHandler) damagedObjects(w http.ResponseWriter, r *http.Request) error {
	after, limit, err := parsePage(r)
	if err != nil {
		return err
	}
	items, next, err := a.catalog.Damaged(r.Context(), after, limit)
	if err != nil {
		return err
	}
	out := damagedResponse{Items: items}
	if next != 0 {
		out.NextCursor = strconv.FormatInt(next, 10)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
