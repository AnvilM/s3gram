package api

import (
	"net/http"
	"strconv"

	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/service"
)

// ctlPrefix is the one prefix of tgpool that the gateway publishes.
const ctlPrefix = "/ctl/v1/pool"

// registerCtl adds the management routes of the pool registry. Every one of them requires the master identity.
func (a *handler) registerCtl(mux *http.ServeMux) {
	route := func(pattern string, h httpx.HandlerFunc) {
		mux.HandleFunc(pattern, httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			if err := requireMaster(r); err != nil {
				return err
			}
			return h(w, r)
		}))
	}
	route("GET "+ctlPrefix, a.overview)
	route("GET "+ctlPrefix+"/stats", a.poolStats)
	route("GET "+ctlPrefix+"/stats/deletes", a.statsDeletes)
	route("GET "+ctlPrefix+"/stats/series", a.statsSeries)
	route("POST "+ctlPrefix+"/bots", a.createBot)
	route("GET "+ctlPrefix+"/bots/{id}", a.getBot)
	route("PATCH "+ctlPrefix+"/bots/{id}", a.patchBot)
	route("DELETE "+ctlPrefix+"/bots/{id}", a.deleteBot)
	route("POST "+ctlPrefix+"/chats", a.createChat)
	route("GET "+ctlPrefix+"/chats/{id}", a.getChat)
	route("PATCH "+ctlPrefix+"/chats/{id}", a.patchChat)
	route("DELETE "+ctlPrefix+"/chats/{id}", a.deleteChat)
	route("POST "+ctlPrefix+"/chats/{id}/bots/{bot_id}/check", a.checkLink)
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

// pathID reads a numeric path parameter. A malformed value yields 404 not_found.
func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, httpx.NotFound("not found")
	}
	return id, nil
}

func (a *handler) overview(w http.ResponseWriter, r *http.Request) error {
	out, err := a.ctl.Overview(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *handler) createBot(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateBotInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	bot, err := a.ctl.CreateBot(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, bot)
	return nil
}

func (a *handler) getBot(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	bot, err := a.ctl.Bot(id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, bot)
	return nil
}

func (a *handler) patchBot(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in service.PatchBotInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	bot, err := a.ctl.UpdateBot(r.Context(), id, in)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, bot)
	return nil
}

func (a *handler) deleteBot(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := a.ctl.DeleteBot(r.Context(), id); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

func (a *handler) createChat(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateChatInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	chat, err := a.ctl.CreateChat(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, chat)
	return nil
}

func (a *handler) getChat(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	chat, err := a.ctl.Chat(id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, chat)
	return nil
}

func (a *handler) patchChat(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in service.PatchChatInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	chat, err := a.ctl.UpdateChat(r.Context(), id, in)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, chat)
	return nil
}

func (a *handler) deleteChat(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := a.ctl.DeleteChat(r.Context(), id); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

func (a *handler) checkLink(w http.ResponseWriter, r *http.Request) error {
	chatID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	botID, err := pathID(r, "bot_id")
	if err != nil {
		return err
	}
	out, err := a.ctl.CheckLink(r.Context(), chatID, botID)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
