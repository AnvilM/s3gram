package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"project/s3/internal/platform/httpx"
	"project/s3/internal/platform/stats"
	"project/s3/internal/service"
)

// ctlPrefix is the one prefix of s3 that the gateway publishes on its main server.
const ctlPrefix = "/ctl/v1/s3"

// Page sizes of the lists of the statistics.
const (
	defaultListLimit = 100
	maxListLimit     = 1000
)

type ctlHandler struct {
	stats *service.Stats
}

type damagedResponse struct {
	Items []service.DamagedObject `json:"items"`
	// NextCursor is the cursor of the next page; empty on the last page.
	NextCursor string `json:"next_cursor"`
}

type accessResponse struct {
	Items []service.ObjectAccess `json:"items"`
	// NextCursor is the cursor of the next page; empty on the last page.
	NextCursor string `json:"next_cursor"`
}

// NewCtl builds the handler of the management routes. It has a server of its own: every path of the S3 server
// can name an object, the ones below ctlPrefix included.
//
// INV OBJ-17: these routes are served only here and require the master caller kind.
func NewCtl(stats *service.Stats) http.Handler {
	a := &ctlHandler{stats: stats}
	mux := http.NewServeMux()
	route := func(pattern string, h httpx.HandlerFunc) {
		mux.HandleFunc(pattern, httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			if err := requireMaster(r); err != nil {
				return err
			}
			return h(w, r)
		}))
	}
	route("GET "+ctlPrefix+"/stats", a.catalogStats)
	route("GET "+ctlPrefix+"/stats/damaged", a.damagedObjects)
	route("GET "+ctlPrefix+"/stats/objects", a.accessedObjects)
	route("GET "+ctlPrefix+"/stats/series", a.statsSeries)
	mux.Handle("/", httpx.NotFoundHandler())
	return mux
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
	limit = parsePageLimit(q, &problems)
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			problems.Add("cursor", "is not a cursor of this list")
		}
		after = n
	}
	return after, limit, problems.Err()
}

// parsePageLimit reads the page size of a list.
func parsePageLimit(q url.Values, problems *httpx.Problems) int {
	v := q.Get("limit")
	if v == "" {
		return defaultListLimit
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > maxListLimit {
		problems.Addf("limit", "must be between 1 and %d", maxListLimit)
	}
	return n
}

// parseAccessQuery reads order, limit and cursor of the list of object access. The cursor is the sort value and
// the object id of the last row of a page, joined by a colon.
func parseAccessQuery(r *http.Request) (order string, after *service.AccessCursor, limit int, err error) {
	q := r.URL.Query()
	var problems httpx.Problems
	limit = parsePageLimit(q, &problems)
	switch order = q.Get("order"); order {
	case "":
		order = service.OrderDownloads
	case service.OrderDownloads, service.OrderBytesOut, service.OrderLastAccessed:
	default:
		problems.Add("order", "must be downloads, bytes_out or last_accessed")
	}
	if v := q.Get("cursor"); v != "" {
		value, id, _ := strings.Cut(v, ":")
		sortValue, valueErr := strconv.ParseInt(value, 10, 64)
		objectID, idErr := strconv.ParseInt(id, 10, 64)
		if valueErr != nil || idErr != nil {
			problems.Add("cursor", "is not a cursor of this list")
		}
		after = &service.AccessCursor{SortValue: sortValue, ID: objectID}
	}
	return order, after, limit, problems.Err()
}

func (a *ctlHandler) catalogStats(w http.ResponseWriter, r *http.Request) error {
	out, err := a.stats.Catalog(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *ctlHandler) damagedObjects(w http.ResponseWriter, r *http.Request) error {
	after, limit, err := parsePage(r)
	if err != nil {
		return err
	}
	items, next, err := a.stats.Damaged(r.Context(), after, limit)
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

func (a *ctlHandler) accessedObjects(w http.ResponseWriter, r *http.Request) error {
	order, after, limit, err := parseAccessQuery(r)
	if err != nil {
		return err
	}
	items, next, err := a.stats.Objects(r.Context(), order, after, limit)
	if err != nil {
		return err
	}
	out := accessResponse{Items: items}
	if next != nil {
		out.NextCursor = strconv.FormatInt(next.SortValue, 10) + ":" + strconv.FormatInt(next.ID, 10)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *ctlHandler) statsSeries(w http.ResponseWriter, r *http.Request) error {
	query, err := stats.ParseQuery(r.URL.Query())
	if err != nil {
		return seriesError(err)
	}
	out, err := a.stats.Series(r.Context(), query)
	if err != nil {
		return seriesError(err)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

// seriesError turns a parameter that a series cannot answer into a validation failure.
func seriesError(err error) error {
	var invalid *stats.QueryError
	if errors.As(err, &invalid) {
		return httpx.ValidationFailed(httpx.Problem{Field: invalid.Field, Problem: invalid.Problem})
	}
	return err
}
