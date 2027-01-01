// Package approval implements action-bound, single-use approvals for
// privileged tool execution. An approval binds tenant, requester, task, tool,
// canonical argument digest, policy revision, expiry and a one-time nonce.
// Only the nonce hash is persisted; the nonce is returned once to the trusted
// approval workflow. Lifecycle: PENDING -> APPROVED -> CONSUMED, with REVOKED
// as a terminal alternative to PENDING or APPROVED.
package approval

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"time"

	"eaip/authz"
	"eaip/errs"
	"eaip/store"
)

// Lifecycle states.
const (
	StatePending  = "PENDING"
	StateApproved = "APPROVED"
	StateConsumed = "CONSUMED"
	StateRevoked  = "REVOKED"
)

// Policy actions evaluated by the service and the execution gate.
const (
	ActionCreate   = "approval:create"
	ActionApprove  = "approval:approve"
	ActionRevoke   = "approval:revoke"
	ActionRead     = "approval:read"
	ActionToolExec = "tool:execute"
)

// Lifetime bounds for a new approval.
const (
	DefaultTTL = time.Hour
	MaxTTL     = 24 * time.Hour
	MinTTL     = time.Minute
)

var idRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ValidID reports whether an approval identifier is well formed.
func ValidID(id string) bool { return idRE.MatchString(id) }

