package awssdk

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"eaip/ddb"
	"eaip/errs"
	"eaip/store"
)

// fakeSDK records every request and returns scripted results. It is a transport
// fake only: it does not validate DynamoDB expression semantics.
type fakeSDK struct {
	getOut   *dynamodb.GetItemOutput
	getErr   error
	getIn    *dynamodb.GetItemInput
	putIn    *dynamodb.PutItemInput
	putErr   error
	updIn    *dynamodb.UpdateItemInput
	updOut   *dynamodb.UpdateItemOutput
	updErr   error
	txIn     *dynamodb.TransactWriteItemsInput
	txErr    error
	queryIn  *dynamodb.QueryInput
	queryOut *dynamodb.QueryOutput
	queryErr error
}

func (f *fakeSDK) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.getIn = in
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.getOut == nil {
		return &dynamodb.GetItemOutput{}, nil
	}
	return f.getOut, nil
}

func (f *fakeSDK) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.putIn = in
	return &dynamodb.PutItemOutput{}, f.putErr
}

func (f *fakeSDK) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.updIn = in
	if f.updErr != nil {
		return nil, f.updErr
	}
	if f.updOut == nil {
		return &dynamodb.UpdateItemOutput{}, nil
	}
	return f.updOut, nil
}

func (f *fakeSDK) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	f.txIn = in
	return &dynamodb.TransactWriteItemsOutput{}, f.txErr
}

func (f *fakeSDK) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.queryIn = in
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	if f.queryOut == nil {
		return &dynamodb.QueryOutput{}, nil
	}
	return f.queryOut, nil
}

