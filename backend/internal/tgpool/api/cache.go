package api

import (
	"net/http"

	"s3gram/internal/platform/httpx"
)

func (a *Handler) cacheUsage(w http.ResponseWriter, _ *http.Request) error {
	out, err := a.cache.CacheUsage()
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
