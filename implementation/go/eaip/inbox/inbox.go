package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"eaip/authz"
	"eaip/errs"
)

// DefaultPageSize and MaxPageSize bound a listing page.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

var notificationIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Notification is one inbox row written by the notification consumer.
type Notification struct {
	TenantID       string
	NotificationID string
	Recipient      string
	ApprovalID     string
	Title          string
	CreatedAt      time.Time
}

// Item is the caller-visible notification. It carries no tenant or recipient fields.
type Item struct {
	NotificationID string    `json:"notification_id"`
	ApprovalID     string    `json:"approval_id"`
	Title          string    `json:"title"`
	CreatedAt      time.Time `json:"created_at"`
	Read           bool      `json:"read"`
}

// Page is one listing page. NextCursor is empty on the last page.
type Page struct {
	Items      []Item `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// Inbox is the reviewer inbox contract.
type Inbox interface {
	List(ctx context.Context, p authz.Principal, limit int, cursor string) (Page, error)
	MarkRead(ctx context.Context, p authz.Principal, notificationID string) error
	UnreadCount(ctx context.Context, p authz.Principal) (int64, error)
}

// ValidNotificationID reports whether an identifier is well formed.
func ValidNotificationID(id string) bool { return notificationIDRE.MatchString(id) }

// ValidatePrincipal rejects identities that cannot be keyed safely. The '#'
// separator is reserved in the recipient key, so it is refused rather than escaped.
func ValidatePrincipal(p authz.Principal) error {
	for name, v := range map[string]string{"tenant": p.TenantID, "subject": p.Subject} {
		if v == "" || len(v) > 256 || !utf8.ValidString(v) || strings.Contains(v, "#") {
			return fmt.Errorf("%w: %s", errs.ErrInvalid, name)
		}
	}
	return nil
}

// RecipientKey is the tenant-scoped recipient partition value.
func RecipientKey(tenant, subject string) string { return tenant + "#" + subject }

// CounterID is the deterministic counter key derived from the subject digest,
// so counter rows never expose a raw subject in key attributes.
func CounterID(subject string) string {
	sum := sha256.Sum256([]byte(subject))
	return "COUNTER#" + hex.EncodeToString(sum[:])
}

// SortKey is the deterministic sortable key for the recipient index.
func SortKey(createdAt time.Time, notificationID string) string {
	return createdAt.UTC().Format(time.RFC3339Nano) + "#" + notificationID
}

func validateNotification(n Notification) error {
	if err := ValidatePrincipal(authz.Principal{TenantID: n.TenantID, Subject: n.Recipient}); err != nil {
		return err
	}
	if !ValidNotificationID(n.NotificationID) || !ValidNotificationID(n.ApprovalID) {
		return fmt.Errorf("%w: identifiers", errs.ErrInvalid)
	}
	if n.CreatedAt.IsZero() || utf8.RuneCountInString(n.Title) > 200 {
		return fmt.Errorf("%w: notification fields", errs.ErrInvalid)
	}
	return nil
}

func validatePage(limit int) (int, error) {
	if limit == 0 {
		return DefaultPageSize, nil
	}
	if limit < 1 || limit > MaxPageSize {
		return 0, fmt.Errorf("%w: limit must be 1-%d", errs.ErrInvalid, MaxPageSize)
	}
	return limit, nil
}
