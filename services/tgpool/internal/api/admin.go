package api

import (
	"net/http"
	"strconv"

	"project/tgpool/internal/platform/httpx"
	"project/tgpool/internal/service"
)

// adminPrefix is the one prefix of tgpool that the gateway publishes.
const adminPrefix = "/admin/v1/pool"

// registerAdmin adds the admin routes of the pool registry. Every one of them requires the master identity.
func (a *handler) registerAdmin(mux *http.ServeMux) {
	route := func(pattern string, h httpx.HandlerFunc) {
		mux.HandleFunc(pattern, httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			if err := requireMaster(r); err != nil {
				return err
			}
			return h(w, r)
		}))
	}
	route("GET "+adminPrefix, a.overview)
	route("POST "+adminPrefix+"/bots", a.createBot)
	route("GET "+adminPrefix+"/bots/{id}", a.getBot)
	route("PATCH "+adminPrefix+"/bots/{id}", a.patchBot)
	route("DELETE "+adminPrefix+"/bots/{id}", a.deleteBot)
	route("POST "+adminPrefix+"/chats", a.createChat)
	route("GET "+adminPrefix+"/chats/{id}", a.getChat)
	route("PATCH "+adminPrefix+"/chats/{id}", a.patchChat)
	route("DELETE "+adminPrefix+"/chats/{id}", a.deleteChat)
	route("PUT "+adminPrefix+"/links/{bot_id}/{chat_id}", a.putLink)
	route("DELETE "+adminPrefix+"/links/{bot_id}/{chat_id}", a.deleteLink)
	route("POST "+adminPrefix+"/probe", a.probe)
	route("GET "+adminPrefix+"/plan", a.plan)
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
	includeDeleted := false
	switch r.URL.Query().Get("include_deleted") {
	case "", "false":
	case "true":
		includeDeleted = true
	default:
		var p httpx.Problems
		p.Add("include_deleted", "must be true or false")
		return p.Err()
	}
	httpx.WriteJSON(w, http.StatusOK, a.admin.Overview(includeDeleted))
	return nil
}

func (a *handler) createBot(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateBotInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	bot, err := a.admin.CreateBot(r.Context(), in)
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
	bot, err := a.admin.Bot(id)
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
	bot, err := a.admin.UpdateBot(r.Context(), id, in)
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
	if err := a.admin.DeleteBot(r.Context(), id); err != nil {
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
	chat, err := a.admin.CreateChat(r.Context(), in)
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
	chat, err := a.admin.Chat(id)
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
	chat, err := a.admin.UpdateChat(r.Context(), id, in)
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
	if err := a.admin.DeleteChat(r.Context(), id); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

func (a *handler) putLink(w http.ResponseWriter, r *http.Request) error {
	botID, err := pathID(r, "bot_id")
	if err != nil {
		return err
	}
	chatID, err := pathID(r, "chat_id")
	if err != nil {
		return err
	}
	var in service.PutLinkInput
	if err := httpx.DecodeJSON(w, r, &in, maxJSONBody); err != nil {
		return err
	}
	link, err := a.admin.PutLink(r.Context(), botID, chatID, in)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, link)
	return nil
}

func (a *handler) deleteLink(w http.ResponseWriter, r *http.Request) error {
	botID, err := pathID(r, "bot_id")
	if err != nil {
		return err
	}
	chatID, err := pathID(r, "chat_id")
	if err != nil {
		return err
	}
	if err := a.admin.DeleteLink(r.Context(), botID, chatID); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}

func (a *handler) plan(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	avoid, problems := parseAvoid(q["avoid"])
	if err := problems.Err(); err != nil {
		return err
	}
	target, err := a.admin.Plan(q.Get("purpose"), q.Get("pool"), avoid)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, target)
	return nil
}

func (a *handler) probe(w http.ResponseWriter, r *http.Request) error {
	if err := a.admin.Probe(r.Context()); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}
