// Package api is the HTTP boundary for task acceptance, task reads, approval
// review and the reviewer inbox.
//
// Trust rules enforced here:
//   - Tenant and subject come only from the injected IdentityResolver. Request
//     bodies, query strings and trace headers never select a tenant or a subject.
//   - Every operation asks the AuthorizationPolicy for a distinct action first.
//   - Policy denial returns 403; an unknown or failed decision returns 503.
//   - Request bodies are size-limited and decoded strictly (unknown fields,
//     trailing data and non-object bodies are rejected).
//   - Internal error text is never returned to clients.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"eaip/approval"
	"eaip/authz"
	"eaip/errs"
	"eaip/inbox"
	"eaip/store"
	"eaip/trace"
)

// DefaultMaxBodyBytes limits request bodies.
const DefaultMaxBodyBytes = 64 << 10

// IdentityResolver derives the verified principal from a request. Any error is
// treated as unauthenticated. Implementations must validate issuer, audience,
// signature, expiry and tenant claims.
type IdentityResolver interface {
	Resolve(r *http.Request) (authz.Principal, error)
}

// IdentityFunc adapts a function to IdentityResolver.
type IdentityFunc func(r *http.Request) (authz.Principal, error)

// Resolve implements IdentityResolver.
func (f IdentityFunc) Resolve(r *http.Request) (authz.Principal, error) { return f(r) }

// Config wires the handler. Identity, Policy and Tasks are required; the
// approval service and inbox routes are present only when configured.
type Config struct {
	Identity     IdentityResolver
	Policy       authz.AuthorizationPolicy
	Tasks        store.Store
	Approvals    *approval.Service
	Inbox        inbox.Inbox
	MaxBodyBytes int64
	// Random supplies trace identifiers. nil uses crypto/rand.
	Random io.Reader
}

type handler struct {
	cfg Config
	mux *http.ServeMux
}

type traceKey struct{}

var taskIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// NewSecureHTTPHandler returns the API. It fails closed when identity or policy is missing.
func NewSecureHTTPHandler(cfg Config) (http.Handler, error) {
	if cfg.Identity == nil {
		return nil, errors.New("api: identity resolver is required; the handler fails closed without it")
	}
	if cfg.Policy == nil {
		return nil, errors.New("api: authorization policy is required")
	}
	if cfg.Tasks == nil {
		return nil, errors.New("api: task store is required")
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	h := &handler{cfg: cfg, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST /v1/tasks", h.createTask)
	h.mux.HandleFunc("GET /v1/tasks/{taskId}", h.getTask)
	if cfg.Approvals != nil {
		h.mux.HandleFunc("GET /v1/approvals/{approvalId}", h.getApproval)
		h.mux.HandleFunc("POST /v1/approvals/{approvalId}/approve", h.approve)
		h.mux.HandleFunc("POST /v1/approvals/{approvalId}/revoke", h.revoke)
	}
	if cfg.Inbox != nil {
		h.mux.HandleFunc("GET /v1/inbox", h.listInbox)
		h.mux.HandleFunc("GET /v1/inbox/unread-count", h.unreadCount)
		h.mux.HandleFunc("POST /v1/inbox/{notificationId}/read", h.markRead)
	}
	return h, nil
}

// ServeHTTP derives the server-side trace context for every request, returns it
// in response headers and routes the request.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tc, err := trace.Derive(r.Header.Get("traceparent"), r.Header.Get("tracestate"), h.cfg.Random)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
		return
	}
	w.Header().Set("traceparent", tc.Traceparent)
	if tc.Tracestate != "" {
		w.Header().Set("tracestate", tc.Tracestate)
	}
	h.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), traceKey{}, tc)))
}

func traceFrom(r *http.Request) trace.Context {
	tc, _ := r.Context().Value(traceKey{}).(trace.Context)
	return tc
}

// principal resolves the verified identity. Failure writes 401 and returns false.
func (h *handler) principal(w http.ResponseWriter, r *http.Request) (authz.Principal, bool) {
	p, err := h.cfg.Identity.Resolve(r)
	if err != nil || p.TenantID == "" || p.Subject == "" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return authz.Principal{}, false
	}
	if err := inbox.ValidatePrincipal(p); err != nil {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		return authz.Principal{}, false
	}
	return p, true
}

// authorize asks for one action. It writes 403 on denial and 503 when the
// decision is unavailable, and returns false in both cases.
func (h *handler) authorize(w http.ResponseWriter, r *http.Request, p authz.Principal, action, resType, resID string) bool {
	d, err := h.cfg.Policy.Evaluate(r.Context(), authz.Request{
		Principal: p, Action: action,
		Resource: authz.Resource{Type: resType, ID: resID, TenantID: p.TenantID},
	})
	if err != nil {
		if r.Context().Err() == nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "authorization unavailable")
		}
		return false
	}
	if !d.Allow {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return false
	}
	return true
}

// errBodyTooLarge marks a request body above the configured limit.
var errBodyTooLarge = errors.New("body too large")

// decodeStrict decodes exactly one JSON object into dst. Numbers keep their
// original text (UseNumber), unknown fields are rejected and any trailing data fails.
func (h *handler) decodeStrict(w http.ResponseWriter, r *http.Request, dst any) error {
	body := http.MaxBytesReader(w, r.Body, h.cfg.MaxBodyBytes)
	dec := json.NewDecoder(body)
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errBodyTooLarge
		}
		return errs.ErrInvalid
	}
	if _, err := dec.Token(); err != io.EOF {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errBodyTooLarge
		}
		return errs.ErrInvalid
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Code: code, Message: message})
}

// writeStoreError maps typed outcomes to stable public codes. Cancelled requests
// get no response body because the caller has gone.
func writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	switch {
	case errors.Is(err, errBodyTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large")
	case errors.Is(err, errs.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
	case errors.Is(err, errs.ErrCursor):
		writeError(w, http.StatusBadRequest, "invalid_or_expired_cursor", "cursor is invalid or expired; restart listing")
	case errors.Is(err, errs.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, errs.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "conflict")
	case errors.Is(err, errs.ErrDenied):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "deadline_exceeded", "request deadline exceeded")
	case errors.Is(err, errs.ErrUnavailable), errors.Is(err, errs.ErrPolicyUnavailable), errors.Is(err, context.Canceled):
		writeError(w, http.StatusServiceUnavailable, "unavailable", "dependency unavailable")
	case errors.Is(err, errs.ErrCapabilityMissing):
		writeError(w, http.StatusNotImplemented, "not_configured", "operation not configured")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
	}
}

// parseLimit reads an optional, strictly numeric page size.
func parseLimit(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errs.ErrInvalid
	}
	return n, nil
}

func validApprovalID(id string) bool { return approval.ValidID(id) }
