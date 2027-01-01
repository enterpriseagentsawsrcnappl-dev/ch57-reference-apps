package store

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"eaip/ddb"
	"eaip/errs"
)

// toAttribute converts a validated JSON-derived value into a DynamoDB attribute.
// Numbers keep their original decimal text; nothing passes through float64.
func toAttribute(v any) (ddb.AttributeValue, error) {
	switch x := v.(type) {
	case nil:
		return ddb.Null(), nil
	case bool:
		return ddb.Bool(x), nil
	case string:
		return ddb.S(x), nil
	case json.Number:
		return ddb.Number(string(x))
	case map[string]any:
		m, err := toItem(x)
		if err != nil {
			return ddb.AttributeValue{}, err
		}
		return ddb.M(m), nil
	case []any:
		list := make([]ddb.AttributeValue, 0, len(x))
		for _, item := range x {
			a, err := toAttribute(item)
			if err != nil {
				return ddb.AttributeValue{}, err
			}
			list = append(list, a)
		}
		return ddb.L(list), nil
	}
	return ddb.AttributeValue{}, fmt.Errorf("store: unsupported attribute type %T", v)
}

func toItem(m map[string]any) (ddb.Item, error) {
	out := make(ddb.Item, len(m))
	for k, v := range m {
		a, err := toAttribute(v)
		if err != nil {
			return nil, err
		}
		out[k] = a
	}
	return out, nil
}

// fromAttribute converts a stored attribute back into a Go value. Numbers are
// returned as json.Number carrying the stored decimal text.
func fromAttribute(a ddb.AttributeValue) (any, error) {
	switch a.Kind() {
	case ddb.KindNull:
		return nil, nil
	case ddb.KindBool:
		return a.Boolean(), nil
	case ddb.KindS:
		return a.Text(), nil
	case ddb.KindN:
		if _, err := ddb.Number(a.Text()); err != nil {
			return nil, errs.ErrDataIntegrity
		}
		return json.Number(a.Text()), nil
	case ddb.KindM:
		return fromItem(a.Map())
	case ddb.KindL:
		out := make([]any, 0, len(a.List()))
		for _, item := range a.List() {
			v, err := fromAttribute(item)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, errs.ErrDataIntegrity
}

func fromItem(it ddb.Item) (map[string]any, error) {
	out := make(map[string]any, len(it))
	for k, a := range it {
		v, err := fromAttribute(a)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// itemString reads a required string attribute, failing closed as data integrity.
func itemString(it ddb.Item, name string) (string, error) {
	a, ok := it[name]
	if !ok || a.Kind() != ddb.KindS || a.Text() == "" {
		return "", fmt.Errorf("%w: attribute %s", errs.ErrDataIntegrity, name)
	}
	return a.Text(), nil
}

// itemInt reads a required integer attribute.
func itemInt(it ddb.Item, name string) (int64, error) {
	a, ok := it[name]
	if !ok || a.Kind() != ddb.KindN {
		return 0, fmt.Errorf("%w: attribute %s", errs.ErrDataIntegrity, name)
	}
	n, err := strconv.ParseInt(a.Text(), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: attribute %s is not an integer", errs.ErrDataIntegrity, name)
	}
	return n, nil
}

// itemTime reads a required RFC 3339 timestamp, strictly.
func itemTime(it ddb.Item, name string) (time.Time, error) {
	s, err := itemString(it, name)
	if err != nil {
		return time.Time{}, err
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: attribute %s is not RFC 3339", errs.ErrDataIntegrity, name)
	}
	return t.UTC(), nil
}
