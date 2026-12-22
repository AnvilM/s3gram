package api

import "net/http"

func (a *handler) pairLimits(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.PairLimits())
	return nil
}

func (a *handler) botLimits(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.BotLimits())
	return nil
}
