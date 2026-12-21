package api

import (
	"net/http"

	"project/blobstore/internal/platform/httpx"
)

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

// usageFile counts the ok stored files of one bot and chat.
type usageFile struct {
	BotID  int64 `json:"bot_id"`
	ChatID int64 `json:"chat_id"`
	Files  int64 `json:"files"`
	Bytes  int64 `json:"bytes"`
	// PendingGroups is the number of groups of these files that miss a required copy.
	PendingGroups int64 `json:"pending_groups"`
}

// usageNamespace counts the file groups that one namespace applies to.
type usageNamespace struct {
	// Bucket is null for the default namespace.
	Bucket            *string `json:"bucket"`
	Groups            int64   `json:"groups"`
	GroupsMissingCopy int64   `json:"groups_missing_copy"`
	HiddenGroups      int64   `json:"hidden_groups"`
}

// usageResponse is the answer of GET /ctl/v1/storage/usage. Bytes are the sizes of the file groups of the
// counted files.
type usageResponse struct {
	Files               []usageFile      `json:"files"`
	Namespaces          []usageNamespace `json:"namespaces"`
	BadFiles            int64            `json:"bad_files"`
	GroupsPendingRepair int64            `json:"groups_pending_repair"`
}

func (a *handler) usage(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	u, err := a.svc.Usage(r.Context())
	if err != nil {
		return err
	}
	out := usageResponse{Files: make([]usageFile, 0, len(u.Files)), BadFiles: u.BadFiles, GroupsPendingRepair: u.GroupsPendingRepair}
	for _, f := range u.Files {
		out.Files = append(out.Files, usageFile{BotID: f.BotID, ChatID: f.ChatID, Files: f.Files, Bytes: f.Bytes, PendingGroups: f.PendingGroups})
	}
	out.Namespaces = make([]usageNamespace, 0, len(u.Namespaces))
	for _, n := range u.Namespaces {
		item := usageNamespace{Groups: n.Groups, GroupsMissingCopy: n.MissingCopy, HiddenGroups: n.Hidden}
		if n.Bucket != "" {
			item.Bucket = &n.Bucket
		}
		out.Namespaces = append(out.Namespaces, item)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}
