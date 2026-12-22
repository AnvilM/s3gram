package api

import (
	"net/http"

	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/service"
)

// maxPlacementBody bounds the body of a placement write.
const maxPlacementBody = 64 << 10

func (a *handler) listWarnings(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	warnings, err := a.placement.Warnings()
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse[service.Warning]{Items: warnings})
	return nil
}

func (a *handler) getPlacement(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	members, err := a.placement.Placement()
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, members)
	return nil
}

func (a *handler) putPlacement(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	var req service.Members
	if err := httpx.DecodeJSON(w, r, &req, maxPlacementBody); err != nil {
		return err
	}
	var problems httpx.Problems
	for _, list := range []struct {
		field string
		ids   []int64
	}{
		{"upload_bot_ids", req.UploadBotIDs},
		{"inbox_chat_ids", req.InboxChatIDs},
		{"copy_bot_ids", req.CopyBotIDs},
		{"storage_chat_ids", req.StorageChatIDs},
	} {
		if list.ids == nil {
			problems.Add(list.field, "required")
		}
	}
	if err := problems.Err(); err != nil {
		return err
	}
	members, err := a.placement.PutPlacement(r.Context(), req)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, members)
	return nil
}
