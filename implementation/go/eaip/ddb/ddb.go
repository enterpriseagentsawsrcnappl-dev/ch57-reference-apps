// Package ddb defines the dependency-free DynamoDB value model and the narrow
// transport contracts used by the EAIP Go packages. The concrete AWS SDK for
// Go v2 bridge lives in the nested module eaip/awssdk; this package never imports it.
package ddb

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Kind is the DynamoDB attribute type.
type Kind uint8

const (
	KindNull Kind = iota
	KindS
	KindN
	KindBool
	KindM
	KindL
)

// AttributeValue is a DynamoDB attribute value. Numbers are carried as their
// original decimal text so that integers above 2^53 keep their exact value.
type AttributeValue struct {
	kind Kind
	text string
	b    bool
	m    Item
	l    []AttributeValue
}

// Item is a map of attribute names to values.
type Item map[string]AttributeValue

var numberRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// maxExponent bounds literal exponents so exact comparison cannot be used for resource exhaustion.
const maxExponent = 400

func exponentOf(text string) int {
	idx := strings.IndexAny(text, "eE")
	if idx < 0 {
		return 0
	}
	e, err := strconv.Atoi(text[idx+1:])
	if err != nil {
		return maxExponent + 1
	}
	return e
}

// S returns a string attribute.
func S(v string) AttributeValue { return AttributeValue{kind: KindS, text: v} }

// Bool returns a boolean attribute.
func Bool(v bool) AttributeValue { return AttributeValue{kind: KindBool, b: v} }

// Null returns a NULL attribute.
func Null() AttributeValue { return AttributeValue{kind: KindNull} }

// M returns a map attribute. The map is copied.
func M(v Item) AttributeValue {
	cp := make(Item, len(v))
	for k, x := range v {
		cp[k] = x
	}
	return AttributeValue{kind: KindM, m: cp}
}

// L returns a list attribute. The slice is copied.
func L(v []AttributeValue) AttributeValue {
	cp := make([]AttributeValue, len(v))
	copy(cp, v)
	return AttributeValue{kind: KindL, l: cp}
}

// Number returns a number attribute from its decimal text, validating the literal.
func Number(text string) (AttributeValue, error) {
	if !numberRE.MatchString(text) {
		return AttributeValue{}, fmt.Errorf("ddb: %q is not a decimal number literal", text)
	}
	if e := exponentOf(text); e > maxExponent || e < -maxExponent {
		return AttributeValue{}, fmt.Errorf("ddb: number exponent out of range")
	}
	return AttributeValue{kind: KindN, text: text}, nil
}

// Int returns a number attribute for an integer.
func Int(v int64) AttributeValue {
	return AttributeValue{kind: KindN, text: fmt.Sprintf("%d", v)}
}

// Kind reports the attribute type.
func (a AttributeValue) Kind() Kind { return a.kind }

// Text returns the string value (S) or the decimal text (N). Other kinds return "".
func (a AttributeValue) Text() string { return a.text }

// Boolean returns the BOOL value.
func (a AttributeValue) Boolean() bool { return a.b }

// Map returns the M value. The returned map must not be modified.
func (a AttributeValue) Map() Item { return a.m }

// List returns the L value. The returned slice must not be modified.
func (a AttributeValue) List() []AttributeValue { return a.l }

// Equal reports deep equality. Numbers compare by decimal value.
func (a AttributeValue) Equal(o AttributeValue) bool {
	if a.kind != o.kind {
		return false
	}
	switch a.kind {
	case KindNull:
		return true
	case KindS:
		return a.text == o.text
	case KindN:
		c, ok := CompareNumbers(a.text, o.text)
		return ok && c == 0
	case KindBool:
		return a.b == o.b
	case KindM:
		if len(a.m) != len(o.m) {
			return false
		}
		for k, v := range a.m {
			ov, ok := o.m[k]
			if !ok || !v.Equal(ov) {
				return false
			}
		}
		return true
	case KindL:
		if len(a.l) != len(o.l) {
			return false
		}
		for i := range a.l {
			if !a.l[i].Equal(o.l[i]) {
				return false
			}
		}
		return true
	}
	return false
}

// Op is a condition operator.
type Op uint8

const (
	OpExists Op = iota + 1
	OpNotExists
	OpEq
	OpIn
	OpGT
	OpGE
	OpLT
	OpLE
)

// Cond is a condition on one attribute of the target item.
type Cond struct {
	Attr   string
	Op     Op
	Values []AttributeValue
}

// Put writes a whole item. AbsentKeys lists attributes that must not exist on
// the target item (typically the primary key attributes).
type Put struct {
	Table      string
	Item       Item
	AbsentKeys []string
	Conds      []Cond
}

// Update changes an existing item (or creates it when absent). Set assigns
// attributes, Add increments numeric attributes, Conds gate the write. A failed
// condition returns errs.ErrConditionFailed and writes nothing.
type Update struct {
	Table string
	Key   Item
	Set   Item
	Add   map[string]int64
	Conds []Cond
}

// WriteOp is one member of a transactional write: exactly one field is set.
type WriteOp struct {
	Put    *Put
	Update *Update
}

// GetInput reads one item by primary key.
type GetInput struct {
	Table      string
	Key        Item
	Consistent bool
}

// QueryInput queries a partition of a table or index.
type QueryInput struct {
	Table          string
	Index          string // empty for the base table
	PartitionAttr  string
	PartitionValue string
	Limit          int
	StartKey       Item
	Consistent     bool
}

// QueryOutput is one page of query results.
type QueryOutput struct {
	Items   []Item
	LastKey Item
}

// CompareNumbers compares two decimal literals exactly. ok is false when either
// is not a valid literal.
func CompareNumbers(a, b string) (int, bool) {
	ra, ok1 := new(big.Rat).SetString(a)
	rb, ok2 := new(big.Rat).SetString(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	return ra.Cmp(rb), true
}

// KeyString returns a deterministic string for a primary key, used by fakes.
func KeyString(attrs []string, item Item) (string, bool) {
	out := ""
	for _, name := range attrs {
		v, ok := item[name]
		if !ok || v.kind != KindS && v.kind != KindN {
			return "", false
		}
		out += fmt.Sprintf("%d:%s|", len(v.text), v.text)
	}
	return out, true
}

// Client is the full transport contract. Concrete bridges implement it; each
// package consumes only the narrow subset it needs. Conditional failures must
// return errs.ErrConditionFailed and dependency failures errs.ErrUnavailable.
type Client interface {
	GetItem(ctx context.Context, in GetInput) (Item, bool, error)
	PutItem(ctx context.Context, in Put) error
	// UpdateItem returns the item as it is after the update (ALL_NEW).
	UpdateItem(ctx context.Context, in Update) (Item, error)
	TransactWriteItems(ctx context.Context, ops []WriteOp) error
	Query(ctx context.Context, in QueryInput) (QueryOutput, error)
}
