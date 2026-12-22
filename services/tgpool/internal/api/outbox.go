package api

import (
	"net/http"

	"project/tgpool/internal/platform/httpx"
)

func (a *handler) outbox(w http.ResponseWriter, r *http.Request) error {
	out, err := a.ctl.Outbox(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
