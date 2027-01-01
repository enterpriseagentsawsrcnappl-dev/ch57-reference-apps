package inbox

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"eaip/authz"
	"eaip/errs"
)

// MemoryApprovalInbox is a process-local inbox for tests and local teaching.
// It is not a horizontally scalable production store.
type MemoryApprovalInbox struct {
	mu       sync.Mutex
	codec    *CursorCodec
	items    map[string]memRow
	counters map[string]int64
}

type memRow struct {
	n      Notification
	read   bool
	readAt time.Time
}

// NewMemoryApprovalInbox returns an empty inbox that paginates with codec.
func NewMemoryApprovalInbox(codec *CursorCodec) (*MemoryApprovalInbox, error) {
	if codec == nil {
		return nil, fmt.Errorf("%w: cursor codec is required", errs.ErrInvalid)
	}
	return &MemoryApprovalInbox{codec: codec, items: map[string]memRow{}, counters: map[string]int64{}}, nil
}

func pairKey(tenant, id string) string { return fmt.Sprintf("%d:%s|%s", len(tenant), tenant, id) }

// Deliver stores a notification and increments the recipient's unread counter.
// A duplicate delivery is a no-op and returns created=false.
func (m *MemoryApprovalInbox) Deliver(_ context.Context, n Notification) (bool, error) {
	if err := validateNotification(n); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := pairKey(n.TenantID, n.NotificationID)
	if _, ok := m.items[k]; ok {
		return false, nil
	}
	m.items[k] = memRow{n: n}
	m.counters[pairKey(n.TenantID, CounterID(n.Recipient))]++
	return true, nil
}

// List implements Inbox. Items are ordered by created_at then notification ID.
func (m *MemoryApprovalInbox) List(_ context.Context, p authz.Principal, limit int, cursor string) (Page, error) {
	if err := ValidatePrincipal(p); err != nil {
		return Page{}, err
	}
	size, err := validatePage(limit)
	if err != nil {
		return Page{}, err
	}
	var after string
	hasAfter := false
	if cursor != "" {
		key, err := m.codec.Decode(cursor, p.TenantID, p.Subject)
		if err != nil {
			return Page{}, err
		}
		after, hasAfter = key["created_at_notification_id"]
		if !hasAfter || len(key) != 1 {
			return Page{}, errs.ErrCursor
		}
	}
	m.mu.Lock()
	var rows []memRow
	for _, r := range m.items {
		if r.n.TenantID == p.TenantID && r.n.Recipient == p.Subject {
			rows = append(rows, r)
		}
	}
	m.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool {
		return SortKey(rows[i].n.CreatedAt, rows[i].n.NotificationID) < SortKey(rows[j].n.CreatedAt, rows[j].n.NotificationID)
	})
	start := 0
	if hasAfter {
		for start < len(rows) && SortKey(rows[start].n.CreatedAt, rows[start].n.NotificationID) <= after {
			start++
		}
	}
	end := start + size
	if end > len(rows) {
		end = len(rows)
	}
	page := Page{Items: []Item{}}
	for _, r := range rows[start:end] {
		page.Items = append(page.Items, toItem(r))
	}
	if end < len(rows) && end > start {
		last := rows[end-1]
		token, err := m.codec.Encode(p.TenantID, p.Subject,
			map[string]string{"created_at_notification_id": SortKey(last.n.CreatedAt, last.n.NotificationID)})
		if err != nil {
			return Page{}, err
		}
		page.NextCursor = token
	}
	return page, nil
}

func toItem(r memRow) Item {
	return Item{NotificationID: r.n.NotificationID, ApprovalID: r.n.ApprovalID, Title: r.n.Title,
		CreatedAt: r.n.CreatedAt.UTC(), Read: r.read}
}

// MarkRead implements Inbox. Missing, already-read and out-of-scope notifications
// all return errs.ErrNotFound.
func (m *MemoryApprovalInbox) MarkRead(_ context.Context, p authz.Principal, notificationID string) error {
	if err := ValidatePrincipal(p); err != nil {
		return err
	}
	if !ValidNotificationID(notificationID) {
		return errs.ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := pairKey(p.TenantID, notificationID)
	r, ok := m.items[k]
	if !ok || r.n.Recipient != p.Subject || r.read {
		return errs.ErrNotFound
	}
	ck := pairKey(p.TenantID, CounterID(p.Subject))
	if m.counters[ck] <= 0 {
		return errs.ErrNotFound
	}
	r.read = true
	r.readAt = time.Now().UTC()
	m.items[k] = r
	m.counters[ck]--
	return nil
}

// UnreadCount implements Inbox from the materialized counter.
func (m *MemoryApprovalInbox) UnreadCount(_ context.Context, p authz.Principal) (int64, error) {
	if err := ValidatePrincipal(p); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counters[pairKey(p.TenantID, CounterID(p.Subject))], nil
}

var _ Inbox = (*MemoryApprovalInbox)(nil)
