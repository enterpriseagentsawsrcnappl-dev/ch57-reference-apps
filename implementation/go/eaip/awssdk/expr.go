package awssdk

import (
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"eaip/ddb"
)

// exprBuilder renders names and values with generated placeholders, so no
// attribute name or value is ever interpolated into an expression.
type exprBuilder struct {
	names  map[string]string
	values map[string]types.AttributeValue
}

func newExprBuilder() *exprBuilder {
	return &exprBuilder{names: map[string]string{}, values: map[string]types.AttributeValue{}}
}

func (b *exprBuilder) name(attr string) string {
	ph := fmt.Sprintf("#n%d", len(b.names))
	b.names[ph] = attr
	return ph
}

func (b *exprBuilder) value(a ddb.AttributeValue) (string, error) {
	sv, err := toSDK(a)
	if err != nil {
		return "", err
	}
	ph := fmt.Sprintf(":v%d", len(b.values))
	b.values[ph] = sv
	return ph, nil
}

// condition renders a list of conditions joined with AND. It returns "" for none.
func (b *exprBuilder) condition(conds []ddb.Cond) (string, error) {
	parts := make([]string, 0, len(conds))
	for _, c := range conds {
		n := b.name(c.Attr)
		switch c.Op {
		case ddb.OpExists:
			parts = append(parts, "attribute_exists("+n+")")
		case ddb.OpNotExists:
			parts = append(parts, "attribute_not_exists("+n+")")
		case ddb.OpEq:
			if len(c.Values) != 1 {
				return "", fmt.Errorf("awssdk: EQ needs one value")
			}
			v, err := b.value(c.Values[0])
			if err != nil {
				return "", err
			}
			parts = append(parts, n+" = "+v)
		case ddb.OpIn:
			if len(c.Values) == 0 || len(c.Values) > 100 {
				return "", fmt.Errorf("awssdk: IN needs 1-100 values")
			}
			phs := make([]string, 0, len(c.Values))
			for _, cv := range c.Values {
				v, err := b.value(cv)
				if err != nil {
					return "", err
				}
				phs = append(phs, v)
			}
			parts = append(parts, n+" IN ("+strings.Join(phs, ", ")+")")
		case ddb.OpGT, ddb.OpGE, ddb.OpLT, ddb.OpLE:
			if len(c.Values) != 1 {
				return "", fmt.Errorf("awssdk: comparison needs one value")
			}
			v, err := b.value(c.Values[0])
			if err != nil {
				return "", err
			}
			op := map[ddb.Op]string{ddb.OpGT: ">", ddb.OpGE: ">=", ddb.OpLT: "<", ddb.OpLE: "<="}[c.Op]
			parts = append(parts, n+" "+op+" "+v)
		default:
			return "", fmt.Errorf("awssdk: unsupported condition operator %d", c.Op)
		}
	}
	return strings.Join(parts, " AND "), nil
}

// finish returns nil maps for empty sections, because DynamoDB rejects empty
// ExpressionAttributeNames and ExpressionAttributeValues.
func (b *exprBuilder) finish() (map[string]string, map[string]types.AttributeValue) {
	var names map[string]string
	var values map[string]types.AttributeValue
	if len(b.names) > 0 {
		names = b.names
	}
	if len(b.values) > 0 {
		values = b.values
	}
	return names, values
}

// update renders SET and ADD sections for an update, with conditions.
func (b *exprBuilder) update(u ddb.Update) (string, error) {
	var sets []string
	keys := make([]string, 0, len(u.Set))
	for k := range u.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, err := b.value(u.Set[k])
		if err != nil {
			return "", err
		}
		sets = append(sets, b.name(k)+" = "+v)
	}
	var adds []string
	addKeys := make([]string, 0, len(u.Add))
	for k := range u.Add {
		addKeys = append(addKeys, k)
	}
	sort.Strings(addKeys)
	for _, k := range addKeys {
		v, err := b.value(ddb.Int(u.Add[k]))
		if err != nil {
			return "", err
		}
		adds = append(adds, b.name(k)+" "+v)
	}
	if len(sets) == 0 && len(adds) == 0 {
		return "", fmt.Errorf("awssdk: update has no SET or ADD section")
	}
	var out []string
	if len(sets) > 0 {
		out = append(out, "SET "+strings.Join(sets, ", "))
	}
	if len(adds) > 0 {
		out = append(out, "ADD "+strings.Join(adds, ", "))
	}
	return strings.Join(out, " "), nil
}

func keyItem(it ddb.Item) (map[string]types.AttributeValue, error) {
	return toSDKItem(it)
}
