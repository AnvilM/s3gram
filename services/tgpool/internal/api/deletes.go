package api

import (
	"net/http"
	"strconv"

	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/repo"
	"project/tgpool/internal/service"
)

// Page sizes of the list of the deletion queue.
const (
	defaultListLimit = 100
	maxListLimit     = 1000
)

type deletesResponse struct {
	Items []service.DeleteItem `json:"items"`
	// NextCursor is the cursor of the next page; empty on the last page.
	NextCursor string `json:"next_cursor"`
}

func (a *handler) listDeletes(w http.ResponseWriter, r *http.Request) error {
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
	items, next, err := a.ctl.Deletes(r.Context(), state, after, limit)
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

func (a *handler) deleteCounts(w http.ResponseWriter, r *http.Request) error {
	items, err := a.ctl.DeleteCounts(r.Context())
	if err != nil {
		return err
	}
	writeList(w, items)
	return nil
}

func (a *handler) deleteErrors(w http.ResponseWriter, r *http.Request) error {
	items, err := a.ctl.DeleteErrors(r.Context())
	if err != nil {
		return err
	}
	writeList(w, items)
	return nil
}

func (a *handler) deleteQueue(w http.ResponseWriter, r *http.Request) error {
	out, err := a.ctl.DeleteQueue(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
