// Package errs holds the sentinel errors shared by the EAIP Go packages.
// Handlers map these to stable public codes; internal error text is never
// returned to clients.
package errs

import "errors"

var (
	// ErrNotFound means the record is absent or not visible to the caller's tenant.
	ErrNotFound = errors.New("not found")
	// ErrConflict means an idempotency key was reused with a different request or subject.
	ErrConflict = errors.New("conflict")
	// ErrUnavailable wraps dependency failures: throttling, transport errors, service outages.
	ErrUnavailable = errors.New("dependency unavailable")
	// ErrDataIntegrity means a persisted record is malformed. It is never treated as not-found.
	ErrDataIntegrity = errors.New("data integrity failure")
	// ErrConditionFailed is returned by a transport when a conditional write was rejected.
	ErrConditionFailed = errors.New("conditional check failed")
	// ErrInvalid marks caller input that fails validation.
	ErrInvalid = errors.New("invalid input")
	// ErrCapabilityMissing means the backing store does not implement an optional capability.
	ErrCapabilityMissing = errors.New("store capability missing")
	// ErrDenied means policy explicitly denied the action.
	ErrDenied = errors.New("denied by policy")
	// ErrPolicyUnavailable means the policy decision could not be obtained. Callers fail closed.
	ErrPolicyUnavailable = errors.New("policy decision unavailable")
	// ErrCursor means a pagination cursor is malformed, tampered, scoped to another
	// principal or expired. The client must restart pagination.
	ErrCursor = errors.New("invalid or expired cursor")
)
