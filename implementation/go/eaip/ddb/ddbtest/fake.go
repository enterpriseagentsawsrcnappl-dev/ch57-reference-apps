// Package ddbtest provides an in-memory fake of the ddb.Client contract for
// unit tests. It evaluates conditions, atomic transactions, GSI-style queries
// and pagination keys. It is not a DynamoDB emulator: it does not model
// capacity, TTL, eventual consistency or throttling.
package ddbtest

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"sync"

	"eaip/ddb"
	"eaip/errs"
)

type index struct {
	partAttr string
	sortAttr string
}

type table struct {
	hash    string
	rng     string
	items   map[string]ddb.Item
	indexes map[string]index
}

// Fake implements ddb.Client in memory.
type Fake struct {
	mu     sync.Mutex
	tables map[string]*table
	// FailOn makes every call of the named operation return the error.
	// Operation names: GetItem, PutItem, UpdateItem, TransactWriteItems, Query.
	FailOn map[string]error
	// Calls counts invocations per operation name.
	Calls map[string]int
}

// New returns an empty fake.
func New() *Fake {
	return &Fake{tables: map[string]*table{}, FailOn: map[string]error{}, Calls: map[string]int{}}
}

// CreateTable declares a table with a hash key and an optional range key.
func (f *Fake) CreateTable(name, hash, rng string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tables[name] = &table{hash: hash, rng: rng, items: map[string]ddb.Item{}, indexes: map[string]index{}}
}

// CreateIndex declares a GSI on a table.
func (f *Fake) CreateIndex(tableName, indexName, partAttr, sortAttr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tables[tableName].indexes[indexName] = index{partAttr: partAttr, sortAttr: sortAttr}
}

// Count returns the number of stored items in a table.
func (f *Fake) Count(tableName string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.tables[tableName].items)
}

// Raw returns a stored item by its key for assertions.
func (f *Fake) Raw(tableName string, key ddb.Item) (ddb.Item, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tables[tableName]
	k, ok := t.keyOf(key)
	if !ok {
		return nil, false
	}
	it, ok := t.items[k]
	return it, ok
}

func (t *table) keyAttrs() []string {
	if t.rng == "" {
		return []string{t.hash}
	}
	return []string{t.hash, t.rng}
}

func (t *table) keyOf(item ddb.Item) (string, bool) {
	return ddb.KeyString(t.keyAttrs(), item)
}

func (f *Fake) begin(op string) error {
	f.Calls[op]++
	return f.FailOn[op]
}

// GetItem implements ddb.Client.
func (f *Fake) GetItem(_ context.Context, in ddb.GetInput) (ddb.Item, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("GetItem"); err != nil {
		return nil, false, err
	}
	t, ok := f.tables[in.Table]
	if !ok {
		return nil, false, fmt.Errorf("unknown table %s", in.Table)
	}
	k, ok := t.keyOf(in.Key)
	if !ok {
		return nil, false, errors.New("incomplete key")
	}
	it, ok := t.items[k]
	if !ok {
		return nil, false, nil
	}
	return copyItem(it), true, nil
}

// PutItem implements ddb.Client.
func (f *Fake) PutItem(_ context.Context, in ddb.Put) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("PutItem"); err != nil {
		return err
	}
	t, ok := f.tables[in.Table]
	if !ok {
		return fmt.Errorf("unknown table %s", in.Table)
	}
	k, ok := t.keyOf(in.Item)
	if !ok {
		return errors.New("incomplete key")
	}
	existing, exists := t.items[k]
	if err := checkPut(in, existing, exists); err != nil {
		return err
	}
	t.items[k] = copyItem(in.Item)
	return nil
}

func checkPut(in ddb.Put, existing ddb.Item, exists bool) error {
	for _, a := range in.AbsentKeys {
		if exists {
			if _, has := existing[a]; has {
				return errs.ErrConditionFailed
			}
		}
	}
	for _, c := range in.Conds {
		if !evalCond(c, existing, exists) {
			return errs.ErrConditionFailed
		}
	}
	return nil
}

// UpdateItem implements ddb.Client.
func (f *Fake) UpdateItem(_ context.Context, in ddb.Update) (ddb.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("UpdateItem"); err != nil {
		return nil, err
	}
	t, ok := f.tables[in.Table]
	if !ok {
		return nil, fmt.Errorf("unknown table %s", in.Table)
	}
	k, ok := t.keyOf(in.Key)
	if !ok {
		return nil, errors.New("incomplete key")
	}
	next, err := applyUpdate(t, in, t.items[k], t.items[k] != nil)
	if err != nil {
		return nil, err
	}
	t.items[k] = next
	return copyItem(next), nil
}

func applyUpdate(t *table, in ddb.Update, existing ddb.Item, exists bool) (ddb.Item, error) {
	for _, c := range in.Conds {
		if !evalCond(c, existing, exists) {
			return nil, errs.ErrConditionFailed
		}
	}
	next := copyItem(existing)
	if next == nil {
		next = ddb.Item{}
	}
	for name, v := range in.Key {
		next[name] = v
	}
	for name, v := range in.Set {
		next[name] = v
	}
	for name, delta := range in.Add {
		cur := int64(0)
		if v, ok := next[name]; ok {
			if v.Kind() != ddb.KindN {
				return nil, fmt.Errorf("attribute %s is not numeric", name)
			}
			parsed, ok := new(big.Int).SetString(v.Text(), 10)
			if !ok || !parsed.IsInt64() {
				return nil, fmt.Errorf("attribute %s is not an integer", name)
			}
			cur = parsed.Int64()
		}
		next[name] = ddb.Int(cur + delta)
	}
	return next, nil
}

