package api

import (
	"errors"
	"net/http"
	"strconv"

	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/platform/stats"
	"project/tgpool/internal/repo"
	"project/tgpool/internal/service"
)

// Page sizes of the lists of the statistics.
const (
	defaultListLimit = 100
	maxListLimit     = 1000
)

type deletesResponse struct {
	Items []service.DeleteItem `json:"items"`
	// NextCursor is the cursor of the next page; empty on the last page.
	NextCursor string `json:"next_cursor"`
}

func (a *handler) poolStats(w http.ResponseWriter, r *http.Request) error {
	out, err := a.stats.Pool(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *handler) statsDeletes(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var problems httpx.Problems
	state := q.Get("state")
	switch state {
	case repo.DeletePending, repo.DeleteParked, repo.DeleteFailed:
	default:
		problems.Add("state", "must be failed, parked or pending")
	}
	limit := defaultListLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxListLimit {
			problems.Addf("limit", "must be between 1 and %d", maxListLimit)
		}
		limit = n
	}
	var after int64
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			problems.Add("cursor", "is not a cursor of this list")
		}
		after = n
	}
	if err := problems.Err(); err != nil {
		return err
	}
	items, next, err := a.stats.Deletes(r.Context(), state, after, limit)
	if err != nil {
		return err
	}
	out := deletesResponse{Items: items}
	if next != 0 {
		out.NextCursor = strconv.FormatInt(next, 10)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *handler) statsSeries(w http.ResponseWriter, r *http.Request) error {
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
