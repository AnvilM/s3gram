package api

import (
	"errors"
	"net/http"

	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/platform/stats"
)

func (a *handler) storageStats(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	out, err := a.stats.Storage(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *handler) statsSeries(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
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
