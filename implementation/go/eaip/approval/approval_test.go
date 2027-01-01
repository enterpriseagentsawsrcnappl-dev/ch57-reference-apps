package approval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"eaip/authz"
	"eaip/ddb"
	"eaip/ddb/ddbtest"
	"eaip/errs"
)

// stubPolicy allows every action except those listed in deny. err simulates an outage.
type stubPolicy struct {
	mu   sync.Mutex
	deny map[string]bool
	err  error
}

func (p *stubPolicy) Evaluate(_ context.Context, req authz.Request) (authz.Decision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return authz.Decision{}, p.err
	}
	return authz.Decision{Allow: !p.deny[req.Action], DecisionID: "dec-" + req.Action}, nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

const approvalsTable = "eaip-approvals"

type harness struct {
	svc    *Service
	gate   *PrivilegedExecutionGate
	policy *stubPolicy
	clk    *clock
	store  Store
	fake   *ddbtest.Fake
}

func newHarness(t *testing.T, dynamo bool) *harness {
	t.Helper()
	clk := &clock{t: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	pol := &stubPolicy{deny: map[string]bool{}}
	var st Store
	var fake *ddbtest.Fake
	if dynamo {
		fake = ddbtest.New()
		fake.CreateTable(approvalsTable, "tenant_id", "approval_id")
		ds, err := NewDynamoApprovalStore(fake, approvalsTable)
		if err != nil {
			t.Fatal(err)
		}
		st = ds
	} else {
		st = NewMemoryStore()
	}
	svc, err := NewService(st, pol, clk.Now, bytes.NewReader(bytes.Repeat([]byte{3}, 4096)))
	if err != nil {
		t.Fatal(err)
	}
	gate, err := NewPrivilegedExecutionGate(pol, st, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{svc: svc, gate: gate, policy: pol, clk: clk, store: st, fake: fake}
}

var (
	reviewer  = authz.Principal{TenantID: "tenant-a", Subject: "reviewer-1"}
	reviewer2 = authz.Principal{TenantID: "tenant-a", Subject: "reviewer-2"}
	stranger  = authz.Principal{TenantID: "tenant-b", Subject: "reviewer-1"}
)

func createInput(args map[string]any) CreateInput {
	return CreateInput{TenantID: "tenant-a", TaskID: "tsk_1", Requester: "requester-1", Tool: "ticket.update",
		Args: args, PolicyRevision: "rev-9"}
}

func execFor(args map[string]any, nonce string) Execution {
	return Execution{TenantID: "tenant-a", TaskID: "tsk_1", Requester: "requester-1", Tool: "ticket.update",
		Args: args, PolicyRevision: "rev-9", Nonce: nonce}
}

func forEachStore(t *testing.T, fn func(t *testing.T, h *harness)) {
	t.Run("memory", func(t *testing.T) { fn(t, newHarness(t, false)) })
	t.Run("dynamodb", func(t *testing.T) { fn(t, newHarness(t, true)) })
}

func TestLifecycleApproveThenConsumeOnce(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{"status": "closed", "priority": json.Number("3")}
		created, err := h.svc.Request(context.Background(), createInput(args))
		if err != nil {
			t.Fatal(err)
		}
		if created.Record.State != StatePending || created.Nonce == "" {
			t.Fatalf("unexpected created record %+v", created.Record)
		}
		if _, err := h.gate.Authorize(context.Background(), created.Record.ApprovalID, execFor(args, created.Nonce)); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("pending approval must not authorize execution: %v", err)
		}
		if _, err := h.svc.Approve(context.Background(), reviewer, created.Record.ApprovalID); err != nil {
			t.Fatal(err)
		}
		grant, err := h.gate.Authorize(context.Background(), created.Record.ApprovalID, execFor(args, created.Nonce))
		if err != nil || grant.ApprovalID != created.Record.ApprovalID {
			t.Fatalf("approved execution should pass: %+v %v", grant, err)
		}
		if _, err := h.gate.Authorize(context.Background(), created.Record.ApprovalID, execFor(args, created.Nonce)); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("replay must be rejected: %v", err)
		}
	})
}

