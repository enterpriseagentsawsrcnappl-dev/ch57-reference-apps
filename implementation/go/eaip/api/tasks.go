package api

import (
	"net/http"
	"time"

	"eaip/store"
)

// TaskView is the public task representation. Trace context and the envelope are
// deliberately omitted.
type TaskView struct {
	TaskID        string    `json:"task_id"`
	Status        string    `json:"status"`
	SchemaVersion int       `json:"schema_version"`
	CreatedAt     time.Time `json:"created_at"`
}

func viewOf(t store.Task) TaskView {
	return TaskView{TaskID: t.TaskID, Status: t.Status, SchemaVersion: t.SchemaVersion, CreatedAt: t.CreatedAt.UTC()}
}

type createTaskBody struct {
	Intent string         `json:"intent"`
	Input  map[string]any `json:"input"`
}

// createTask accepts an idempotent task. The request body cannot carry tenant,
// subject or trace fields: unknown fields are rejected.
func (h *handler) createTask(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key must be 8-128 characters")
		return
	}
	var body createTaskBody
	if err := h.decodeStrict(w, r, &body); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if body.Intent == "" || body.Input == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "intent and input are required")
		return
	}
	if !h.authorize(w, r, p, "task:create", "task", "") {
		return
	}
	tc := traceFrom(r)
	res, err := h.cfg.Tasks.Create(r.Context(), store.CreateRequest{
		TenantID: p.TenantID, Requester: p.Subject, IdempotencyKey: key,
		Intent: body.Intent, Input: body.Input, Trace: tc,
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, viewOf(res.Task))
}

// getTask reads one task in the caller's tenant. Absent and cross-tenant tasks are 404.
func (h *handler) getTask(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("taskId")
	if !taskIDRE.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid task id")
		return
	}
	if !h.authorize(w, r, p, "task:read", "task", id) {
		return
	}
	t, err := h.cfg.Tasks.Get(r.Context(), p.TenantID, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(t))
}
