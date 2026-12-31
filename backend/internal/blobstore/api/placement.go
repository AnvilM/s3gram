package api

import (
	"net/http"

	"s3gram/internal/blobstore/service"
	"s3gram/internal/platform/httpx"
)

// maxPlacementBody bounds the body of a placement write.
const maxPlacementBody = 64 << 10

func (a *Handler) listWarnings(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse[service.Warning]{Items: a.placement.Warnings()})
	return nil
}

func (a *Handler) getPlacement(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, a.placement.Placement())
	return nil
}

func (a *Handler) putPlacement(w http.ResponseWriter, r *http.Request) error {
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