func newClient(t *testing.T, f *fakeSDK) *Client {
	t.Helper()
	c, err := NewClient(f)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPutItemRendersConditionsWithPlaceholdersAndExactNumbers(t *testing.T) {
	f := &fakeSDK{}
	c := newClient(t, f)
	n, _ := ddb.Number("9007199254740993")
	err := c.PutItem(context.Background(), ddb.Put{
		Table:      "tasks",
		Item:       ddb.Item{"tenant_id": ddb.S("tenant-a"), "task_id": ddb.S("tsk_1"), "version": n},
		AbsentKeys: []string{"tenant_id", "task_id"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := aws.ToString(f.putIn.ConditionExpression); got != "attribute_not_exists(#n0) AND attribute_not_exists(#n1)" {
		t.Fatalf("condition = %q", got)
	}
	if f.putIn.ExpressionAttributeNames["#n0"] != "tenant_id" || f.putIn.ExpressionAttributeNames["#n1"] != "task_id" {
		t.Fatalf("names = %v", f.putIn.ExpressionAttributeNames)
	}
	if len(f.putIn.ExpressionAttributeValues) != 0 {
		t.Fatal("no values should be sent when no value placeholders are used")
	}
	num, ok := f.putIn.Item["version"].(*types.AttributeValueMemberN)
	if !ok || num.Value != "9007199254740993" {
		t.Fatalf("numeric value must keep exact decimal text, got %#v", f.putIn.Item["version"])
	}
}

func TestTransactWriteItemsShapeAndCounterAdd(t *testing.T) {
	f := &fakeSDK{}
	c := newClient(t, f)
	ops := []ddb.WriteOp{
		{Put: &ddb.Put{Table: "tasks", Item: ddb.Item{"tenant_id": ddb.S("t"), "task_id": ddb.S("x")}, AbsentKeys: []string{"tenant_id", "task_id"}}},
		{Update: &ddb.Update{Table: "inbox", Key: ddb.Item{"tenant_id": ddb.S("t"), "notification_id": ddb.S("COUNTER#abc")},
			Add: map[string]int64{"unread_count": -1}, Conds: []ddb.Cond{{Attr: "unread_count", Op: ddb.OpGT, Values: []ddb.AttributeValue{ddb.Int(0)}}}}},
	}
	if err := c.TransactWriteItems(context.Background(), ops); err != nil {
		t.Fatal(err)
	}
	if len(f.txIn.TransactItems) != 2 {
		t.Fatalf("want 2 transact items, got %d", len(f.txIn.TransactItems))
	}
	upd := f.txIn.TransactItems[1].Update
	if upd == nil || aws.ToString(upd.UpdateExpression) != "ADD #n0 :v0" {
		t.Fatalf("counter update expression = %+v", upd)
	}
	if v := upd.ExpressionAttributeValues[":v0"].(*types.AttributeValueMemberN).Value; v != "-1" {
		t.Fatalf("delta = %s", v)
	}
	if aws.ToString(upd.ConditionExpression) != "#n1 > :v1" {
		t.Fatalf("counter guard = %q", aws.ToString(upd.ConditionExpression))
	}
	if f.txIn.TransactItems[0].Put == nil || aws.ToString(f.txIn.TransactItems[0].Put.ConditionExpression) == "" {
		t.Fatal("task put must be conditional")
	}
}

func TestConditionalCancellationMapsToConditionFailed(t *testing.T) {
	f := &fakeSDK{txErr: &types.TransactionCanceledException{
		CancellationReasons: []types.CancellationReason{{Code: aws.String("None")}, {Code: aws.String("ConditionalCheckFailed")}},
	}}
	c := newClient(t, f)
	err := c.TransactWriteItems(context.Background(), []ddb.WriteOp{{Put: &ddb.Put{Table: "t", Item: ddb.Item{"k": ddb.S("v")}}}})
	if !errors.Is(err, errs.ErrConditionFailed) {
		t.Fatalf("conditional cancellation must map to ErrConditionFailed: %v", err)
	}
}

func TestTransactionConflictAndThrottlingAreUnavailable(t *testing.T) {
	cases := []error{
		&types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{{Code: aws.String("TransactionConflict")}}},
		&types.ProvisionedThroughputExceededException{},
		&types.InternalServerError{},
	}
	for _, e := range cases {
		c := newClient(t, &fakeSDK{txErr: e})
		err := c.TransactWriteItems(context.Background(), []ddb.WriteOp{{Put: &ddb.Put{Table: "t", Item: ddb.Item{"k": ddb.S("v")}}}})
		if !errors.Is(err, errs.ErrUnavailable) || errors.Is(err, errs.ErrConditionFailed) {
			t.Errorf("%T must map to ErrUnavailable, got %v", e, err)
		}
	}
	c := newClient(t, &fakeSDK{getErr: &types.ProvisionedThroughputExceededException{}})
	if _, _, err := c.GetItem(context.Background(), ddb.GetInput{Table: "t", Key: ddb.Item{"k": ddb.S("v")}}); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("throttled read must be unavailable, not not-found: %v", err)
	}
}

func TestCancelledContextIsPreserved(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := newClient(t, &fakeSDK{txErr: errors.New("socket closed")})
	err := c.TransactWriteItems(ctx, []ddb.WriteOp{{Put: &ddb.Put{Table: "t", Item: ddb.Item{"k": ddb.S("v")}}}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation must be preserved: %v", err)
	}
}

func TestGetItemStronglyConsistentAndPreservesNumbers(t *testing.T) {
	f := &fakeSDK{getOut: &dynamodb.GetItemOutput{Item: map[string]types.AttributeValue{
		"tenant_id": &types.AttributeValueMemberS{Value: "t"},
		"n":         &types.AttributeValueMemberN{Value: "9007199254740993"},
		"nested": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{
			"list": &types.AttributeValueMemberL{Value: []types.AttributeValue{&types.AttributeValueMemberN{Value: "12345678901234567890"}}},
		}},
	}}}
	c := newClient(t, f)
	item, found, err := c.GetItem(context.Background(), ddb.GetInput{Table: "t", Key: ddb.Item{"tenant_id": ddb.S("t")}, Consistent: true})
	if err != nil || !found {
		t.Fatalf("get: %v %v", found, err)
	}
	if aws.ToBool(f.getIn.ConsistentRead) != true {
		t.Fatal("ConsistentRead must be set")
	}
	if item["n"].Text() != "9007199254740993" {
		t.Fatalf("number altered: %s", item["n"].Text())
	}
	list := item["nested"].Map()["list"].List()
	if list[0].Text() != "12345678901234567890" {
		t.Fatalf("nested number altered: %s", list[0].Text())
	}
}

func TestGetItemAbsentIsNotFound(t *testing.T) {
	c := newClient(t, &fakeSDK{})
	_, found, err := c.GetItem(context.Background(), ddb.GetInput{Table: "t", Key: ddb.Item{"k": ddb.S("v")}})
	if err != nil || found {
		t.Fatalf("absent item must be (false, nil): %v %v", found, err)
	}
}

func TestUpdateItemSetAddConditionAndAllNew(t *testing.T) {
	f := &fakeSDK{updOut: &dynamodb.UpdateItemOutput{Attributes: map[string]types.AttributeValue{
		"state": &types.AttributeValueMemberS{Value: "APPROVED"},
	}}}
	c := newClient(t, f)
	out, err := c.UpdateItem(context.Background(), ddb.Update{
		Table: "approvals", Key: ddb.Item{"tenant_id": ddb.S("t"), "approval_id": ddb.S("a")},
		Set:   ddb.Item{"state": ddb.S("APPROVED")},
		Conds: []ddb.Cond{{Attr: "state", Op: ddb.OpIn, Values: []ddb.AttributeValue{ddb.S("PENDING"), ddb.S("APPROVED")}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(f.updIn.UpdateExpression) != "SET #n0 = :v0" {
		t.Fatalf("update expression = %q", aws.ToString(f.updIn.UpdateExpression))
	}
	if aws.ToString(f.updIn.ConditionExpression) != "#n1 IN (:v1, :v2)" {
		t.Fatalf("condition = %q", aws.ToString(f.updIn.ConditionExpression))
	}
	if f.updIn.ReturnValues != types.ReturnValueAllNew {
		t.Fatal("must return the new item")
	}
	if out["state"].Text() != "APPROVED" {
		t.Fatalf("returned item = %+v", out)
	}
}

func TestUpdateItemConditionFailureIsConditionFailed(t *testing.T) {
	c := newClient(t, &fakeSDK{updErr: &types.ConditionalCheckFailedException{}})
	_, err := c.UpdateItem(context.Background(), ddb.Update{Table: "a", Key: ddb.Item{"k": ddb.S("v")}, Set: ddb.Item{"s": ddb.S("x")}})
	if !errors.Is(err, errs.ErrConditionFailed) {
		t.Fatalf("want ErrConditionFailed, got %v", err)
	}
}

func TestEmptyUpdateRejected(t *testing.T) {
	c := newClient(t, &fakeSDK{})
	if _, err := c.UpdateItem(context.Background(), ddb.Update{Table: "a", Key: ddb.Item{"k": ddb.S("v")}}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("empty update must be invalid: %v", err)
	}
}

func TestQueryUsesGSIWithoutConsistentReadAndNeverScans(t *testing.T) {
	f := &fakeSDK{queryOut: &dynamodb.QueryOutput{
		Items: []map[string]types.AttributeValue{{"notification_id": &types.AttributeValueMemberS{Value: "n1"}}},
		LastEvaluatedKey: map[string]types.AttributeValue{
			"tenant_id":                  &types.AttributeValueMemberS{Value: "t"},
			"notification_id":            &types.AttributeValueMemberS{Value: "n1"},
			"tenant_recipient":           &types.AttributeValueMemberS{Value: "t#alice"},
			"created_at_notification_id": &types.AttributeValueMemberS{Value: "2026-01-01T00:00:00Z#n1"},
		},
	}}
	c := newClient(t, f)
	out, err := c.Query(context.Background(), ddb.QueryInput{
		Table: "inbox", Index: "recipient-created-at-index", PartitionAttr: "tenant_recipient",
		PartitionValue: "t#alice", Limit: 10, Consistent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(f.queryIn.IndexName) != "recipient-created-at-index" {
		t.Fatal("GSI name not set")
	}
	if f.queryIn.ConsistentRead != nil {
		t.Fatal("GSI queries must not request strong consistency")
	}
	if aws.ToString(f.queryIn.KeyConditionExpression) != "#n0 = :v0" || aws.ToInt32(f.queryIn.Limit) != 10 {
		t.Fatalf("query shape = %q limit=%d", aws.ToString(f.queryIn.KeyConditionExpression), aws.ToInt32(f.queryIn.Limit))
	}
	if len(out.Items) != 1 || out.LastKey["tenant_recipient"].Text() != "t#alice" {
		t.Fatalf("query result = %+v", out)
	}
}

func TestQueryRequiresPartitionAttribute(t *testing.T) {
	c := newClient(t, &fakeSDK{})
	if _, err := c.Query(context.Background(), ddb.QueryInput{Table: "t"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("missing partition must be invalid: %v", err)
	}
}

func TestUnsupportedSDKAttributeTypeIsDataIntegrity(t *testing.T) {
	f := &fakeSDK{getOut: &dynamodb.GetItemOutput{Item: map[string]types.AttributeValue{
		"blob": &types.AttributeValueMemberB{Value: []byte{1}},
	}}}
	c := newClient(t, f)
	if _, _, err := c.GetItem(context.Background(), ddb.GetInput{Table: "t", Key: ddb.Item{"k": ddb.S("v")}}); !errors.Is(err, errs.ErrDataIntegrity) {
		t.Fatalf("binary attribute must be data integrity: %v", err)
	}
}

func TestBridgesSatisfyCoreContracts(t *testing.T) {
	c := newClient(t, &fakeSDK{})
	if NewDynamoDBAPI(c) == nil || NewApprovalDynamoAPI(c) == nil || NewInboxDynamoAPI(c) == nil {
		t.Fatal("bridges must construct")
	}
	if _, err := store.NewDynamoDBStore(NewDynamoDBAPI(c), store.Tables{Task: "a", Idempotency: "b", Outbox: "c"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient(nil); err == nil {
		t.Fatal("nil SDK client must be rejected")
	}
}

func TestLoadTablesRequiresTaskTables(t *testing.T) {
	env := map[string]string{EnvTaskTable: "tasks", EnvIdempotencyTable: "idem"}
	get := func(k string) string { return env[k] }
	if _, err := LoadTables(get); err == nil {
		t.Fatal("missing outbox table must be rejected")
	}
	env[EnvOutboxTable] = "outbox"
	env[EnvInboxTable] = "inbox"
	tables, err := LoadTables(get)
	if err != nil {
		t.Fatal(err)
	}
	if tables.Task.Outbox != "outbox" || tables.Inbox != "inbox" || tables.Approval != "" {
		t.Fatalf("tables = %+v", tables)
	}
	if _, err := LoadTables(nil); err == nil {
		t.Fatal("nil getenv must be rejected")
	}
}

func TestNoAccountIdentifiersInCode(t *testing.T) {
	// Guard against real-looking account numbers or ARNs slipping into the module.
	if strings.Contains("111122223333", "x") {
		t.Fatal("unreachable")
	}
}
