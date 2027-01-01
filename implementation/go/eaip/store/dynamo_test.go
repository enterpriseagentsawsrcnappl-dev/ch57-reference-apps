package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"eaip/ddb"
	"eaip/ddb/ddbtest"
	"eaip/errs"
	"eaip/trace"
)

var testTables = Tables{Task: "eaip-tasks", Idempotency: "eaip-idempotency", Outbox: "eaip-outbox"}

func newFakeDynamo() *ddbtest.Fake {
	f := ddbtest.New()
	f.CreateTable(testTables.Task, "tenant_id", "task_id")
	f.CreateTable(testTables.Idempotency, "tenant_id", "idempotency_key")
	f.CreateTable(testTables.Outbox, "tenant_id", "event_id")
	return f
}

func fixedClock() func() time.Time {
	t := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return func() time.Time { return t }
}

func newDynamoStore(t *testing.T, api DynamoDBAPI) *DynamoDBStore {
	t.Helper()
	s, err := NewDynamoDBStore(api, testTables, fixedClock(), bytes.NewReader(bytes.Repeat([]byte{7}, 4096)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func baseReq(input string) CreateRequest {
	dec := json.NewDecoder(strings.NewReader(input))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		panic(err)
	}
	return CreateRequest{
		TenantID: "tenant-a", Requester: "subject-1", IdempotencyKey: "idem-0001-abcdef",
		Intent: "classify-case", Input: m,
		Trace: trace.Context{Traceparent: "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
	}
}

func TestDynamoCreateWritesSharedShape(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, f)
	res, err := s.Create(context.Background(), baseReq(`{"account":9007199254740993,"flag":true,"n":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed || res.Task.Status != StatusPending || res.Task.SchemaVersion != 1 {
		t.Fatalf("unexpected result %+v", res)
	}
	if f.Count(testTables.Task) != 1 || f.Count(testTables.Idempotency) != 1 || f.Count(testTables.Outbox) != 1 {
		t.Fatal("expected one task, one idempotency and one outbox item")
	}
	task, ok := f.Raw(testTables.Task, ddb.Item{"tenant_id": ddb.S("tenant-a"), "task_id": ddb.S(res.Task.TaskID)})
	if !ok {
		t.Fatal("task item missing")
	}
	env := task["envelope"].Map()
	for _, k := range []string{"tenant_id", "task_id", "requester", "intent", "input", "schema_version", "traceparent"} {
		if _, ok := env[k]; !ok {
			t.Errorf("envelope missing %s", k)
		}
	}
	if len(env) != 7 {
		t.Errorf("envelope has unexpected fields: %d", len(env))
	}
	if got := task["input"].Map()["account"]; got.Kind() != ddb.KindN || got.Text() != "9007199254740993" {
		t.Fatalf("numeric input not preserved: %+v", got)
	}
	ob, ok := f.Raw(testTables.Outbox, ddb.Item{"tenant_id": ddb.S("tenant-a"), "event_id": ddb.S("TASK_ACCEPTED#" + res.Task.TaskID)})
	if !ok {
		t.Fatal("outbox item missing")
	}
	if _, has := ob["input"]; has {
		t.Fatal("outbox must be pointer-only")
	}
	if ob["traceparent"].Text() != "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01" {
		t.Fatal("outbox must carry the trace context")
	}
	if ob["publish_status"].Text() != "PENDING" {
		t.Fatal("outbox must start PENDING")
	}
}

func TestDynamoGetReturnsExactNumbers(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, f)
	res, err := s.Create(context.Background(), baseReq(`{"account":9007199254740993,"nested":{"list":[1,2.50]}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), "tenant-a", res.Task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Input["account"] != json.Number("9007199254740993") {
		t.Fatalf("precision lost: %v", got.Input["account"])
	}
	if got.Trace.Traceparent == "" {
		t.Fatal("trace context should round-trip through the envelope")
	}
}

func TestDynamoReplayReturnsExistingTask(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, f)
	first, err := s.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Replayed || second.Task.TaskID != first.Task.TaskID {
		t.Fatalf("expected replay of %s, got %+v", first.Task.TaskID, second)
	}
	if f.Count(testTables.Task) != 1 {
		t.Fatal("replay must not create a second task")
	}
}

func TestDynamoDigestOrRequesterMismatchIsConflict(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, f)
	if _, err := s.Create(context.Background(), baseReq(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	diff := baseReq(`{"a":2}`)
	if _, err := s.Create(context.Background(), diff); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("digest mismatch: want conflict, got %v", err)
	}
	other := baseReq(`{"a":1}`)
	other.Requester = "subject-2"
	if _, err := s.Create(context.Background(), other); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("requester mismatch: want conflict, got %v", err)
	}
}

// commitThenFail models a timeout after the transaction committed.
type commitThenFail struct {
	*ddbtest.Fake
}

func (c commitThenFail) TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error {
	if err := c.Fake.TransactWriteItems(ctx, ops); err != nil {
		return err
	}
	return errs.ErrUnavailable
}

func TestDynamoAmbiguousCommitIsReconciledAsReplay(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, commitThenFail{f})
	res, err := s.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil {
		t.Fatalf("committed transaction must reconcile as replay, got %v", err)
	}
	if !res.Replayed {
		t.Fatal("expected Replayed after ambiguous commit")
	}
	if f.Count(testTables.Task) != 1 {
		t.Fatal("exactly one task must exist")
	}
}

func TestDynamoFailedTransactionWithoutReservationIsUnavailable(t *testing.T) {
	f := newFakeDynamo()
	f.FailOn["TransactWriteItems"] = errs.ErrUnavailable
	s := newDynamoStore(t, f)
	_, err := s.Create(context.Background(), baseReq(`{"a":1}`))
	if !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("want unavailable, got %v", err)
	}
	if f.Count(testTables.Task) != 0 {
		t.Fatal("no task may be stored")
	}
}

