package api

import (
	"net/http"

	"project/tgpool/internal/platform/httpx"
)

func (a *handler) cacheUsage(w http.ResponseWriter, _ *http.Request) error {
	out, err := a.cache.CacheUsage()
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
