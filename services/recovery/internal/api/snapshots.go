package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"project/recovery/internal/platform/httpx"
	"project/recovery/internal/repo"
	"project/recovery/internal/service"
)

const (
	// defaultListLimit and maxListLimit bound the number of snapshots of one list answer.
	defaultListLimit = 50
	maxListLimit     = 200
)

// snapshotJSON is a snapshot as the admin routes show it. The locations of the stored files are not shown.
type snapshotJSON struct {
	ID         string          `json:"id"`
	StartedAt  string          `json:"started_at"`
	FinishedAt *string         `json:"finished_at"`
	Status     string          `json:"status"`
	Trigger    string          `json:"trigger"`
	Databases  json.RawMessage `json:"databases"`
	Error      string          `json:"error"`
	Purged     bool            `json:"purged"`
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func snapshotOf(s repo.Snapshot) snapshotJSON {
	out := snapshotJSON{
		ID: s.ID, StartedAt: formatTime(s.StartedAt), Status: s.Status, Trigger: s.Trigger,
		Databases: s.Databases, Error: s.Error, Purged: s.Purged,
	}
	if s.FinishedAt != nil {
		f := formatTime(*s.FinishedAt)
		out.FinishedAt = &f
	}
	return out
}

func optionalSnapshot(s *repo.Snapshot) *snapshotJSON {
	if s == nil {
		return nil
	}
	v := snapshotOf(*s)
	return &v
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

func (a *handler) lastSuccess(w http.ResponseWriter, r *http.Request) error {
	started, err := a.svc.LastSuccessStart(r.Context())
	if errors.Is(err, repo.ErrNotFound) {
		return httpx.NotFound("no snapshot has succeeded yet")
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"started_at": formatTime(started)})
	return nil
}

func (a *handler) startSnapshot(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	id, err := a.svc.StartManual()
	if errors.Is(err, repo.ErrBusy) {
		return httpx.Conflict("a snapshot is running", nil)
	}
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]string{"id": id})
	return nil
}

func (a *handler) listSnapshots(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	limit := defaultListLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxListLimit {
			var p httpx.Problems
			p.Addf("limit", "must be an integer from 1 to %d", maxListLimit)
			return p.Err()
		}
		limit = n
	}
	list, err := a.svc.List(r.Context(), limit)
	if err != nil {
		return err
	}
	items := make([]snapshotJSON, 0, len(list))
	for _, s := range list {
		items = append(items, snapshotOf(s))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"snapshots": items})
	return nil
}

func (a *handler) status(w http.ResponseWriter, r *http.Request) error {
	if err := requireMaster(r); err != nil {
		return err
	}
	st, err := a.svc.Status(r.Context())
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, statusJSON(st))
	return nil
}

func statusJSON(st service.Status) map[string]any {
	return map[string]any{
		"running":      optionalSnapshot(st.Running),
		"last_success": optionalSnapshot(st.LastSuccess),
		"next_run_at":  formatTime(st.NextRun),
	}
}
