package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"eaip/errs"
	"eaip/trace"
)

// SchemaVersion is the versioned task envelope version consumed by the worker.
const SchemaVersion = 1

// Task status values. The worker moves PENDING to RUNNING and then to a terminal state.
const (
	StatusPending             = "PENDING"
	StatusRunning             = "RUNNING"
	StatusRetryable           = "RETRYABLE"
	StatusSucceeded           = "SUCCEEDED"
	StatusDenied              = "DENIED"
	StatusFailed              = "FAILED"
	StatusNeedsReconciliation = "NEEDS_RECONCILIATION"
)

// Task is the durable task record. Trace is server-side metadata and is never
// part of the public JSON representation.
type Task struct {
	TenantID       string
	TaskID         string
	Requester      string
	Intent         string
	Input          map[string]any
	Status         string
	Version        int64
	Fence          int64
	Attempt        int64
	RequestDigest  string
	IdempotencyKey string
	SchemaVersion  int
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Trace          trace.Context
}

// CreateRequest is the validated input of Store.Create. TenantID and Requester
// must come from verified identity, never from the request body.
type CreateRequest struct {
	TenantID       string
	Requester      string
	IdempotencyKey string
	Intent         string
	Input          map[string]any
	Trace          trace.Context
}

// CreateResult reports the stored task and whether it was an idempotent replay.
type CreateResult struct {
	Task     Task
	Replayed bool
}

// OutboxEvent is the pointer-only record published to the queue. It never
// carries the prompt or input.
type OutboxEvent struct {
	TenantID  string
	EventID   string
	EventType string
	TaskID    string
	Status    string
	CreatedAt time.Time
	Trace     trace.Context
}

// Store is the task persistence contract.
type Store interface {
	// Create atomically reserves the idempotency key, stores the task and
	// records the outbox event. A repeated identical request returns the
	// existing task with Replayed set. A different digest or requester returns
	// errs.ErrConflict.
	Create(ctx context.Context, req CreateRequest) (CreateResult, error)
	// Get returns a task visible to the tenant. Absent and cross-tenant tasks
	// both return errs.ErrNotFound. Transport failures return errs.ErrUnavailable.
	Get(ctx context.Context, tenantID, taskID string) (Task, error)
}

// ValidateCreate checks the request shape before any persistence call.
func ValidateCreate(req CreateRequest) error {
	if err := validIdentifier("tenant", req.TenantID, 256); err != nil {
		return err
	}
	if err := validIdentifier("requester", req.Requester, 256); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(req.Intent); n < 1 || n > 200 {
		return fmt.Errorf("%w: intent must be 1-200 characters", errs.ErrInvalid)
	}
	if n := len(req.IdempotencyKey); n < 8 || n > 128 {
		return fmt.Errorf("%w: idempotency key must be 8-128 characters", errs.ErrInvalid)
	}
	if req.Input == nil {
		return fmt.Errorf("%w: input is required", errs.ErrInvalid)
	}
	if err := ValidateInput(req.Input); err != nil {
		return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	return nil
}

func validIdentifier(name, v string, max int) error {
	if v == "" || len(v) > max || !utf8.ValidString(v) {
		return fmt.Errorf("%w: %s is required", errs.ErrInvalid, name)
	}
	return nil
}

// NewTaskID returns a random, non-guessable task identifier.
func NewTaskID(random io.Reader) (string, error) {
	if random == nil {
		random = rand.Reader
	}
	b := make([]byte, 16)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", fmt.Errorf("%w: task id entropy: %v", errs.ErrUnavailable, err)
	}
	return "tsk_" + hex.EncodeToString(b), nil
}

// MemoryStore is a concurrency-safe in-memory Store. It proves the contract
// only; it is not durable production storage.
type MemoryStore struct {
	mu      sync.Mutex
	now     func() time.Time
	random  io.Reader
	tasks   map[string]Task
	idem    map[string]idemEntry
	outbox  []OutboxEvent
	failErr error
}

type idemEntry struct {
	digest    string
	requester string
	taskID    string
}

// NewMemoryStore returns an empty store. now and random may be nil.
func NewMemoryStore(now func() time.Time, random io.Reader) *MemoryStore {
	if now == nil {
		now = time.Now
	}
	return &MemoryStore{now: now, random: random, tasks: map[string]Task{}, idem: map[string]idemEntry{}}
}

// FailWith makes subsequent calls return err (for failure-path tests). Pass nil to clear.
func (m *MemoryStore) FailWith(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failErr = err
}

// Outbox returns a copy of the recorded outbox events.
func (m *MemoryStore) Outbox() []OutboxEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]OutboxEvent(nil), m.outbox...)
}

func tenantKey(tenant, value string) string {
	return fmt.Sprintf("%d:%s|%s", len(tenant), tenant, value)
}

// Create implements Store.
func (m *MemoryStore) Create(ctx context.Context, req CreateRequest) (CreateResult, error) {
	if err := ctx.Err(); err != nil {
		return CreateResult{}, err
	}
	if err := ValidateCreate(req); err != nil {
		return CreateResult{}, err
	}
	digest, err := RequestDigest(req.Intent, req.Input, req.Requester)
	if err != nil {
		return CreateResult{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return CreateResult{}, m.failErr
	}
	ik := tenantKey(req.TenantID, req.IdempotencyKey)
	if prev, ok := m.idem[ik]; ok {
		if prev.digest != digest || prev.requester != req.Requester {
			return CreateResult{}, errs.ErrConflict
		}
		return CreateResult{Task: m.tasks[tenantKey(req.TenantID, prev.taskID)], Replayed: true}, nil
	}
	taskID, err := NewTaskID(m.random)
	if err != nil {
		return CreateResult{}, err
	}
	now := m.now().UTC()
	task := Task{
		TenantID: req.TenantID, TaskID: taskID, Requester: req.Requester, Intent: req.Intent,
		Input: req.Input, Status: StatusPending, Version: 1, RequestDigest: digest,
		IdempotencyKey: req.IdempotencyKey, SchemaVersion: SchemaVersion,
		CreatedAt: now, UpdatedAt: now, Trace: req.Trace,
	}
	m.tasks[tenantKey(req.TenantID, taskID)] = task
	m.idem[ik] = idemEntry{digest: digest, requester: req.Requester, taskID: taskID}
	m.outbox = append(m.outbox, OutboxEvent{
		TenantID: req.TenantID, EventID: "TASK_ACCEPTED#" + taskID, EventType: "TASK_ACCEPTED",
		TaskID: taskID, Status: StatusPending, CreatedAt: now, Trace: req.Trace,
	})
	return CreateResult{Task: task}, nil
}

// Get implements Store.
func (m *MemoryStore) Get(ctx context.Context, tenantID, taskID string) (Task, error) {
	if err := ctx.Err(); err != nil {
		return Task{}, err
	}
	if err := validIdentifier("tenant", tenantID, 256); err != nil {
		return Task{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return Task{}, m.failErr
	}
	t, ok := m.tasks[tenantKey(tenantID, taskID)]
	if !ok {
		return Task{}, errs.ErrNotFound
	}
	return t, nil
}

var _ Store = (*MemoryStore)(nil)
