package gateway

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"eaip/approval"
	"eaip/authz"
	"eaip/errs"
)

type policyStub struct {
	deny map[string]bool
	err  error
}

func (p *policyStub) Evaluate(_ context.Context, r authz.Request) (authz.Decision, error) {
	if p.err != nil {
		return authz.Decision{}, p.err
	}
	return authz.Decision{Allow: !p.deny[r.Action], DecisionID: "dec-" + r.Action}, nil
}

var principal = authz.Principal{TenantID: "tenant-a", Subject: "requester-1"}

type rig struct {
	gw      *Gateway
	audit   *MemoryAudit
	policy  *policyStub
	calls   *atomic.Int64
	svc     *approval.Service
	created approval.Created
}

func newRig(t *testing.T, failAdapter error) *rig {
	t.Helper()
	pol := &policyStub{deny: map[string]bool{}}
	st := approval.NewMemoryStore()
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	svc, err := approval.NewService(st, pol, clock, bytes.NewReader(bytes.Repeat([]byte{4}, 4096)))
	if err != nil {
		t.Fatal(err)
	}
	gate, err := approval.NewPrivilegedExecutionGate(pol, st, clock)
	if err != nil {
		t.Fatal(err)
	}
	calls := &atomic.Int64{}
	audit := &MemoryAudit{}
	adapter := func(context.Context, map[string]any, string) (map[string]any, error) {
		calls.Add(1)
		return map[string]any{"ok": true}, failAdapter
	}
	gw, err := New(pol, gate, audit,
		Capability{Name: "read.case", Adapter: adapter},
		Capability{Name: "ticket.update", RequiresApproval: true, Adapter: adapter},
	)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{gw: gw, audit: audit, policy: pol, calls: calls, svc: svc}
	created, err := svc.Request(context.Background(), approval.CreateInput{TenantID: "tenant-a", TaskID: "tsk_1",
		Requester: "requester-1", Tool: "ticket.update", Args: map[string]any{"s": "closed"}, PolicyRevision: "rev-1"})
	if err != nil {
		t.Fatal(err)
	}
	r.created = created
	if _, err := svc.Approve(context.Background(), authz.Principal{TenantID: "tenant-a", Subject: "reviewer"}, created.Record.ApprovalID); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestUnknownToolIsDeniedWithoutAdapter(t *testing.T) {
	r := newRig(t, nil)
	if _, err := r.gw.Invoke(context.Background(), principal, Request{Tool: "shell.exec"}); !errors.Is(err, errs.ErrDenied) {
		t.Fatalf("unknown tool must be denied: %v", err)
	}
	if r.calls.Load() != 0 || len(r.audit.Events) != 1 || r.audit.Events[0].Outcome != "deny" {
		t.Fatalf("unexpected side effects or audit: calls=%d events=%+v", r.calls.Load(), r.audit.Events)
	}
}

func TestPolicyDenialBlocksPlainTool(t *testing.T) {
	r := newRig(t, nil)
	r.policy.deny[approval.ActionToolExec] = true
	if _, err := r.gw.Invoke(context.Background(), principal, Request{Tool: "read.case", Args: map[string]any{}}); !errors.Is(err, errs.ErrDenied) {
		t.Fatalf("deny must block: %v", err)
	}
	if r.calls.Load() != 0 {
		t.Fatal("adapter must not run on denial")
	}
}

func TestPolicyOutageFailsClosed(t *testing.T) {
	r := newRig(t, nil)
	r.policy.err = errs.ErrPolicyUnavailable
	if _, err := r.gw.Invoke(context.Background(), principal, Request{Tool: "read.case"}); !errors.Is(err, errs.ErrPolicyUnavailable) {
		t.Fatalf("outage must fail closed: %v", err)
	}
	if r.calls.Load() != 0 {
		t.Fatal("adapter must not run on outage")
	}
}

func TestApprovalRequiredToolRunsOnceWithValidApproval(t *testing.T) {
	r := newRig(t, nil)
	req := Request{TaskID: "tsk_1", Tool: "ticket.update", Args: map[string]any{"s": "closed"},
		PolicyRevision: "rev-1", ApprovalID: r.created.Record.ApprovalID, Nonce: r.created.Nonce}
	if _, err := r.gw.Invoke(context.Background(), principal, req); err != nil {
		t.Fatalf("approved call should run: %v", err)
	}
	if _, err := r.gw.Invoke(context.Background(), principal, req); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("replayed approval must not run: %v", err)
	}
	if r.calls.Load() != 1 {
		t.Fatalf("adapter must run exactly once, ran %d", r.calls.Load())
	}
	if len(r.audit.Events) != 2 || r.audit.Events[0].Outcome != "allow" || r.audit.Events[1].Outcome != "deny" {
		t.Fatalf("audit must record allow and deny: %+v", r.audit.Events)
	}
}

func TestApprovalRequiredToolWithoutApprovalNeverRuns(t *testing.T) {
	r := newRig(t, nil)
	req := Request{TaskID: "tsk_1", Tool: "ticket.update", Args: map[string]any{"s": "closed"}, PolicyRevision: "rev-1"}
	if _, err := r.gw.Invoke(context.Background(), principal, req); err == nil {
		t.Fatal("missing approval must not run the tool")
	}
	if r.calls.Load() != 0 {
		t.Fatal("adapter must not run without approval")
	}
}

func TestAdapterErrorIsReturnedAndAudited(t *testing.T) {
	r := newRig(t, errors.New("downstream exploded"))
	if _, err := r.gw.Invoke(context.Background(), principal, Request{Tool: "read.case", Args: map[string]any{}}); err == nil {
		t.Fatal("adapter error must propagate")
	}
	last := r.audit.Events[len(r.audit.Events)-1]
	if last.Outcome != "deny" || last.Reason != "adapter_failed" {
		t.Fatalf("adapter failure must be audited: %+v", last)
	}
}

func TestNewRejectsDuplicateCapabilities(t *testing.T) {
	pol := &policyStub{}
	st := approval.NewMemoryStore()
	gate, _ := approval.NewPrivilegedExecutionGate(pol, st, nil)
	noop := func(context.Context, map[string]any, string) (map[string]any, error) { return nil, nil }
	if _, err := New(pol, gate, &MemoryAudit{}, Capability{Name: "a", Adapter: noop}, Capability{Name: "a", Adapter: noop}); err == nil {
		t.Fatal("duplicate capability must be rejected")
	}
}
