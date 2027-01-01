package inbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"eaip/authz"
	"eaip/ddb"
	"eaip/errs"
)

// DefaultIndex is the recipient GSI: partition tenant_recipient, sort created_at_notification_id.
const DefaultIndex = "recipient-created-at-index"

// InboxDynamoAPI is the narrow transport contract for the inbox table.
type InboxDynamoAPI interface {
	Query(ctx context.Context, in ddb.QueryInput) (ddb.QueryOutput, error)
	GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error)
	TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error
}

// DynamoApprovalInbox stores notifications under (tenant_id, notification_id)
// and an unread counter under (tenant_id, COUNTER#sha256(subject)). Delivery and
// mark-as-read each commit the row and the counter in one TransactWriteItems.
type DynamoApprovalInbox struct {
	api   InboxDynamoAPI
	table string
	index string
	codec *CursorCodec
}

// NewDynamoApprovalInbox validates wiring. index may be empty for DefaultIndex.
func NewDynamoApprovalInbox(api InboxDynamoAPI, table, index string, codec *CursorCodec) (*DynamoApprovalInbox, error) {
	if api == nil || table == "" || codec == nil {
		return nil, fmt.Errorf("%w: API, table and cursor codec are required", errs.ErrInvalid)
	}
	if index == "" {
		index = DefaultIndex
	}
	return &DynamoApprovalInbox{api: api, table: table, index: index, codec: codec}, nil
}

// Deliver writes the notification and increments the counter atomically. A
// conditional failure is reconciled with a strongly consistent read: an
// existing row means a duplicate delivery (created=false, counter untouched);
// a missing row is a data-integrity failure.
func (d *DynamoApprovalInbox) Deliver(ctx context.Context, n Notification) (bool, error) {
	if err := validateNotification(n); err != nil {
		return false, err
	}
	row := ddb.Item{
		"tenant_id":                  ddb.S(n.TenantID),
		"notification_id":            ddb.S(n.NotificationID),
		"tenant_recipient":           ddb.S(RecipientKey(n.TenantID, n.Recipient)),
		"created_at_notification_id": ddb.S(SortKey(n.CreatedAt, n.NotificationID)),
		"created_at":                 ddb.S(n.CreatedAt.UTC().Format(time.RFC3339Nano)),
		"approval_id":                ddb.S(n.ApprovalID),
		"title":                      ddb.S(n.Title),
		"read":                       ddb.Bool(false),
	}
	ops := []ddb.WriteOp{
		{Put: &ddb.Put{Table: d.table, Item: row, AbsentKeys: []string{"tenant_id", "notification_id"}}},
		{Update: &ddb.Update{Table: d.table, Key: counterKey(n.TenantID, n.Recipient), Add: map[string]int64{"unread_count": 1}}},
	}
	err := d.api.TransactWriteItems(ctx, ops)
	if err == nil {
		return true, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}
	if !errors.Is(err, errs.ErrConditionFailed) {
		return false, fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
	}
	item, found, rerr := d.api.GetItem(ctx, ddb.GetInput{Table: d.table,
		Key: ddb.Item{"tenant_id": ddb.S(n.TenantID), "notification_id": ddb.S(n.NotificationID)}, Consistent: true})
	if rerr != nil {
		return false, fmt.Errorf("%w: reconcile read: %v", errs.ErrUnavailable, rerr)
	}
	if !found {
		return false, fmt.Errorf("%w: conditional failure without inbox row", errs.ErrDataIntegrity)
	}
	if _, err := parseRow(item, n.TenantID, n.Recipient); err != nil {
		return false, err
	}
	return false, nil
}

func counterKey(tenant, subject string) ddb.Item {
	return ddb.Item{"tenant_id": ddb.S(tenant), "notification_id": ddb.S(CounterID(subject))}
}

// List implements Inbox using the recipient GSI with a signed continuation key.
func (d *DynamoApprovalInbox) List(ctx context.Context, p authz.Principal, limit int, cursor string) (Page, error) {
	if err := ValidatePrincipal(p); err != nil {
		return Page{}, err
	}
	size, err := validatePage(limit)
	if err != nil {
		return Page{}, err
	}
	var start ddb.Item
	if cursor != "" {
		key, err := d.codec.Decode(cursor, p.TenantID, p.Subject)
		if err != nil {
			return Page{}, err
		}
		start = ddb.Item{}
		for k, v := range key {
			start[k] = ddb.S(v)
		}
	}
	out, err := d.api.Query(ctx, ddb.QueryInput{
		Table: d.table, Index: d.index,
		PartitionAttr: "tenant_recipient", PartitionValue: RecipientKey(p.TenantID, p.Subject),
		Limit: size, StartKey: start,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Page{}, ctxErr
		}
		return Page{}, fmt.Errorf("%w: query: %v", errs.ErrUnavailable, err)
	}
	page := Page{Items: []Item{}}
	for _, raw := range out.Items {
		row, err := parseRow(raw, p.TenantID, p.Subject)
		if err != nil {
			return Page{}, err
		}
		page.Items = append(page.Items, row)
	}
	if len(out.LastKey) > 0 {
		key := make(map[string]string, len(out.LastKey))
		for k, v := range out.LastKey {
			if v.Kind() != ddb.KindS {
				return Page{}, fmt.Errorf("%w: continuation key type", errs.ErrUnavailable)
			}
			key[k] = v.Text()
		}
		token, err := d.codec.Encode(p.TenantID, p.Subject, key)
		if err != nil {
			return Page{}, err
		}
		page.NextCursor = token
	}
	return page, nil
}

