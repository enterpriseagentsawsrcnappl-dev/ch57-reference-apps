package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"eaip/ddb"
	"eaip/errs"
	"eaip/trace"
)

// IdempotencyTTL is the retention of idempotency reservations.
const IdempotencyTTL = 90 * 24 * time.Hour

// Tables names the three DynamoDB tables the Python worker also reads:
// the task table keyed by (tenant_id, task_id), the idempotency table keyed by
// (tenant_id, idempotency_key), and the outbox table keyed by (tenant_id, event_id).
type Tables struct {
	Task        string
	Idempotency string
	Outbox      string
}

// DynamoDBAPI is the narrow transport contract the DynamoDB store needs.
// The AWS SDK bridge in eaip/awssdk implements it.
type DynamoDBAPI interface {
	TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error
	GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error)
}

// DynamoDBStore implements Store over DynamoDB transactions.
type DynamoDBStore struct {
	api    DynamoDBAPI
	tables Tables
	now    func() time.Time
	random io.Reader
}

// NewDynamoDBStore validates the wiring and returns the store. now and random may be nil.
func NewDynamoDBStore(api DynamoDBAPI, tables Tables, now func() time.Time, random io.Reader) (*DynamoDBStore, error) {
	if api == nil {
		return nil, errors.New("store: DynamoDB API is required")
	}
	if tables.Task == "" || tables.Idempotency == "" || tables.Outbox == "" {
		return nil, errors.New("store: task, idempotency and outbox table names are required")
	}
	if now == nil {
		now = time.Now
	}
	return &DynamoDBStore{api: api, tables: tables, now: now, random: random}, nil
}

// Create implements Store. The task item, idempotency reservation and outbox
// record commit in one TransactWriteItems call. A failed transaction is not
// assumed to be a replay: the idempotency item is read strongly consistently
// and compared on digest and requester.
func (s *DynamoDBStore) Create(ctx context.Context, req CreateRequest) (CreateResult, error) {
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
	taskID, err := NewTaskID(s.random)
	if err != nil {
		return CreateResult{}, err
	}
	now := s.now().UTC()
	nowText := now.Format(time.RFC3339Nano)

	inputItem, err := toItem(req.Input)
	if err != nil {
		return CreateResult{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	envelope := ddb.Item{
		"tenant_id":      ddb.S(req.TenantID),
		"task_id":        ddb.S(taskID),
		"requester":      ddb.S(req.Requester),
		"intent":         ddb.S(req.Intent),
		"input":          ddb.M(inputItem),
		"schema_version": ddb.Int(SchemaVersion),
	}
	if req.Trace.Traceparent != "" {
		envelope["traceparent"] = ddb.S(req.Trace.Traceparent)
	}
	if req.Trace.Tracestate != "" {
		envelope["tracestate"] = ddb.S(req.Trace.Tracestate)
	}

	taskItem := ddb.Item{
		"tenant_id":       ddb.S(req.TenantID),
		"task_id":         ddb.S(taskID),
		"requester":       ddb.S(req.Requester),
		"intent":          ddb.S(req.Intent),
		"input":           ddb.M(inputItem),
		"status":          ddb.S(StatusPending),
		"version":         ddb.Int(1),
		"fence":           ddb.Int(0),
		"attempt":         ddb.Int(0),
		"request_digest":  ddb.S(digest),
		"idempotency_key": ddb.S(req.IdempotencyKey),
		"schema_version":  ddb.Int(SchemaVersion),
		"created_at":      ddb.S(nowText),
		"updated_at":      ddb.S(nowText),
		"envelope":        ddb.M(envelope),
	}
	idemItem := ddb.Item{
		"tenant_id":        ddb.S(req.TenantID),
		"idempotency_key":  ddb.S(req.IdempotencyKey),
		"request_digest":   ddb.S(digest),
		"requester":        ddb.S(req.Requester),
		"task_id":          ddb.S(taskID),
		"created_at":       ddb.S(nowText),
		"expires_at_epoch": ddb.Int(now.Add(IdempotencyTTL).Unix()),
	}
	outboxItem := ddb.Item{
		"tenant_id":      ddb.S(req.TenantID),
		"event_id":       ddb.S("TASK_ACCEPTED#" + taskID),
		"event_type":     ddb.S("TASK_ACCEPTED"),
		"task_id":        ddb.S(taskID),
		"publish_status": ddb.S("PENDING"),
		"created_at":     ddb.S(nowText),
		"schema_version": ddb.Int(SchemaVersion),
	}
	if req.Trace.Traceparent != "" {
		outboxItem["traceparent"] = ddb.S(req.Trace.Traceparent)
	}
	if req.Trace.Tracestate != "" {
		outboxItem["tracestate"] = ddb.S(req.Trace.Tracestate)
	}

	ops := []ddb.WriteOp{
		{Put: &ddb.Put{Table: s.tables.Task, Item: taskItem, AbsentKeys: []string{"tenant_id", "task_id"}}},
		{Put: &ddb.Put{Table: s.tables.Idempotency, Item: idemItem, AbsentKeys: []string{"tenant_id", "idempotency_key"}}},
		{Put: &ddb.Put{Table: s.tables.Outbox, Item: outboxItem, AbsentKeys: []string{"tenant_id", "event_id"}}},
	}
	if err := s.api.TransactWriteItems(ctx, ops); err != nil {
		return s.reconcile(ctx, req, digest, err)
	}
	return CreateResult{Task: Task{
		TenantID: req.TenantID, TaskID: taskID, Requester: req.Requester, Intent: req.Intent,
		Input: req.Input, Status: StatusPending, Version: 1, RequestDigest: digest,
		IdempotencyKey: req.IdempotencyKey, SchemaVersion: SchemaVersion,
		CreatedAt: now, UpdatedAt: now, Trace: req.Trace,
	}}, nil
}

// reconcile decides what a failed transaction means by reading the
// idempotency item with a strongly consistent GetItem.
func (s *DynamoDBStore) reconcile(ctx context.Context, req CreateRequest, digest string, cause error) (CreateResult, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return CreateResult{}, ctxErr
	}
	item, found, err := s.api.GetItem(ctx, ddb.GetInput{
		Table:      s.tables.Idempotency,
		Key:        ddb.Item{"tenant_id": ddb.S(req.TenantID), "idempotency_key": ddb.S(req.IdempotencyKey)},
		Consistent: true,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return CreateResult{}, ctxErr
		}
		return CreateResult{}, fmt.Errorf("%w: idempotency read after failed transaction: %v", errs.ErrUnavailable, err)
	}
	if !found {
		// No reservation exists: the original failure must be surfaced, never acknowledged.
		return CreateResult{}, fmt.Errorf("%w: transaction failed without an idempotency record: %v", errs.ErrUnavailable, cause)
	}
	storedDigest, err := itemString(item, "request_digest")
	if err != nil {
		return CreateResult{}, err
	}
	storedRequester, err := itemString(item, "requester")
	if err != nil {
		return CreateResult{}, err
	}
	if storedDigest != digest || storedRequester != req.Requester {
		return CreateResult{}, errs.ErrConflict
	}
	taskID, err := itemString(item, "task_id")
	if err != nil {
		return CreateResult{}, err
	}
	task, err := s.Get(ctx, req.TenantID, taskID)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return CreateResult{}, fmt.Errorf("%w: idempotency record points at a missing task", errs.ErrDataIntegrity)
		}
		return CreateResult{}, err
	}
	return CreateResult{Task: task, Replayed: true}, nil
}

