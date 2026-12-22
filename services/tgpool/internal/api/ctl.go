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
	route("GET "+ctlPrefix+"/bots", a.listBots)
	route("GET "+ctlPrefix+"/chats", a.listChats)
	route("GET "+ctlPrefix+"/links", a.listLinks)
	route("GET "+ctlPrefix+"/warnings", a.listWarnings)
	route("GET "+ctlPrefix+"/deletes", a.listDeletes)
	route("GET "+ctlPrefix+"/deletes/counts", a.deleteCounts)
	route("GET "+ctlPrefix+"/deletes/errors", a.deleteErrors)
	route("GET "+ctlPrefix+"/deletes/queue", a.deleteQueue)
	route("GET "+ctlPrefix+"/outbox", a.outbox)
	route("GET "+ctlPrefix+"/limits/pairs", a.pairLimits)
	route("GET "+ctlPrefix+"/limits/bots", a.botLimits)
	route("GET "+ctlPrefix+"/cache", a.cacheUsage)
	route("POST "+ctlPrefix+"/bots", a.createBot)
	route("GET "+ctlPrefix+"/bots/{id}", a.getBot)
	route("PATCH "+ctlPrefix+"/bots/{id}", a.patchBot)
	route("DELETE "+ctlPrefix+"/bots/{id}", a.deleteBot)
	route("POST "+ctlPrefix+"/chats", a.createChat)
	route("GET "+ctlPrefix+"/chats/{id}", a.getChat)
	route("PATCH "+ctlPrefix+"/chats/{id}", a.patchChat)
	route("DELETE "+ctlPrefix+"/chats/{id}", a.deleteChat)
	route("POST "+ctlPrefix+"/check", a.checkLinks)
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

// listResponse is the answer of a list that is not paginated.
type listResponse[T any] struct {
	Items []T `json:"items"`
}

func writeList[T any](w http.ResponseWriter, items []T) {
	httpx.WriteJSON(w, http.StatusOK, listResponse[T]{Items: items})
}

func (a *handler) listBots(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.Bots())
	return nil
}

func (a *handler) listChats(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.Chats())
	return nil
}

func (a *handler) listLinks(w http.ResponseWriter, r *http.Request) error {
	var problems httpx.Problems
	q := r.URL.Query()
	filter := func(name string) int64 {
		v := q.Get(name)
		if v == "" {
			return 0
		}
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id == 0 {
			problems.Add(name, "must be an id")
		}
		return id
	}
	botID, chatID := filter("bot_id"), filter("chat_id")
	if err := problems.Err(); err != nil {
		return err
	}
	writeList(w, a.ctl.Links(botID, chatID))
	return nil
}

func (a *handler) listWarnings(w http.ResponseWriter, _ *http.Request) error {
	writeList(w, a.ctl.Warnings())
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

func (a *handler) checkLinks(w http.ResponseWriter, r *http.Request) error {
	var in service.CheckInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	out, err := a.ctl.Check(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
