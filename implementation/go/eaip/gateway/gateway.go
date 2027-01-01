// Package gateway is the typed tool gateway: the policy enforcement point for
// model-proposed tool calls. A proposal is never a command. The gateway resolves
// the tool from an allowlisted registry, re-evaluates tool:execute, verifies a
// single-use action-bound approval where required, invokes a narrow adapter and
// records an audit event for allow and deny outcomes.
//
// Not implemented here: JSON Schema validation of tool arguments (arguments are
// canonicalized and bound, but not schema-checked), short-lived adapter
// credentials, and a durable audit sink. Audit events carry no arguments.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"eaip/approval"
	"eaip/authz"
	"eaip/errs"
)

// Adapter executes one narrow operation. idempotencyKey is stable per exact action.
type Adapter func(ctx context.Context, args map[string]any, idempotencyKey string) (map[string]any, error)

// Capability is one allowlisted tool.
type Capability struct {
	Name             string
	RequiresApproval bool
	Adapter          Adapter
}

// Event is a bounded audit record. It contains no arguments and no nonce.
type Event struct {
	Outcome    string // "allow" or "deny"
	TenantID   string
	Subject    string
	Tool       string
	TaskID     string
	DecisionID string
	Reason     string
}

// AuditSink receives audit events. Implementations must not block request handling indefinitely.
type AuditSink interface {
	Record(ctx context.Context, e Event)
}

// Gateway invokes registered tools.
type Gateway struct {
	caps   map[string]Capability
	policy authz.AuthorizationPolicy
	gate   *approval.PrivilegedExecutionGate
	audit  AuditSink
}

// New validates the registry and returns the gateway.
func New(policy authz.AuthorizationPolicy, gate *approval.PrivilegedExecutionGate, audit AuditSink, caps ...Capability) (*Gateway, error) {
	if policy == nil || gate == nil || audit == nil {
		return nil, errors.New("gateway: policy, approval gate and audit sink are required")
	}
	reg := make(map[string]Capability, len(caps))
	for _, c := range caps {
		if c.Name == "" || c.Adapter == nil {
			return nil, errors.New("gateway: capability needs a name and an adapter")
		}
		if _, dup := reg[c.Name]; dup {
			return nil, fmt.Errorf("gateway: duplicate capability %q", c.Name)
		}
		reg[c.Name] = c
	}
	return &Gateway{caps: reg, policy: policy, gate: gate, audit: audit}, nil
}

// Request is a validated, trusted-side tool invocation. Tenant and subject come
// from the verified principal, never from the model proposal.
type Request struct {
	TaskID         string
	Tool           string
	Args           map[string]any
	PolicyRevision string
	ApprovalID     string
	Nonce          string
}

// Invoke runs one tool call under the fail-closed sequence:
// registry lookup, then approval gate (which re-checks policy and consumes the
// nonce) or a plain tool:execute decision, then the adapter.
func (g *Gateway) Invoke(ctx context.Context, p authz.Principal, req Request) (map[string]any, error) {
	base := Event{TenantID: p.TenantID, Subject: p.Subject, Tool: req.Tool, TaskID: req.TaskID}
	c, ok := g.caps[req.Tool]
	if !ok {
		return nil, g.deny(ctx, base, "unknown_capability", errs.ErrDenied)
	}
	var key string
	if c.RequiresApproval {
		grant, err := g.gate.Authorize(ctx, req.ApprovalID, approval.Execution{
			TenantID: p.TenantID, TaskID: req.TaskID, Requester: p.Subject, Tool: req.Tool,
			Args: req.Args, PolicyRevision: req.PolicyRevision, Nonce: req.Nonce,
		})
		if err != nil {
			return nil, g.deny(ctx, base, "approval_gate", err)
		}
		key = "approval:" + grant.ApprovalID
	} else {
		d, err := g.policy.Evaluate(ctx, authz.Request{
			Principal: p,
			Action:    approval.ActionToolExec,
			Resource:  authz.Resource{Type: "tool", ID: req.Tool, TenantID: p.TenantID},
		})
		if err != nil {
			return nil, g.deny(ctx, base, "policy_unavailable", err)
		}
		if !d.Allow {
			base.DecisionID = d.DecisionID
			return nil, g.deny(ctx, base, "policy_denied", errs.ErrDenied)
		}
		base.DecisionID = d.DecisionID
		digest, err := approval.ArgDigest(req.Args)
		if err != nil {
			return nil, g.deny(ctx, base, "invalid_arguments", err)
		}
		key = "digest:" + digest
	}
	out, err := c.Adapter(ctx, req.Args, key)
	if err != nil {
		return nil, g.deny(ctx, base, "adapter_failed", err)
	}
	g.audit.Record(ctx, Event{Outcome: "allow", TenantID: base.TenantID, Subject: base.Subject,
		Tool: base.Tool, TaskID: base.TaskID, DecisionID: base.DecisionID, Reason: "ok"})
	return out, nil
}

// deny records a deny event and returns the error unchanged so callers map it.
func (g *Gateway) deny(ctx context.Context, e Event, reason string, err error) error {
	e.Outcome = "deny"
	e.Reason = reason
	g.audit.Record(ctx, e)
	return err
}

// MemoryAudit is an in-memory AuditSink for tests.
type MemoryAudit struct {
	mu     sync.Mutex
	Events []Event
}

// Record implements AuditSink.
func (m *MemoryAudit) Record(_ context.Context, e Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Events = append(m.Events, e)
}

var _ AuditSink = (*MemoryAudit)(nil)