// Get implements Store with a strongly consistent GetItem.
func (s *DynamoDBStore) Get(ctx context.Context, tenantID, taskID string) (Task, error) {
	if err := ctx.Err(); err != nil {
		return Task{}, err
	}
	if err := validIdentifier("tenant", tenantID, 256); err != nil {
		return Task{}, err
	}
	if err := validIdentifier("task", taskID, 128); err != nil {
		return Task{}, err
	}
	item, found, err := s.api.GetItem(ctx, ddb.GetInput{
		Table:      s.tables.Task,
		Key:        ddb.Item{"tenant_id": ddb.S(tenantID), "task_id": ddb.S(taskID)},
		Consistent: true,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Task{}, ctxErr
		}
		return Task{}, fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
	}
	if !found {
		return Task{}, errs.ErrNotFound
	}
	return decodeTask(item, tenantID, taskID)
}

// decodeTask parses a stored task strictly. Any missing or malformed field is
// a data-integrity failure, never a not-found.
func decodeTask(item ddb.Item, tenantID, taskID string) (Task, error) {
	stored, err := itemString(item, "tenant_id")
	if err != nil {
		return Task{}, err
	}
	if stored != tenantID {
		return Task{}, fmt.Errorf("%w: tenant mismatch", errs.ErrDataIntegrity)
	}
	id, err := itemString(item, "task_id")
	if err != nil {
		return Task{}, err
	}
	if id != taskID {
		return Task{}, fmt.Errorf("%w: task id mismatch", errs.ErrDataIntegrity)
	}
	requester, err := itemString(item, "requester")
	if err != nil {
		return Task{}, err
	}
	intent, err := itemString(item, "intent")
	if err != nil {
		return Task{}, err
	}
	status, err := itemString(item, "status")
	if err != nil {
		return Task{}, err
	}
	digest, err := itemString(item, "request_digest")
	if err != nil {
		return Task{}, err
	}
	idemKey, err := itemString(item, "idempotency_key")
	if err != nil {
		return Task{}, err
	}
	inputAttr, ok := item["input"]
	if !ok || inputAttr.Kind() != ddb.KindM {
		return Task{}, fmt.Errorf("%w: input", errs.ErrDataIntegrity)
	}
	rawInput, err := fromItem(inputAttr.Map())
	if err != nil {
		return Task{}, err
	}
	version, err := itemInt(item, "version")
	if err != nil {
		return Task{}, err
	}
	fence, err := itemInt(item, "fence")
	if err != nil {
		return Task{}, err
	}
	attempt, err := itemInt(item, "attempt")
	if err != nil {
		return Task{}, err
	}
	schema, err := itemInt(item, "schema_version")
	if err != nil {
		return Task{}, err
	}
	if schema != SchemaVersion {
		return Task{}, fmt.Errorf("%w: unsupported schema version", errs.ErrDataIntegrity)
	}
	created, err := itemTime(item, "created_at")
	if err != nil {
		return Task{}, err
	}
	updated, err := itemTime(item, "updated_at")
	if err != nil {
		return Task{}, err
	}
	var tc trace.Context
	if env, ok := item["envelope"]; ok && env.Kind() == ddb.KindM {
		if v, ok := env.Map()["traceparent"]; ok && v.Kind() == ddb.KindS {
			tc.Traceparent = v.Text()
		}
		if v, ok := env.Map()["tracestate"]; ok && v.Kind() == ddb.KindS {
			tc.Tracestate = v.Text()
		}
	}
	input := make(map[string]any, len(rawInput))
	for k, v := range rawInput {
		input[k] = v
	}
	return Task{
		TenantID: stored, TaskID: id, Requester: requester, Intent: intent, Input: input,
		Status: status, Version: version, Fence: fence, Attempt: attempt, RequestDigest: digest,
		IdempotencyKey: idemKey, SchemaVersion: int(schema), CreatedAt: created, UpdatedAt: updated, Trace: tc,
	}, nil
}

var _ Store = (*DynamoDBStore)(nil)
