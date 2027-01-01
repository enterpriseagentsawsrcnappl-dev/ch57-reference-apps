package api

import (
	"net/http"

	"eaip/inbox"
)

// listInbox returns one page for the verified reviewer. Tenant and subject are
// never read from the query string.
func (h *handler) listInbox(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if !h.authorize(w, r, p, "approval:inbox:list", "inbox", p.Subject) {
		return
	}
	page, err := h.cfg.Inbox.List(r.Context(), p, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// markRead marks one notification read. Missing, already-read and foreign
// notifications all return 404 so identifiers cannot be probed.
func (h *handler) markRead(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("notificationId")
	if !inbox.ValidNotificationID(id) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid notification id")
		return
	}
	if !h.authorize(w, r, p, "approval:inbox:read", "inbox", id) {
		return
	}
	if err := h.cfg.Inbox.MarkRead(r.Context(), p, id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unreadCount returns the materialized unread counter for the verified reviewer.
func (h *handler) unreadCount(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	if !h.authorize(w, r, p, "approval:inbox:count", "inbox", p.Subject) {
		return
	}
	n, err := h.cfg.Inbox.UnreadCount(r.Context(), p)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"unread_count": n})
}