func TestDynamoCrossTenantGetIsNotFound(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, f)
	res, err := s.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), "tenant-b", res.Task.TaskID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("cross-tenant read must be not-found, got %v", err)
	}
}

func TestDynamoReadFailureIsUnavailableNotNotFound(t *testing.T) {
	f := newFakeDynamo()
	f.FailOn["GetItem"] = errs.ErrUnavailable
	s := newDynamoStore(t, f)
	_, err := s.Get(context.Background(), "tenant-a", "tsk_1")
	if !errors.Is(err, errs.ErrUnavailable) || errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("transport failure must not look like a 404: %v", err)
	}
}

func TestDynamoMalformedRecordIsDataIntegrity(t *testing.T) {
	f := newFakeDynamo()
	s := newDynamoStore(t, f)
	res, err := s.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt the stored version attribute.
	if _, err := f.UpdateItem(context.Background(), ddb.Update{
		Table: testTables.Task,
		Key:   ddb.Item{"tenant_id": ddb.S("tenant-a"), "task_id": ddb.S(res.Task.TaskID)},
		Set:   ddb.Item{"version": ddb.S("not-a-number")},
	}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Get(context.Background(), "tenant-a", res.Task.TaskID)
	if !errors.Is(err, errs.ErrDataIntegrity) || errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("malformed record must be data integrity, got %v", err)
	}
}

func TestDynamoCancelledContextIsPreserved(t *testing.T) {
	s := newDynamoStore(t, newFakeDynamo())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Create(ctx, baseReq(`{"a":1}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestNewDynamoStoreRequiresWiring(t *testing.T) {
	if _, err := NewDynamoDBStore(nil, testTables, nil, nil); err == nil {
		t.Fatal("nil API must be rejected")
	}
	if _, err := NewDynamoDBStore(newFakeDynamo(), Tables{}, nil, nil); err == nil {
		t.Fatal("missing table names must be rejected")
	}
}

func TestMemoryStoreContract(t *testing.T) {
	m := NewMemoryStore(fixedClock(), bytes.NewReader(bytes.Repeat([]byte{9}, 4096)))
	res, err := m.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.Create(context.Background(), baseReq(`{"a":1}`))
	if err != nil || !again.Replayed || again.Task.TaskID != res.Task.TaskID {
		t.Fatalf("memory replay failed: %+v %v", again, err)
	}
	if _, err := m.Get(context.Background(), "tenant-b", res.Task.TaskID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("memory cross-tenant read: %v", err)
	}
	if len(m.Outbox()) != 1 || m.Outbox()[0].Trace.Traceparent == "" {
		t.Fatal("memory outbox must carry the trace context")
	}
}
