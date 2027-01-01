package approval

import (
	"context"
	"errors"
	"fmt"
	"time"

	"eaip/ddb"
	"eaip/errs"
)

// ApprovalDynamoAPI is the narrow transport contract for the approvals table.
// The AWS SDK bridge in eaip/awssdk implements it.
type ApprovalDynamoAPI interface {
	PutItem(ctx context.Context, in ddb.Put) error
	UpdateItem(ctx context.Context, in ddb.Update) (ddb.Item, error)
	GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error)
}

// DynamoApprovalStore stores approvals under (tenant_id, approval_id). Creation
// is a conditional PutItem; every transition is a conditional UpdateItem that
// checks state, expiry and the full binding in the same atomic write.
type DynamoApprovalStore struct {
	api   ApprovalDynamoAPI
	table string
}

// NewDynamoApprovalStore validates the wiring.
func NewDynamoApprovalStore(api ApprovalDynamoAPI, table string) (*DynamoApprovalStore, error) {
	if api == nil || table == "" {
		return nil, errors.New("approval: DynamoDB API and table name are required")
	}
	return &DynamoApprovalStore{api: api, table: table}, nil
}

func key(tenant, id string) ddb.Item {
	return ddb.Item{"tenant_id": ddb.S(tenant), "approval_id": ddb.S(id)}
}

func epochCond(now time.Time) ddb.Cond {
	return ddb.Cond{Attr: "expires_at_epoch", Op: ddb.OpGT, Values: []ddb.AttributeValue{ddb.Int(now.Unix())}}
}

// Create implements Store.
func (d *DynamoApprovalStore) Create(ctx context.Context, s Stored) error {
	item := ddb.Item{
		"tenant_id":        ddb.S(s.TenantID),
		"approval_id":      ddb.S(s.ApprovalID),
		"task_id":          ddb.S(s.TaskID),
		"requester":        ddb.S(s.Requester),
		"tool":             ddb.S(s.Tool),
		"arg_digest":       ddb.S(s.ArgDigest),
		"policy_revision":  ddb.S(s.PolicyRevision),
		"nonce_hash":       ddb.S(s.NonceHash),
		"state":            ddb.S(s.State),
		"expires_at":       ddb.S(s.ExpiresAt.UTC().Format(time.RFC3339)),
		"expires_at_epoch": ddb.Int(s.ExpiresAt.Unix()),
		"created_at":       ddb.S(s.CreatedAt.UTC().Format(time.RFC3339Nano)),
		"updated_at":       ddb.S(s.UpdatedAt.UTC().Format(time.RFC3339Nano)),
	}
	err := d.api.PutItem(ctx, ddb.Put{Table: d.table, Item: item, AbsentKeys: []string{"tenant_id", "approval_id"}})
	return mapWriteErr(ctx, err)
}

// Approve implements Store with a conditional UpdateItem on PENDING and expiry.
func (d *DynamoApprovalStore) Approve(ctx context.Context, tenantID, approvalID, reviewer string, now time.Time) (Record, error) {
	out, err := d.api.UpdateItem(ctx, ddb.Update{
		Table: d.table,
		Key:   key(tenantID, approvalID),
		Set: ddb.Item{
			"state":      ddb.S(StateApproved),
			"reviewer":   ddb.S(reviewer),
			"updated_at": ddb.S(now.UTC().Format(time.RFC3339Nano)),
		},
		Conds: []ddb.Cond{
			{Attr: "state", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(StatePending)}},
			epochCond(now),
		},
	})
	if err := mapWriteErr(ctx, err); err != nil {
		return Record{}, err
	}
	return decodeRecord(out, tenantID, approvalID)
}

// Revoke implements Store. PENDING or APPROVED may be revoked before expiry.
func (d *DynamoApprovalStore) Revoke(ctx context.Context, tenantID, approvalID, actor string, now time.Time) error {
	_, err := d.api.UpdateItem(ctx, ddb.Update{
		Table: d.table,
		Key:   key(tenantID, approvalID),
		Set: ddb.Item{
			"state":      ddb.S(StateRevoked),
			"reviewer":   ddb.S(actor),
			"updated_at": ddb.S(now.UTC().Format(time.RFC3339Nano)),
		},
		Conds: []ddb.Cond{
			{Attr: "state", Op: ddb.OpIn, Values: []ddb.AttributeValue{ddb.S(StatePending), ddb.S(StateApproved)}},
			epochCond(now),
		},
	})
	return mapWriteErr(ctx, err)
}

