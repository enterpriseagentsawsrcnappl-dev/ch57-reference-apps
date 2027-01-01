package awssdk

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"eaip/ddb"
	"eaip/errs"
)

// SDKClient is the subset of the AWS SDK DynamoDB client used by the bridge.
// It deliberately has no Scan method: the bridge cannot table-scan.
type SDKClient interface {
	GetItem(ctx context.Context, params *dynamodb.GetItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, params *dynamodb.PutItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	UpdateItem(ctx context.Context, params *dynamodb.UpdateItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	TransactWriteItems(ctx context.Context, params *dynamodb.TransactWriteItemsInput, optFns ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
	Query(ctx context.Context, params *dynamodb.QueryInput, optFns ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

// Client implements ddb.Client over an SDKClient.
type Client struct {
	sdk SDKClient
}

// NewClient wraps an SDK client. sdk must not be nil.
func NewClient(sdk SDKClient) (*Client, error) {
	if sdk == nil {
		return nil, errors.New("awssdk: SDK client is required")
	}
	return &Client{sdk: sdk}, nil
}

// NewClientFromConfig builds the DynamoDB client from an aws.Config.
func NewClientFromConfig(cfg aws.Config) (*Client, error) {
	return NewClient(dynamodb.NewFromConfig(cfg))
}

// LoadDefaultClient loads the standard AWS credential and region chain
// (config.LoadDefaultConfig) and returns a DynamoDB client. Credentials are
// never read from EAIP configuration.
func LoadDefaultClient(ctx context.Context, opts ...func(*config.LoadOptions) error) (*Client, error) {
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("awssdk: load AWS configuration: %w", err)
	}
	return NewClientFromConfig(cfg)
}

// GetItem implements ddb.Client. The second return is false for an absent item.
func (c *Client) GetItem(ctx context.Context, in ddb.GetInput) (ddb.Item, bool, error) {
	key, err := keyItem(in.Key)
	if err != nil {
		return nil, false, fmt.Errorf("%w: key: %v", errs.ErrInvalid, err)
	}
	out, err := c.sdk.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(in.Table),
		Key:            key,
		ConsistentRead: aws.Bool(in.Consistent),
	})
	if err != nil {
		return nil, false, classify(ctx, err)
	}
	if len(out.Item) == 0 {
		return nil, false, nil
	}
	item, err := fromSDKItem(out.Item)
	if err != nil {
		return nil, false, err
	}
	return item, true, nil
}

// PutItem implements ddb.Client with conditional attribute_not_exists checks.
func (c *Client) PutItem(ctx context.Context, in ddb.Put) error {
	item, err := toSDKItem(in.Item)
	if err != nil {
		return fmt.Errorf("%w: item: %v", errs.ErrInvalid, err)
	}
	b := newExprBuilder()
	conds := make([]ddb.Cond, 0, len(in.AbsentKeys)+len(in.Conds))
	for _, k := range in.AbsentKeys {
		conds = append(conds, ddb.Cond{Attr: k, Op: ddb.OpNotExists})
	}
	conds = append(conds, in.Conds...)
	cond, err := b.condition(conds)
	if err != nil {
		return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	names, values := b.finish()
	input := &dynamodb.PutItemInput{TableName: aws.String(in.Table), Item: item}
	if cond != "" {
		input.ConditionExpression = aws.String(cond)
		input.ExpressionAttributeNames = names
		input.ExpressionAttributeValues = values
	}
	if _, err := c.sdk.PutItem(ctx, input); err != nil {
		return classify(ctx, err)
	}
	return nil
}

// UpdateItem implements ddb.Client and returns the item as it is after the update.
func (c *Client) UpdateItem(ctx context.Context, in ddb.Update) (ddb.Item, error) {
	key, err := keyItem(in.Key)
	if err != nil {
		return nil, fmt.Errorf("%w: key: %v", errs.ErrInvalid, err)
	}
	b := newExprBuilder()
	upd, err := b.update(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	cond, err := b.condition(in.Conds)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	names, values := b.finish()
	input := &dynamodb.UpdateItemInput{
		TableName:                 aws.String(in.Table),
		Key:                       key,
		UpdateExpression:          aws.String(upd),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: values,
		ReturnValues:              types.ReturnValueAllNew,
	}
	if cond != "" {
		input.ConditionExpression = aws.String(cond)
	}
	out, err := c.sdk.UpdateItem(ctx, input)
	if err != nil {
		return nil, classify(ctx, err)
	}
	return fromSDKItem(out.Attributes)
}

// TransactWriteItems implements ddb.Client. All operations commit or none do.
func (c *Client) TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error {
	if len(ops) == 0 || len(ops) > 100 {
		return fmt.Errorf("%w: transaction needs 1-100 operations", errs.ErrInvalid)
	}
	items := make([]types.TransactWriteItem, 0, len(ops))
	for _, op := range ops {
		switch {
		case op.Put != nil:
			item, err := toSDKItem(op.Put.Item)
			if err != nil {
				return fmt.Errorf("%w: item: %v", errs.ErrInvalid, err)
			}
			b := newExprBuilder()
			conds := make([]ddb.Cond, 0, len(op.Put.AbsentKeys)+len(op.Put.Conds))
			for _, k := range op.Put.AbsentKeys {
				conds = append(conds, ddb.Cond{Attr: k, Op: ddb.OpNotExists})
			}
			conds = append(conds, op.Put.Conds...)
			cond, err := b.condition(conds)
			if err != nil {
				return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
			}
			p := &types.Put{TableName: aws.String(op.Put.Table), Item: item}
			if cond != "" {
				names, values := b.finish()
				p.ConditionExpression = aws.String(cond)
				p.ExpressionAttributeNames = names
				p.ExpressionAttributeValues = values
			}
			items = append(items, types.TransactWriteItem{Put: p})
		case op.Update != nil:
			key, err := keyItem(op.Update.Key)
			if err != nil {
				return fmt.Errorf("%w: key: %v", errs.ErrInvalid, err)
			}
			b := newExprBuilder()
			upd, err := b.update(*op.Update)
			if err != nil {
				return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
			}
			cond, err := b.condition(op.Update.Conds)
			if err != nil {
				return fmt.Errorf("%w: %v", errs.ErrInvalid, err)
			}
			names, values := b.finish()
			u := &types.Update{
				TableName:                 aws.String(op.Update.Table),
				Key:                       key,
				UpdateExpression:          aws.String(upd),
				ExpressionAttributeNames:  names,
				ExpressionAttributeValues: values,
			}
			if cond != "" {
				u.ConditionExpression = aws.String(cond)
			}
			items = append(items, types.TransactWriteItem{Update: u})
		default:
			return fmt.Errorf("%w: empty write operation", errs.ErrInvalid)
		}
	}
	if _, err := c.sdk.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items}); err != nil {
		return classify(ctx, err)
	}
	return nil
}

// Query implements ddb.Client. Only key-condition queries are issued; the
// bridge never scans. GSI reads are eventually consistent, so ConsistentRead
// is set only for the base table.
func (c *Client) Query(ctx context.Context, in ddb.QueryInput) (ddb.QueryOutput, error) {
	if in.PartitionAttr == "" {
		return ddb.QueryOutput{}, fmt.Errorf("%w: partition attribute", errs.ErrInvalid)
	}
	b := newExprBuilder()
	pk := b.name(in.PartitionAttr)
	v, err := b.value(ddb.S(in.PartitionValue))
	if err != nil {
		return ddb.QueryOutput{}, fmt.Errorf("%w: %v", errs.ErrInvalid, err)
	}
	start, err := keyItem(in.StartKey)
	if err != nil {
		return ddb.QueryOutput{}, fmt.Errorf("%w: start key: %v", errs.ErrInvalid, err)
	}
	names, values := b.finish()
	input := &dynamodb.QueryInput{
		TableName:                 aws.String(in.Table),
		KeyConditionExpression:    aws.String(pk + " = " + v),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: values,
		ExclusiveStartKey:         start,
	}
	if in.Index != "" {
		input.IndexName = aws.String(in.Index)
	} else if in.Consistent {
		input.ConsistentRead = aws.Bool(true)
	}
	if in.Limit > 0 {
		input.Limit = aws.Int32(int32(in.Limit))
	}
	out, err := c.sdk.Query(ctx, input)
	if err != nil {
		return ddb.QueryOutput{}, classify(ctx, err)
	}
	result := ddb.QueryOutput{Items: make([]ddb.Item, 0, len(out.Items))}
	for _, raw := range out.Items {
		item, err := fromSDKItem(raw)
		if err != nil {
			return ddb.QueryOutput{}, err
		}
		result.Items = append(result.Items, item)
	}
	if len(out.LastEvaluatedKey) > 0 {
		lk, err := fromSDKItem(out.LastEvaluatedKey)
		if err != nil {
			return ddb.QueryOutput{}, err
		}
		result.LastKey = lk
	}
	return result, nil
}

var _ ddb.Client = (*Client)(nil)