// parseRow validates a stored notification strictly. Missing or malformed fields
// fail closed as data-integrity errors rather than becoming zero-valued items.
func parseRow(it ddb.Item, tenant, subject string) (Item, error) {
	stored, err := str(it, "tenant_id")
	if err != nil {
		return Item{}, err
	}
	recipient, err := str(it, "tenant_recipient")
	if err != nil {
		return Item{}, err
	}
	if stored != tenant || recipient != RecipientKey(tenant, subject) {
		return Item{}, fmt.Errorf("%w: scope mismatch", errs.ErrDataIntegrity)
	}
	id, err := str(it, "notification_id")
	if err != nil || !ValidNotificationID(id) {
		return Item{}, fmt.Errorf("%w: notification id", errs.ErrDataIntegrity)
	}
	approvalID, err := str(it, "approval_id")
	if err != nil || !ValidNotificationID(approvalID) {
		return Item{}, fmt.Errorf("%w: approval id", errs.ErrDataIntegrity)
	}
	title, err := str(it, "title")
	if err != nil {
		return Item{}, err
	}
	created, err := str(it, "created_at")
	if err != nil {
		return Item{}, err
	}
	ts, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Item{}, fmt.Errorf("%w: created_at", errs.ErrDataIntegrity)
	}
	read, ok := it["read"]
	if !ok || read.Kind() != ddb.KindBool {
		return Item{}, fmt.Errorf("%w: read flag", errs.ErrDataIntegrity)
	}
	return Item{NotificationID: id, ApprovalID: approvalID, Title: title, CreatedAt: ts.UTC(), Read: read.Boolean()}, nil
}

func str(it ddb.Item, name string) (string, error) {
	a, ok := it[name]
	if !ok || a.Kind() != ddb.KindS {
		return "", fmt.Errorf("%w: %s", errs.ErrDataIntegrity, name)
	}
	return a.Text(), nil
}

// MarkRead implements Inbox. The row update requires tenant_recipient ownership
// and unread state; the counter decrement requires a positive count. Both
// commit or neither does. Missing, read and foreign notifications all map to not-found.
func (d *DynamoApprovalInbox) MarkRead(ctx context.Context, p authz.Principal, notificationID string) error {
	if err := ValidatePrincipal(p); err != nil {
		return err
	}
	if !ValidNotificationID(notificationID) {
		return errs.ErrNotFound
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	err := d.api.TransactWriteItems(ctx, []ddb.WriteOp{
		{Update: &ddb.Update{
			Table: d.table,
			Key:   ddb.Item{"tenant_id": ddb.S(p.TenantID), "notification_id": ddb.S(notificationID)},
			Set:   ddb.Item{"read": ddb.Bool(true), "read_at": ddb.S(now)},
			Conds: []ddb.Cond{
				{Attr: "tenant_recipient", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(RecipientKey(p.TenantID, p.Subject))}},
				{Attr: "read", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.Bool(false)}},
			},
		}},
		{Update: &ddb.Update{
			Table: d.table,
			Key:   counterKey(p.TenantID, p.Subject),
			Add:   map[string]int64{"unread_count": -1},
			Conds: []ddb.Cond{{Attr: "unread_count", Op: ddb.OpGT, Values: []ddb.AttributeValue{ddb.Int(0)}}},
		}},
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, errs.ErrConditionFailed) {
		return errs.ErrNotFound
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
}

// UnreadCount reads the materialized counter with a strongly consistent GetItem.
// A missing counter is zero; a malformed or negative value fails closed.
func (d *DynamoApprovalInbox) UnreadCount(ctx context.Context, p authz.Principal) (int64, error) {
	if err := ValidatePrincipal(p); err != nil {
		return 0, err
	}
	item, found, err := d.api.GetItem(ctx, ddb.GetInput{Table: d.table, Key: counterKey(p.TenantID, p.Subject), Consistent: true})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, ctxErr
		}
		return 0, fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
	}
	if !found {
		return 0, nil
	}
	a, ok := item["unread_count"]
	if !ok || a.Kind() != ddb.KindN {
		return 0, fmt.Errorf("%w: unread_count", errs.ErrDataIntegrity)
	}
	n, err := strconv.ParseInt(a.Text(), 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: unread_count", errs.ErrDataIntegrity)
	}
	return n, nil
}

var _ Inbox = (*DynamoApprovalInbox)(nil)
