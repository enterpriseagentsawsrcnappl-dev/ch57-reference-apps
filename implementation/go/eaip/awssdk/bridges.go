package awssdk

import (
	"context"

	"eaip/approval"
	"eaip/ddb"
	"eaip/inbox"
	"eaip/store"
)

// DynamoDBAPI is the task store bridge (store.DynamoDBAPI).
type DynamoDBAPI struct{ c *Client }

// NewDynamoDBAPI returns the task store bridge over c.
func NewDynamoDBAPI(c *Client) *DynamoDBAPI { return &DynamoDBAPI{c: c} }

// TransactWriteItems commits the task, idempotency and outbox writes together.
func (d *DynamoDBAPI) TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error {
	return d.c.TransactWriteItems(ctx, ops)
}

// GetItem performs a read, strongly consistent when requested.
func (d *DynamoDBAPI) GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error) {
	return d.c.GetItem(ctx, in)
}

// ApprovalDynamoAPI is the approvals table bridge (approval.ApprovalDynamoAPI).
type ApprovalDynamoAPI struct{ c *Client }

// NewApprovalDynamoAPI returns the approvals bridge over c.
func NewApprovalDynamoAPI(c *Client) *ApprovalDynamoAPI { return &ApprovalDynamoAPI{c: c} }

// PutItem performs the conditional creation.
func (a *ApprovalDynamoAPI) PutItem(ctx context.Context, in ddb.Put) error {
	return a.c.PutItem(ctx, in)
}

// UpdateItem performs a conditional transition and returns the new item.
func (a *ApprovalDynamoAPI) UpdateItem(ctx context.Context, in ddb.Update) (ddb.Item, error) {
	return a.c.UpdateItem(ctx, in)
}

// GetItem reads one approval with a strongly consistent GetItem.
func (a *ApprovalDynamoAPI) GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error) {
	return a.c.GetItem(ctx, in)
}

// InboxDynamoAPI is the reviewer inbox bridge (inbox.InboxDynamoAPI).
type InboxDynamoAPI struct{ c *Client }

// NewInboxDynamoAPI returns the inbox bridge over c.
func NewInboxDynamoAPI(c *Client) *InboxDynamoAPI { return &InboxDynamoAPI{c: c} }

// Query lists one page from the recipient GSI. It never scans.
func (i *InboxDynamoAPI) Query(ctx context.Context, in ddb.QueryInput) (ddb.QueryOutput, error) {
	return i.c.Query(ctx, in)
}

// GetItem reads the unread counter, strongly consistent when requested.
func (i *InboxDynamoAPI) GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error) {
	return i.c.GetItem(ctx, in)
}

// TransactWriteItems commits a notification and counter change together.
func (i *InboxDynamoAPI) TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error {
	return i.c.TransactWriteItems(ctx, ops)
}

var (
	_ store.DynamoDBAPI          = (*DynamoDBAPI)(nil)
	_ approval.ApprovalDynamoAPI = (*ApprovalDynamoAPI)(nil)
	_ inbox.InboxDynamoAPI       = (*InboxDynamoAPI)(nil)
)