func TestBindingMismatchesAreRejectedAndDoNotConsume(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{"status": "closed"}
		created, _ := h.svc.Request(context.Background(), createInput(args))
		id := created.Record.ApprovalID
		_, _ = h.svc.Approve(context.Background(), reviewer, id)
		changed := execFor(map[string]any{"status": "open"}, created.Nonce)
		if _, err := h.gate.Authorize(context.Background(), id, changed); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("modified arguments must not match: %v", err)
		}
		wrongRev := execFor(args, created.Nonce)
		wrongRev.PolicyRevision = "rev-10"
		if _, err := h.gate.Authorize(context.Background(), id, wrongRev); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("policy revision mismatch must not match: %v", err)
		}
		wrongNonce := execFor(args, "not-the-nonce")
		if _, err := h.gate.Authorize(context.Background(), id, wrongNonce); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("wrong nonce must not match: %v", err)
		}
		wrongRequester := execFor(args, created.Nonce)
		wrongRequester.Requester = "requester-2"
		if _, err := h.gate.Authorize(context.Background(), id, wrongRequester); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("requester substitution must not match: %v", err)
		}
		wrongTask := execFor(args, created.Nonce)
		wrongTask.TaskID = "tsk_other"
		if _, err := h.gate.Authorize(context.Background(), id, wrongTask); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("task substitution must not match: %v", err)
		}
		if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); err != nil {
			t.Fatalf("mismatched attempts must not consume the approval: %v", err)
		}
	})
}

func TestPolicyDenialAndOutageDoNotConsume(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{"a": json.Number("1")}
		created, _ := h.svc.Request(context.Background(), createInput(args))
		id := created.Record.ApprovalID
		_, _ = h.svc.Approve(context.Background(), reviewer, id)
		h.policy.deny = map[string]bool{ActionToolExec: true}
		if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); !errors.Is(err, errs.ErrDenied) {
			t.Fatalf("deny must block: %v", err)
		}
		h.policy.deny = nil
		h.policy.err = errs.ErrPolicyUnavailable
		if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); !errors.Is(err, errs.ErrPolicyUnavailable) {
			t.Fatalf("outage must block: %v", err)
		}
		h.policy.err = nil
		if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); err != nil {
			t.Fatalf("approval must survive denial and outage: %v", err)
		}
	})
}

func TestExpiredApprovalCannotBeApprovedOrConsumed(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{}
		created, _ := h.svc.Request(context.Background(), CreateInput{TenantID: "tenant-a", TaskID: "tsk_1",
			Requester: "requester-1", Tool: "ticket.update", Args: args, PolicyRevision: "rev-9", TTL: time.Minute})
		id := created.Record.ApprovalID
		h.clk.Set(h.clk.Now().Add(2 * time.Minute))
		if _, err := h.svc.Approve(context.Background(), reviewer, id); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("expired approval must not approve: %v", err)
		}
		if err := h.svc.Revoke(context.Background(), reviewer, id); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("expired approval must not revoke: %v", err)
		}
	})
}

func TestExpiredApprovalCannotBeConsumed(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{}
		created, _ := h.svc.Request(context.Background(), CreateInput{TenantID: "tenant-a", TaskID: "tsk_1",
			Requester: "requester-1", Tool: "ticket.update", Args: args, PolicyRevision: "rev-9", TTL: time.Minute})
		id := created.Record.ApprovalID
		if _, err := h.svc.Approve(context.Background(), reviewer, id); err != nil {
			t.Fatal(err)
		}
		h.clk.Set(h.clk.Now().Add(2 * time.Minute))
		if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("expired approval must not be consumed: %v", err)
		}
	})
}

func TestRevokedApprovalCannotBeApprovedOrConsumed(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{}
		created, _ := h.svc.Request(context.Background(), createInput(args))
		id := created.Record.ApprovalID
		if err := h.svc.Revoke(context.Background(), reviewer, id); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.Approve(context.Background(), reviewer, id); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("revoked approval must not approve: %v", err)
		}
		if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("revoked approval must not be consumed: %v", err)
		}
	})
}

func TestConcurrentReviewersOnlyOneApproves(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		created, _ := h.svc.Request(context.Background(), createInput(map[string]any{}))
		id := created.Record.ApprovalID
		var wg sync.WaitGroup
		var mu sync.Mutex
		wins := 0
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(p authz.Principal) {
				defer wg.Done()
				if _, err := h.svc.Approve(context.Background(), p, id); err == nil {
					mu.Lock()
					wins++
					mu.Unlock()
				}
			}([]authz.Principal{reviewer, reviewer2}[i%2])
		}
		wg.Wait()
		if wins != 1 {
			t.Fatalf("exactly one approval transition must win, got %d", wins)
		}
	})
}

func TestConcurrentConsumeOnlyOnce(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		args := map[string]any{"x": json.Number("1")}
		created, _ := h.svc.Request(context.Background(), createInput(args))
		id := created.Record.ApprovalID
		_, _ = h.svc.Approve(context.Background(), reviewer, id)
		var wg sync.WaitGroup
		var mu sync.Mutex
		wins := 0
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := h.gate.Authorize(context.Background(), id, execFor(args, created.Nonce)); err == nil {
					mu.Lock()
					wins++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if wins != 1 {
			t.Fatalf("single-use nonce consumed %d times", wins)
		}
	})
}

