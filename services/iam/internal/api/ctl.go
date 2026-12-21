package api

import (
	"net/http"
	"regexp"
	"time"

	"project/iam/internal/platform/httpx"
	"project/iam/internal/service"
)

// maxCtlBody bounds the JSON body of a management request.
const maxCtlBody = 64 << 10

var keyID = regexp.MustCompile(`^[A-Za-z0-9]{20}$`)

// keyJSON is an access key as the management routes show it.
type keyJSON struct {
	AccessKeyID string   `json:"access_key_id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Mode        string   `json:"mode"`
	AllBuckets  bool     `json:"all_buckets"`
	Buckets     []string `json:"buckets"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

// createdKeyJSON is the answer of a create: the only place that carries the secret.
type createdKeyJSON struct {
	keyJSON
	SecretAccessKey string `json:"secret_access_key"`
}

func keyOf(v service.KeyView) keyJSON {
	return keyJSON{
		AccessKeyID: v.ID, Name: v.Name, Status: v.Status, Mode: v.Mode, AllBuckets: v.AllBuckets, Buckets: v.Buckets,
		CreatedAt: v.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: v.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

// requireMaster refuses a request whose trusted identity header is not "master".
func requireMaster(r *http.Request) error {
	// INV IAM-6: management routes require X-Owner-Id: master, set by the gateway after the master token was verified.
	switch r.Header.Get("X-Owner-Id") {
	case "":
		return httpx.Unauthorized("authentication required")
	case "master":
		return nil
	}
	return httpx.Forbidden("forbidden")
}

func pathKeyID(r *http.Request) (string, error) {
	id := r.PathValue("id")
	if !keyID.MatchString(id) {
		return "", httpx.NotFound("access key not found")
	}
	return id, nil
}

func (a *handler) createKey(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	var in struct {
		Name       string   `json:"name"`
		Mode       string   `json:"mode"`
		AllBuckets bool     `json:"all_buckets"`
		Buckets    []string `json:"buckets"`
	}
	if err := httpx.DecodeJSON(w, r, &in, maxCtlBody); err != nil {
		return err
	}
	v, secret, err := a.svc.CreateKey(r.Context(), service.CreateParams{
		Name: in.Name, Mode: in.Mode, AllBuckets: in.AllBuckets, Buckets: in.Buckets,
	})
	if err != nil {
		return err
	}
	// INV IAM-1: the secret is returned only in the answer of the create.
	httpx.WriteJSON(w, http.StatusCreated, createdKeyJSON{keyJSON: keyOf(v), SecretAccessKey: secret})
	return nil
}

func (a *handler) listKeys(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	keys, err := a.svc.ListKeys(r.Context())
	if err != nil {
		return err
	}
	items := make([]keyJSON, len(keys))
	for i, k := range keys {
		items[i] = keyOf(k)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	return nil
}

func (a *handler) getKey(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	id, err := pathKeyID(r)
	if err != nil {
		return err
	}
	v, err := a.svc.GetKey(r.Context(), id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, keyOf(v))
	return nil
}

func (a *handler) patchKey(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	id, err := pathKeyID(r)
	if err != nil {
		return err
	}
	var in struct {
		Name       *string   `json:"name"`
		Status     *string   `json:"status"`
		Mode       *string   `json:"mode"`
		AllBuckets *bool     `json:"all_buckets"`
		Buckets    *[]string `json:"buckets"`
	}
	if err := httpx.DecodeJSON(w, r, &in, maxCtlBody); err != nil {
		return err
	}
	v, err := a.svc.PatchKey(r.Context(), id, service.PatchParams{
		Name: in.Name, Status: in.Status, Mode: in.Mode, AllBuckets: in.AllBuckets, Buckets: in.Buckets,
	})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, keyOf(v))
	return nil
}

func (a *handler) deleteKey(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	id, err := pathKeyID(r)
	if err != nil {
		return err
	}
	if err := a.svc.DeleteKey(r.Context(), id); err != nil {
		return err
	}
	httpx.WriteNoContent(w)
	return nil
}
