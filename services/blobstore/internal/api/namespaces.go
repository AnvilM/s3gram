package api

import (
	"net/http"

	"project/blobstore/internal/platform/httpx"
	"project/blobstore/internal/service"
)

// maxNamespaceBody bounds the body of a namespace write.
const maxNamespaceBody = 64 << 10

func (a *handler) listNamespaces(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	list, err := a.namespaces.Namespaces()
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse[service.Namespace]{Items: list})
	return nil
}

// namespaceBucket returns the bucket of a namespace route, empty for the default namespace, after checking the
// identity and the name.
func namespaceBucket(r *http.Request) (string, error) {
	if err := requireMaster(r); err != nil {
		return "", err
	}
	bucket := r.PathValue("bucket")
	if bucket == "" {
		return "", nil
	}
	var problems httpx.Problems
	service.ValidateBucket(&problems, "bucket", bucket)
	return bucket, problems.Err()
}

func (a *handler) getNamespace(w http.ResponseWriter, r *http.Request) error {
	bucket, err := namespaceBucket(r)
	if err != nil {
		return err
	}
	ns, err := a.namespaces.Namespace(bucket)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, ns)
	return nil
}

func (a *handler) namespaceWarnings(w http.ResponseWriter, r *http.Request) error {
	bucket, err := namespaceBucket(r)
	if err != nil {
		return err
	}
	warnings, err := a.namespaces.Warnings(bucket)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, listResponse[string]{Items: warnings})
	return nil
}

func (a *handler) putNamespace(w http.ResponseWriter, r *http.Request) error {
	bucket, err := namespaceBucket(r)
	if err != nil {
		return err
	}
	var req service.Members
	if err := httpx.DecodeJSON(w, r, &req, maxNamespaceBody); err != nil {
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
	ns, err := a.namespaces.PutNamespace(r.Context(), bucket, req)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, ns)
	return nil
}

func (a *handler) deleteNamespace(w http.ResponseWriter, r *http.Request) error {
	bucket, err := namespaceBucket(r)
	if err != nil {
		return err
	}
	if err := a.namespaces.EraseNamespace(r.Context(), bucket); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}