// Record is the caller-visible approval. It never contains the nonce or its hash.
type Record struct {
	TenantID       string    `json:"tenant_id"`
	ApprovalID     string    `json:"approval_id"`
	TaskID         string    `json:"task_id"`
	Requester      string    `json:"requester"`
	Tool           string    `json:"tool"`
	ArgDigest      string    `json:"arg_digest"`
	PolicyRevision string    `json:"policy_revision"`
	State          string    `json:"state"`
	Reviewer       string    `json:"reviewer,omitempty"`
	ExpiresAt      time.Time `json:"expires_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Stored is the persisted form: the record plus the nonce hash.
type Stored struct {
	Record
	NonceHash string
}

// ConsumeRequest is the exact binding a privileged execution must match.
type ConsumeRequest struct {
	TenantID       string
	ApprovalID     string
	TaskID         string
	Requester      string
	Tool           string
	ArgDigest      string
	PolicyRevision string
	NonceHash      string
	Now            time.Time
}

// Store is the approval persistence contract. Transition methods return
// errs.ErrConflict when the state, expiry or binding does not match, and
// errs.ErrConditionFailed is never returned to callers.
type Store interface {
	Create(ctx context.Context, s Stored) error
	Approve(ctx context.Context, tenantID, approvalID, reviewer string, now time.Time) (Record, error)
	Revoke(ctx context.Context, tenantID, approvalID, actor string, now time.Time) error
	Consume(ctx context.Context, req ConsumeRequest) error
}

// Reader is the optional capability used by ApprovalService.Read.
type Reader interface {
	Read(ctx context.Context, tenantID, approvalID string) (Record, error)
}

// Service coordinates approval transitions. Every operation evaluates a
// distinct policy action first and derives tenant and subject from the
// verified principal.
type Service struct {
	store  Store
	policy authz.AuthorizationPolicy
	now    func() time.Time
	random io.Reader
}

// NewService validates wiring and returns a service. now and random may be nil.
func NewService(s Store, policy authz.AuthorizationPolicy, now func() time.Time, random io.Reader) (*Service, error) {
	if s == nil || policy == nil {
		return nil, fmt.Errorf("%w: approval store and policy are required", errs.ErrInvalid)
	}
	if now == nil {
		now = time.Now
	}
	if random == nil {
		random = rand.Reader
	}
	return &Service{store: s, policy: policy, now: now, random: random}, nil
}

// CreateInput describes a privileged action awaiting approval.
type CreateInput struct {
	TenantID       string
	TaskID         string
	Requester      string
	Tool           string
	Args           map[string]any
	PolicyRevision string
	TTL            time.Duration
}

// Created carries the new record and the nonce. The nonce is returned only to
// the trusted approval workflow and is never persisted in clear text.
type Created struct {
	Record Record
	Nonce  string
}

// ArgDigest returns the lowercase hex SHA-256 over the canonical JSON of the arguments.
func ArgDigest(args map[string]any) (string, error) {
	raw, err := store.CanonicalJSON(args)
	if err != nil {
		return "", fmt.Errorf("%w: arguments: %v", errs.ErrInvalid, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// NonceHash returns the persisted digest of a nonce.
func NonceHash(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(sum[:])
}

// Request creates a PENDING approval for an exact action.
func (s *Service) Request(ctx context.Context, in CreateInput) (Created, error) {
	if err := ctxErr(ctx); err != nil {
		return Created{}, err
	}
	if in.TenantID == "" || in.TaskID == "" || in.Requester == "" || in.Tool == "" || in.PolicyRevision == "" {
		return Created{}, fmt.Errorf("%w: tenant, task, requester, tool and policy revision are required", errs.ErrInvalid)
	}
	ttl := in.TTL
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if ttl < MinTTL || ttl > MaxTTL {
		return Created{}, fmt.Errorf("%w: approval lifetime out of bounds", errs.ErrInvalid)
	}
	digest, err := ArgDigest(in.Args)
	if err != nil {
		return Created{}, err
	}
	id, err := randomToken(s.random, 16, "apr_")
	if err != nil {
		return Created{}, err
	}
	nonceBytes := make([]byte, 32)
	if _, err := io.ReadFull(s.random, nonceBytes); err != nil {
		return Created{}, fmt.Errorf("%w: nonce entropy", errs.ErrUnavailable)
	}
	nonce := base64.RawURLEncoding.EncodeToString(nonceBytes)
	if err := s.authorize(ctx, in.TenantID, in.Requester, ActionCreate, "approval", id); err != nil {
		return Created{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	rec := Record{
		TenantID: in.TenantID, ApprovalID: id, TaskID: in.TaskID, Requester: in.Requester, Tool: in.Tool,
		ArgDigest: digest, PolicyRevision: in.PolicyRevision, State: StatePending,
		ExpiresAt: now.Add(ttl), CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.Create(ctx, Stored{Record: rec, NonceHash: NonceHash(nonce)}); err != nil {
		return Created{}, err
	}
	return Created{Record: rec, Nonce: nonce}, nil
}

// Approve moves a PENDING, unexpired approval to APPROVED for the reviewer.
func (s *Service) Approve(ctx context.Context, p authz.Principal, approvalID string) (Record, error) {
	if !ValidID(approvalID) {
		return Record{}, fmt.Errorf("%w: approval id", errs.ErrInvalid)
	}
	if err := s.authorize(ctx, p.TenantID, p.Subject, ActionApprove, "approval", approvalID); err != nil {
		return Record{}, err
	}
	return s.store.Approve(ctx, p.TenantID, approvalID, p.Subject, s.now())
}

// Revoke moves a PENDING or APPROVED approval to REVOKED.
func (s *Service) Revoke(ctx context.Context, p authz.Principal, approvalID string) error {
	if !ValidID(approvalID) {
		return fmt.Errorf("%w: approval id", errs.ErrInvalid)
	}
	if err := s.authorize(ctx, p.TenantID, p.Subject, ActionRevoke, "approval", approvalID); err != nil {
		return err
	}
	return s.store.Revoke(ctx, p.TenantID, approvalID, p.Subject, s.now())
}

// Read returns the approval detail. It requires the store to implement Reader;
// otherwise errs.ErrCapabilityMissing is returned. Records outside the tenant
// are not-found.
func (s *Service) Read(ctx context.Context, p authz.Principal, approvalID string) (Record, error) {
	if !ValidID(approvalID) {
		return Record{}, fmt.Errorf("%w: approval id", errs.ErrInvalid)
	}
	reader, ok := s.store.(Reader)
	if !ok {
		return Record{}, errs.ErrCapabilityMissing
	}
	if err := s.authorize(ctx, p.TenantID, p.Subject, ActionRead, "approval", approvalID); err != nil {
		return Record{}, err
	}
	return reader.Read(ctx, p.TenantID, approvalID)
}

func (s *Service) authorize(ctx context.Context, tenant, subject, action, resType, resID string) error {
	d, err := s.policy.Evaluate(ctx, authz.Request{
		Principal: authz.Principal{TenantID: tenant, Subject: subject},
		Action:    action,
		Resource:  authz.Resource{Type: resType, ID: resID, TenantID: tenant},
	})
	if err != nil {
		return err
	}
	if !d.Allow {
		return errs.ErrDenied
	}
	return nil
}

// PrivilegedExecutionGate is the last check before a tool side effect. It
// re-evaluates tool:execute and then atomically consumes the single-use
// approval. Policy denial or outage does not consume the approval.
type PrivilegedExecutionGate struct {
	policy authz.AuthorizationPolicy
	store  Store
	now    func() time.Time
}

// NewPrivilegedExecutionGate validates wiring and returns the gate.
func NewPrivilegedExecutionGate(policy authz.AuthorizationPolicy, s Store, now func() time.Time) (*PrivilegedExecutionGate, error) {
	if policy == nil || s == nil {
		return nil, fmt.Errorf("%w: policy and approval store are required", errs.ErrInvalid)
	}
	if now == nil {
		now = time.Now
	}
	return &PrivilegedExecutionGate{policy: policy, store: s, now: now}, nil
}

// Execution describes the exact action about to run.
type Execution struct {
	TenantID       string
	TaskID         string
	Requester      string
	Tool           string
	Args           map[string]any
	PolicyRevision string
	Nonce          string
}

// Grant is returned when the adapter may dispatch.
type Grant struct {
	ApprovalID string
	ArgDigest  string
}

// Authorize returns a Grant only when current policy allows tool:execute and
// the approval is consumed atomically with a matching binding.
func (g *PrivilegedExecutionGate) Authorize(ctx context.Context, approvalID string, ex Execution) (Grant, error) {
	if err := ctxErr(ctx); err != nil {
		return Grant{}, err
	}
	if !ValidID(approvalID) || ex.Nonce == "" || ex.TenantID == "" || ex.TaskID == "" || ex.Tool == "" || ex.PolicyRevision == "" {
		return Grant{}, fmt.Errorf("%w: execution binding is incomplete", errs.ErrInvalid)
	}
	digest, err := ArgDigest(ex.Args)
	if err != nil {
		return Grant{}, err
	}
	d, err := g.policy.Evaluate(ctx, authz.Request{
		Principal: authz.Principal{TenantID: ex.TenantID, Subject: ex.Requester},
		Action:    ActionToolExec,
		Resource:  authz.Resource{Type: "tool", ID: ex.Tool, TenantID: ex.TenantID},
	})
	if err != nil {
		return Grant{}, err
	}
	if !d.Allow {
		return Grant{}, errs.ErrDenied
	}
	if err := g.store.Consume(ctx, ConsumeRequest{
		TenantID: ex.TenantID, ApprovalID: approvalID, TaskID: ex.TaskID, Requester: ex.Requester, Tool: ex.Tool,
		ArgDigest: digest, PolicyRevision: ex.PolicyRevision, NonceHash: NonceHash(ex.Nonce), Now: g.now(),
	}); err != nil {
		return Grant{}, err
	}
	return Grant{ApprovalID: approvalID, ArgDigest: digest}, nil
}

func ctxErr(ctx context.Context) error { return ctx.Err() }

func randomToken(r io.Reader, n int, prefix string) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("%w: entropy", errs.ErrUnavailable)
	}
	return prefix + hex.EncodeToString(b), nil
}