// TransactWriteItems implements ddb.Client. All-or-nothing.
func (f *Fake) TransactWriteItems(_ context.Context, ops []ddb.WriteOp) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("TransactWriteItems"); err != nil {
		return err
	}
	type staged struct {
		t    *table
		k    string
		item ddb.Item
	}
	var stagedWrites []staged
	lookup := func(t *table, k string) (ddb.Item, bool) {
		for _, s := range stagedWrites {
			if s.t == t && s.k == k {
				return s.item, s.item != nil
			}
		}
		it, ok := t.items[k]
		return it, ok
	}
	for _, op := range ops {
		switch {
		case op.Put != nil:
			t, ok := f.tables[op.Put.Table]
			if !ok {
				return fmt.Errorf("unknown table %s", op.Put.Table)
			}
			k, ok := t.keyOf(op.Put.Item)
			if !ok {
				return errors.New("incomplete key")
			}
			existing, exists := lookup(t, k)
			if err := checkPut(*op.Put, existing, exists); err != nil {
				return err
			}
			stagedWrites = append(stagedWrites, staged{t: t, k: k, item: copyItem(op.Put.Item)})
		case op.Update != nil:
			t, ok := f.tables[op.Update.Table]
			if !ok {
				return fmt.Errorf("unknown table %s", op.Update.Table)
			}
			k, ok := t.keyOf(op.Update.Key)
			if !ok {
				return errors.New("incomplete key")
			}
			existing, exists := lookup(t, k)
			next, err := applyUpdate(t, *op.Update, existing, exists)
			if err != nil {
				return err
			}
			stagedWrites = append(stagedWrites, staged{t: t, k: k, item: next})
		default:
			return errors.New("empty write op")
		}
	}
	for _, s := range stagedWrites {
		s.t.items[s.k] = s.item
	}
	return nil
}

func evalCond(c ddb.Cond, item ddb.Item, exists bool) bool {
	v, has := item[c.Attr]
	if !exists {
		has = false
	}
	switch c.Op {
	case ddb.OpExists:
		return has
	case ddb.OpNotExists:
		return !has
	case ddb.OpEq:
		return has && len(c.Values) == 1 && v.Equal(c.Values[0])
	case ddb.OpIn:
		if !has {
			return false
		}
		for _, cv := range c.Values {
			if v.Equal(cv) {
				return true
			}
		}
		return false
	case ddb.OpGT, ddb.OpGE, ddb.OpLT, ddb.OpLE:
		if !has || len(c.Values) != 1 || v.Kind() != ddb.KindN || c.Values[0].Kind() != ddb.KindN {
			return false
		}
		cmp, ok := ddb.CompareNumbers(v.Text(), c.Values[0].Text())
		if !ok {
			return false
		}
		switch c.Op {
		case ddb.OpGT:
			return cmp > 0
		case ddb.OpGE:
			return cmp >= 0
		case ddb.OpLT:
			return cmp < 0
		default:
			return cmp <= 0
		}
	}
	return false
}

// Query implements ddb.Client for the base table and declared GSIs.
func (f *Fake) Query(_ context.Context, in ddb.QueryInput) (ddb.QueryOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.begin("Query"); err != nil {
		return ddb.QueryOutput{}, err
	}
	t, ok := f.tables[in.Table]
	if !ok {
		return ddb.QueryOutput{}, fmt.Errorf("unknown table %s", in.Table)
	}
	partAttr, sortAttr := t.hash, t.rng
	keyAttrs := t.keyAttrs()
	if in.Index != "" {
		idx, ok := t.indexes[in.Index]
		if !ok {
			return ddb.QueryOutput{}, fmt.Errorf("unknown index %s", in.Index)
		}
		partAttr, sortAttr = idx.partAttr, idx.sortAttr
		keyAttrs = append(append([]string{}, t.keyAttrs()...), partAttr, sortAttr)
	}
	type row struct {
		item ddb.Item
		sort string
		base string
	}
	var rows []row
	for _, it := range t.items {
		pv, ok := it[partAttr]
		if !ok || pv.Kind() != ddb.KindS || pv.Text() != in.PartitionValue {
			continue
		}
		sv := ""
		if sortAttr != "" {
			s, ok := it[sortAttr]
			if !ok || s.Kind() != ddb.KindS {
				continue
			}
			sv = s.Text()
		}
		bk, _ := t.keyOf(it)
		rows = append(rows, row{item: it, sort: sv, base: bk})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].sort != rows[j].sort {
			return rows[i].sort < rows[j].sort
		}
		return rows[i].base < rows[j].base
	})
	start := 0
	if in.StartKey != nil {
		startSort := ""
		if sortAttr != "" {
			startSort = in.StartKey[sortAttr].Text()
		}
		startBase, _ := ddb.KeyString(t.keyAttrs(), in.StartKey)
		for start < len(rows) {
			r := rows[start]
			if r.sort > startSort || (r.sort == startSort && r.base > startBase) {
				break
			}
			start++
		}
	}
	limit := in.Limit
	if limit <= 0 {
		limit = len(rows)
	}
	end := start + limit
	if end > len(rows) {
		end = len(rows)
	}
	out := ddb.QueryOutput{}
	for _, r := range rows[start:end] {
		out.Items = append(out.Items, copyItem(r.item))
	}
	if end < len(rows) && end > start {
		last := rows[end-1].item
		lk := ddb.Item{}
		for _, a := range keyAttrs {
			if v, ok := last[a]; ok {
				lk[a] = v
			}
		}
		out.LastKey = lk
	}
	return out, nil
}

func copyItem(it ddb.Item) ddb.Item {
	if it == nil {
		return nil
	}
	cp := make(ddb.Item, len(it))
	for k, v := range it {
		cp[k] = v
	}
	return cp
}

var _ ddb.Client = (*Fake)(nil)
