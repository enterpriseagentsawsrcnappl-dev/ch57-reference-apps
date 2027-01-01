package approval

import (
	"context"
	"fmt"
	"sync"
	"time"

	"eaip/errs"
)

// MemoryStore is a concurrency-safe in-memory approval store. Test use only.
type MemoryStore struct {
	mu    sync.Mutex
	items map[string]Stored
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{items: map[string]Stored{}}
}

func memKey(tenant, id string) string { return fmt.Sprintf("%d:%s|%s", len(tenant), tenant, id) }

// Create implements Store.
func (m *MemoryStore) Create(_ context.Context, s Stored) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memKey(s.TenantID, s.ApprovalID)
	if _, ok := m.items[k]; ok {
		return errs.ErrConflict
	}
	m.items[k] = s
	return nil
}

// Approve implements Store.
func (m *MemoryStore) Approve(_ context.Context, tenantID, approvalID, reviewer string, now time.Time) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.items[memKey(tenantID, approvalID)]
	if !ok || s.State != StatePending || !now.Before(s.ExpiresAt) {
		return Record{}, errs.ErrConflict
	}
	s.State = StateApproved
	s.Reviewer = reviewer
	s.UpdatedAt = now.UTC()
	m.items[memKey(tenantID, approvalID)] = s
	return s.Record, nil
}

// Revoke implements Store.
func (m *MemoryStore) Revoke(_ context.Context, tenantID, approvalID, actor string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memKey(tenantID, approvalID)
	s, ok := m.items[k]
	if !ok || (s.State != StatePending && s.State != StateApproved) || !now.Before(s.ExpiresAt) {
		return errs.ErrConflict
	}
	s.State = StateRevoked
	s.Reviewer = actor
	s.UpdatedAt = now.UTC()
	m.items[k] = s
	return nil
}

// Consume implements Store. Every binding field must match exactly.
func (m *MemoryStore) Consume(_ context.Context, r ConsumeRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := memKey(r.TenantID, r.ApprovalID)
	s, ok := m.items[k]
	if !ok || s.State != StateApproved || !r.Now.Before(s.ExpiresAt) ||
		s.TaskID != r.TaskID || s.Requester != r.Requester || s.Tool != r.Tool || s.ArgDigest != r.ArgDigest ||
		s.PolicyRevision != r.PolicyRevision || s.NonceHash != r.NonceHash {
		return errs.ErrConflict
	}
	s.State = StateConsumed
	s.UpdatedAt = r.Now.UTC()
	m.items[k] = s
	return nil
}

// Read implements Reader. The nonce hash is never returned.
func (m *MemoryStore) Read(_ context.Context, tenantID, approvalID string) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.items[memKey(tenantID, approvalID)]
	if !ok {
		return Record{}, errs.ErrNotFound
	}
	return s.Record, nil
}

var (
	_ Store  = (*MemoryStore)(nil)
	_ Reader = (*MemoryStore)(nil)
)
