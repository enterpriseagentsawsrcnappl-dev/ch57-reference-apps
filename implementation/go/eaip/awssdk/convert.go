// Package awssdk bridges the dependency-free EAIP DynamoDB contracts (package
// eaip/ddb) to AWS SDK for Go v2. Numbers are passed to the SDK as their
// original decimal text; nothing is converted through float64.
package awssdk

import (
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"eaip/ddb"
	"eaip/errs"
)

func toSDK(a ddb.AttributeValue) (types.AttributeValue, error) {
	switch a.Kind() {
	case ddb.KindS:
		return &types.AttributeValueMemberS{Value: a.Text()}, nil
	case ddb.KindN:
		if _, err := ddb.Number(a.Text()); err != nil {
			return nil, err
		}
		return &types.AttributeValueMemberN{Value: a.Text()}, nil
	case ddb.KindBool:
		return &types.AttributeValueMemberBOOL{Value: a.Boolean()}, nil
	case ddb.KindNull:
		return &types.AttributeValueMemberNULL{Value: true}, nil
	case ddb.KindM:
		m, err := toSDKItem(a.Map())
		if err != nil {
			return nil, err
		}
		return &types.AttributeValueMemberM{Value: m}, nil
	case ddb.KindL:
		list := make([]types.AttributeValue, 0, len(a.List()))
		for _, item := range a.List() {
			v, err := toSDK(item)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return &types.AttributeValueMemberL{Value: list}, nil
	}
	return nil, fmt.Errorf("awssdk: unsupported attribute kind %d", a.Kind())
}

func toSDKItem(it ddb.Item) (map[string]types.AttributeValue, error) {
	if it == nil {
		return nil, nil
	}
	out := make(map[string]types.AttributeValue, len(it))
	for k, v := range it {
		sv, err := toSDK(v)
		if err != nil {
			return nil, fmt.Errorf("attribute %s: %w", k, err)
		}
		out[k] = sv
	}
	return out, nil
}

// fromSDK converts a returned attribute. Binary and set types are not used by
// EAIP and are rejected as data-integrity failures.
func fromSDK(v types.AttributeValue) (ddb.AttributeValue, error) {
	switch x := v.(type) {
	case *types.AttributeValueMemberS:
		return ddb.S(x.Value), nil
	case *types.AttributeValueMemberN:
		n, err := ddb.Number(x.Value)
		if err != nil {
			return ddb.AttributeValue{}, fmt.Errorf("%w: number", errs.ErrDataIntegrity)
		}
		return n, nil
	case *types.AttributeValueMemberBOOL:
		return ddb.Bool(x.Value), nil
	case *types.AttributeValueMemberNULL:
		return ddb.Null(), nil
	case *types.AttributeValueMemberM:
		m, err := fromSDKItem(x.Value)
		if err != nil {
			return ddb.AttributeValue{}, err
		}
		return ddb.M(m), nil
	case *types.AttributeValueMemberL:
		list := make([]ddb.AttributeValue, 0, len(x.Value))
		for _, item := range x.Value {
			a, err := fromSDK(item)
			if err != nil {
				return ddb.AttributeValue{}, err
			}
			list = append(list, a)
		}
		return ddb.L(list), nil
	}
	return ddb.AttributeValue{}, fmt.Errorf("%w: unsupported attribute type", errs.ErrDataIntegrity)
}

func fromSDKItem(m map[string]types.AttributeValue) (ddb.Item, error) {
	if m == nil {
		return nil, nil
	}
	out := make(ddb.Item, len(m))
	for k, v := range m {
		a, err := fromSDK(v)
		if err != nil {
			return nil, err
		}
		out[k] = a
	}
	return out, nil
}