// Consume implements Store. One UpdateItem checks APPROVED, expiry and every
// binding field, then marks the approval CONSUMED. Replays find CONSUMED and fail.
func (d *DynamoApprovalStore) Consume(ctx context.Context, r ConsumeRequest) error {
	_, err := d.api.UpdateItem(ctx, ddb.Update{
		Table: d.table,
		Key:   key(r.TenantID, r.ApprovalID),
		Set: ddb.Item{
			"state":      ddb.S(StateConsumed),
			"updated_at": ddb.S(r.Now.UTC().Format(time.RFC3339Nano)),
		},
		Conds: []ddb.Cond{
			{Attr: "state", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(StateApproved)}},
			epochCond(r.Now),
			{Attr: "task_id", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(r.TaskID)}},
			{Attr: "requester", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(r.Requester)}},
			{Attr: "tool", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(r.Tool)}},
			{Attr: "arg_digest", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(r.ArgDigest)}},
			{Attr: "policy_revision", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(r.PolicyRevision)}},
			{Attr: "nonce_hash", Op: ddb.OpEq, Values: []ddb.AttributeValue{ddb.S(r.NonceHash)}},
		},
	})
	return mapWriteErr(ctx, err)
}

// Read implements Reader with a strongly consistent GetItem. The nonce hash is not copied.
func (d *DynamoApprovalStore) Read(ctx context.Context, tenantID, approvalID string) (Record, error) {
	item, found, err := d.api.GetItem(ctx, ddb.GetInput{Table: d.table, Key: key(tenantID, approvalID), Consistent: true})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Record{}, ctxErr
		}
		return Record{}, fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
	}
	if !found {
		return Record{}, errs.ErrNotFound
	}
	return decodeRecord(item, tenantID, approvalID)
}

func mapWriteErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errs.ErrConditionFailed) {
		return errs.ErrConflict
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("%w: %v", errs.ErrUnavailable, err)
}

func strAttr(it ddb.Item, name string) (string, error) {
	a, ok := it[name]
	if !ok || a.Kind() != ddb.KindS || a.Text() == "" {
		return "", fmt.Errorf("%w: %s", errs.ErrDataIntegrity, name)
	}
	return a.Text(), nil
}

func timeAttr(it ddb.Item, name string) (time.Time, error) {
	s, err := strAttr(it, name)
	if err != nil {
		return time.Time{}, err
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %s", errs.ErrDataIntegrity, name)
	}
	return t.UTC(), nil
}

// decodeRecord parses a stored approval strictly and never copies the nonce hash.
func decodeRecord(it ddb.Item, tenantID, approvalID string) (Record, error) {
	if it == nil {
		return Record{}, errs.ErrNotFound
	}
	tenant, err := strAttr(it, "tenant_id")
	if err != nil {
		return Record{}, err
	}
	id, err := strAttr(it, "approval_id")
	if err != nil {
		return Record{}, err
	}
	if tenant != tenantID || id != approvalID {
		return Record{}, fmt.Errorf("%w: key mismatch", errs.ErrDataIntegrity)
	}
	taskID, err := strAttr(it, "task_id")
	if err != nil {
		return Record{}, err
	}
	requester, err := strAttr(it, "requester")
	if err != nil {
		return Record{}, err
	}
	tool, err := strAttr(it, "tool")
	if err != nil {
		return Record{}, err
	}
	digest, err := strAttr(it, "arg_digest")
	if err != nil {
		return Record{}, err
	}
	revision, err := strAttr(it, "policy_revision")
	if err != nil {
		return Record{}, err
	}
	state, err := strAttr(it, "state")
	if err != nil {
		return Record{}, err
	}
	switch state {
	case StatePending, StateApproved, StateConsumed, StateRevoked:
	default:
		return Record{}, fmt.Errorf("%w: state", errs.ErrDataIntegrity)
	}
	reviewer := ""
	if a, ok := it["reviewer"]; ok {
		if a.Kind() != ddb.KindS {
			return Record{}, fmt.Errorf("%w: reviewer", errs.ErrDataIntegrity)
		}
		reviewer = a.Text()
	}
	expires, err := timeAttr(it, "expires_at")
	if err != nil {
		return Record{}, err
	}
	created, err := timeAttr(it, "created_at")
	if err != nil {
		return Record{}, err
	}
	updated, err := timeAttr(it, "updated_at")
	if err != nil {
		return Record{}, err
	}
	return Record{
		TenantID: tenant, ApprovalID: id, TaskID: taskID, Requester: requester, Tool: tool,
		ArgDigest: digest, PolicyRevision: revision, State: state, Reviewer: reviewer,
		ExpiresAt: expires, CreatedAt: created, UpdatedAt: updated,
	}, nil
}

var (
	_ Store  = (*DynamoApprovalStore)(nil)
	_ Reader = (*DynamoApprovalStore)(nil)
)
