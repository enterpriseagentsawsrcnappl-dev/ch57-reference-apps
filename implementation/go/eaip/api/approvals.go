package api

import (
	"net/http"
)

// getApproval returns decision-relevant metadata only. It never includes the
// nonce or its hash. Records outside the caller's tenant are 404.
func (h *handler) getApproval(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("approvalId")
	if !validApprovalID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid approval id")
		return
	}
	if !h.authorize(w, r, p, "approval:read", "approval", id) {
		return
	}
	rec, err := h.cfg.Approvals.Read(r.Context(), p, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// approve records the reviewer decision. The reviewer comes from the verified
// principal. The response contains no nonce: a reviewer success is not a tool token.
func (h *handler) approve(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("approvalId")
	if !validApprovalID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid approval id")
		return
	}
	if !h.authorize(w, r, p, "approval:approve", "approval", id) {
		return
	}
	rec, err := h.cfg.Approvals.Approve(r.Context(), p, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// revoke moves a pending or approved record to REVOKED and returns 204.
func (h *handler) revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("approvalId")
	if !validApprovalID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid approval id")
		return
	}
	if !h.authorize(w, r, p, "approval:revoke", "approval", id) {
		return
	}
	if err := h.cfg.Approvals.Revoke(r.Context(), p, id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