func TestApprovalPolicyDenialBlocksTransition(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		created, _ := h.svc.Request(context.Background(), createInput(map[string]any{}))
		id := created.Record.ApprovalID
		h.policy.deny = map[string]bool{ActionApprove: true}
		if _, err := h.svc.Approve(context.Background(), reviewer, id); !errors.Is(err, errs.ErrDenied) {
			t.Fatalf("OPA denial must block approve: %v", err)
		}
		h.policy.deny = nil
		h.policy.err = errs.ErrPolicyUnavailable
		if _, err := h.svc.Approve(context.Background(), reviewer, id); !errors.Is(err, errs.ErrPolicyUnavailable) {
			t.Fatalf("outage must block approve: %v", err)
		}
	})
}

func TestReadIsCapabilityGatedAndTenantScoped(t *testing.T) {
	forEachStore(t, func(t *testing.T, h *harness) {
		created, _ := h.svc.Request(context.Background(), createInput(map[string]any{}))
		id := created.Record.ApprovalID
		rec, err := h.svc.Read(context.Background(), reviewer, id)
		if err != nil || rec.ApprovalID != id || rec.State != StatePending {
			t.Fatalf("detail read failed: %+v %v", rec, err)
		}
		raw, _ := json.Marshal(rec)
		if strings.Contains(string(raw), NonceHash(created.Nonce)) || strings.Contains(string(raw), created.Nonce) {
			t.Fatal("detail must not expose nonce or nonce hash")
		}
		if _, err := h.svc.Read(context.Background(), stranger, id); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("cross-tenant read must be not found: %v", err)
		}
	})
}

// noReader hides any optional Reader capability of the wrapped store.
type noReader struct{ Store }

func TestMissingReaderCapabilityIsReported(t *testing.T) {
	h := newHarness(t, false)
	svc, err := NewService(noReader{h.store}, h.policy, h.clk.Now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Read(context.Background(), reviewer, "apr_1"); !errors.Is(err, errs.ErrCapabilityMissing) {
		t.Fatalf("want capability missing, got %v", err)
	}
}

func TestDynamoStoredItemHoldsNonceHashNotNonce(t *testing.T) {
	h := newHarness(t, true)
	created, _ := h.svc.Request(context.Background(), createInput(map[string]any{}))
	item, ok := h.fake.Raw(approvalsTable, ddb.Item{"tenant_id": ddb.S("tenant-a"), "approval_id": ddb.S(created.Record.ApprovalID)})
	if !ok {
		t.Fatal("approval item missing")
	}
	if item["nonce_hash"].Text() != NonceHash(created.Nonce) {
		t.Fatal("nonce hash not stored")
	}
	for _, v := range item {
		if v.Kind() == ddb.KindS && v.Text() == created.Nonce {
			t.Fatal("raw nonce must never be persisted")
		}
	}
}

func TestDynamoReadFailureIsUnavailable(t *testing.T) {
	h := newHarness(t, true)
	h.fake.FailOn["GetItem"] = errs.ErrUnavailable
	if _, err := h.svc.Read(context.Background(), reviewer, "apr_1"); !errors.Is(err, errs.ErrUnavailable) || errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("transport failure must not look like not-found: %v", err)
	}
}

func TestDynamoMalformedRecordIsDataIntegrity(t *testing.T) {
	h := newHarness(t, true)
	created, _ := h.svc.Request(context.Background(), createInput(map[string]any{}))
	_, _ = h.fake.UpdateItem(context.Background(), ddb.Update{Table: approvalsTable,
		Key: ddb.Item{"tenant_id": ddb.S("tenant-a"), "approval_id": ddb.S(created.Record.ApprovalID)},
		Set: ddb.Item{"state": ddb.S("WHATEVER")}})
	if _, err := h.svc.Read(context.Background(), reviewer, created.Record.ApprovalID); !errors.Is(err, errs.ErrDataIntegrity) {
		t.Fatalf("unknown state must be data integrity: %v", err)
	}
}

func TestRequestValidation(t *testing.T) {
	h := newHarness(t, false)
	if _, err := h.svc.Request(context.Background(), CreateInput{TenantID: "t", TaskID: "x", Requester: "r", Tool: "t", PolicyRevision: "r", TTL: 365 * 24 * time.Hour}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("oversized lifetime must be rejected: %v", err)
	}
	if _, err := h.svc.Approve(context.Background(), reviewer, "../bad"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("malformed id must be rejected: %v", err)
	}
	if _, err := NewService(nil, h.policy, nil, nil); err == nil {
		t.Fatal("nil store must be rejected")
	}
}

func TestArgDigestIsCanonical(t *testing.T) {
	a, _ := ArgDigest(map[string]any{"x": json.Number("1"), "y": "z"})
	b, _ := ArgDigest(map[string]any{"y": "z", "x": json.Number("1")})
	if a != b {
		t.Fatal("argument digest must not depend on key order")
	}
}
