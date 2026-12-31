package api

import "net/http"

func (a *Handler) pairLimits(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.PairLimits())
	return nil
}

func (a *Handler) botLimits(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.BotLimits())
	return nil
}
