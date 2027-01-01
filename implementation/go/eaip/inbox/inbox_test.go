package inbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"eaip/authz"
	"eaip/ddb"
	"eaip/ddb/ddbtest"
	"eaip/errs"
)

var testKey = bytes.Repeat([]byte{0x5a}, 32)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClock() *clock { return &clock{t: time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)} }

const (
	inboxTable = "eaip-inbox"
	inboxIndex = DefaultIndex
)

var (
	alice       = authz.Principal{TenantID: "tenant-a", Subject: "alice"}
	bob         = authz.Principal{TenantID: "tenant-a", Subject: "bob"}
	otherTenant = authz.Principal{TenantID: "tenant-b", Subject: "alice"}
)

type backend interface {
	Deliver(ctx context.Context, n Notification) (bool, error)
	List(ctx context.Context, p authz.Principal, limit int, cursor string) (Page, error)
	MarkRead(ctx context.Context, p authz.Principal, id string) error
	UnreadCount(ctx context.Context, p authz.Principal) (int64, error)
}

// dynamoBackend adapts the DynamoDB inbox so it satisfies the test contract.
type dynamoBackend struct {
	*DynamoApprovalInbox
	fake *ddbtest.Fake
}

func newBackends(t *testing.T, c *clock) map[string]backend {
	t.Helper()
	codec, err := NewCursorCodec(testKey, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	mem, err := NewMemoryApprovalInbox(codec)
	if err != nil {
		t.Fatal(err)
	}
	fake := newFake()
	dyn, err := NewDynamoApprovalInbox(fake, inboxTable, inboxIndex, codec)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]backend{"memory": mem, "dynamodb": dynamoBackend{dyn, fake}}
}

func newFake() *ddbtest.Fake {
	f := ddbtest.New()
	f.CreateTable(inboxTable, "tenant_id", "notification_id")
	f.CreateIndex(inboxTable, inboxIndex, "tenant_recipient", "created_at_notification_id")
	return f
}

func note(id string, recipient string, at time.Time) Notification {
	return Notification{TenantID: "tenant-a", NotificationID: id, Recipient: recipient,
		ApprovalID: "apr_" + id, Title: "Review " + id, CreatedAt: at}
}

func forEach(t *testing.T, c *clock, fn func(t *testing.T, b backend)) {
	for name, b := range newBackends(t, c) {
		b := b
		t.Run(name, func(t *testing.T) { fn(t, b) })
	}
}

func TestListPagesWithoutDuplicatesOrLoss(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		base := c.Now()
		for i := 0; i < 5; i++ {
			// Two notifications share a timestamp to exercise the sort tie-breaker.
			at := base.Add(time.Duration(i/2) * time.Second)
			if _, err := b.Deliver(context.Background(), note(fmt.Sprintf("n%02d", i), "alice", at)); err != nil {
				t.Fatal(err)
			}
		}
		seen := map[string]bool{}
		cursor := ""
		pages := 0
		for {
			page, err := b.List(context.Background(), alice, 2, cursor)
			if err != nil {
				t.Fatal(err)
			}
			pages++
			for _, it := range page.Items {
				if seen[it.NotificationID] {
					t.Fatalf("duplicate %s across pages", it.NotificationID)
				}
				seen[it.NotificationID] = true
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
		if len(seen) != 5 || pages != 3 {
			t.Fatalf("expected 5 items over 3 pages, got %d items over %d pages", len(seen), pages)
		}
	})
}

func TestTenantAndSubjectScopeListingAndMarkRead(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		_, _ = b.Deliver(context.Background(), note("n1", "alice", c.Now()))
		page, err := b.List(context.Background(), bob, 10, "")
		if err != nil || len(page.Items) != 0 {
			t.Fatalf("bob must not see alice's notifications: %+v %v", page, err)
		}
		page, err = b.List(context.Background(), otherTenant, 10, "")
		if err != nil || len(page.Items) != 0 {
			t.Fatalf("other tenant must not see notifications: %+v %v", page, err)
		}
		if err := b.MarkRead(context.Background(), bob, "n1"); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("foreign mark-read must be not-found: %v", err)
		}
		if err := b.MarkRead(context.Background(), otherTenant, "n1"); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("cross-tenant mark-read must be not-found: %v", err)
		}
		if n, _ := b.UnreadCount(context.Background(), alice); n != 1 {
			t.Fatalf("foreign attempts must not change alice's count, got %d", n)
		}
	})
}

func TestCursorIsBoundToReviewer(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		for i := 0; i < 3; i++ {
			_, _ = b.Deliver(context.Background(), note(fmt.Sprintf("n%d", i), "alice", c.Now().Add(time.Duration(i)*time.Second)))
		}
		page, err := b.List(context.Background(), alice, 1, "")
		if err != nil || page.NextCursor == "" {
			t.Fatalf("expected a cursor: %+v %v", page, err)
		}
		if _, err := b.List(context.Background(), bob, 1, page.NextCursor); !errors.Is(err, errs.ErrCursor) {
			t.Fatalf("cursor reuse by another reviewer must fail: %v", err)
		}
		if _, err := b.List(context.Background(), otherTenant, 1, page.NextCursor); !errors.Is(err, errs.ErrCursor) {
			t.Fatalf("cursor reuse by another tenant must fail: %v", err)
		}
	})
}

func TestDuplicateDeliveryDoesNotIncrementCounterTwice(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		n := note("dup", "alice", c.Now())
		created, err := b.Deliver(context.Background(), n)
		if err != nil || !created {
			t.Fatalf("first delivery: %v %v", created, err)
		}
		created, err = b.Deliver(context.Background(), n)
		if err != nil || created {
			t.Fatalf("duplicate delivery must be a no-op: %v %v", created, err)
		}
		if cnt, _ := b.UnreadCount(context.Background(), alice); cnt != 1 {
			t.Fatalf("counter must be 1, got %d", cnt)
		}
	})
}

func TestMarkReadIsSingleDecrementAndIdempotentNotFound(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		_, _ = b.Deliver(context.Background(), note("n1", "alice", c.Now()))
		_, _ = b.Deliver(context.Background(), note("n2", "alice", c.Now()))
		if err := b.MarkRead(context.Background(), alice, "n1"); err != nil {
			t.Fatal(err)
		}
		if err := b.MarkRead(context.Background(), alice, "n1"); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("repeat mark-read must not decrement twice: %v", err)
		}
		if cnt, _ := b.UnreadCount(context.Background(), alice); cnt != 1 {
			t.Fatalf("counter must reflect one read, got %d", cnt)
		}
		if err := b.MarkRead(context.Background(), alice, "missing"); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("missing must be not-found: %v", err)
		}
	})
}

func TestConcurrentMarkReadDecrementsOnce(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		_, _ = b.Deliver(context.Background(), note("race", "alice", c.Now()))
		var wg sync.WaitGroup
		var mu sync.Mutex
		wins := 0
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := b.MarkRead(context.Background(), alice, "race"); err == nil {
					mu.Lock()
					wins++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if wins != 1 {
			t.Fatalf("exactly one mark-read may win, got %d", wins)
		}
		if cnt, _ := b.UnreadCount(context.Background(), alice); cnt != 0 {
			t.Fatalf("counter must be zero, got %d", cnt)
		}
	})
}

func TestUnreadCountZeroWhenNoCounterAndDeliveriesCount(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		if cnt, err := b.UnreadCount(context.Background(), alice); err != nil || cnt != 0 {
			t.Fatalf("empty inbox count: %d %v", cnt, err)
		}
		for i := 0; i < 3; i++ {
			_, _ = b.Deliver(context.Background(), note(fmt.Sprintf("u%d", i), "alice", c.Now()))
		}
		if cnt, _ := b.UnreadCount(context.Background(), alice); cnt != 3 {
			t.Fatalf("want 3, got %d", cnt)
		}
	})
}

func TestPageLimitBounds(t *testing.T) {
	c := newClock()
	forEach(t, c, func(t *testing.T, b backend) {
		if _, err := b.List(context.Background(), alice, MaxPageSize+1, ""); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("oversized page must be rejected: %v", err)
		}
		if _, err := b.List(context.Background(), alice, -1, ""); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("negative page must be rejected: %v", err)
		}
	})
}

// --- cursor tests ---

func TestCursorRoundTripAndExpiry(t *testing.T) {
	c := newClock()
	codec, _ := NewCursorCodec(testKey, c.Now)
	tok, err := codec.Encode("tenant-a", "alice", map[string]string{"k": "v"})
	if err != nil {
		t.Fatal(err)
	}
	c.Advance(CursorTTL - time.Second)
	if _, err := codec.Decode(tok, "tenant-a", "alice"); err != nil {
		t.Fatalf("token must be accepted before expiry: %v", err)
	}
	c.Advance(2 * time.Second)
	if _, err := codec.Decode(tok, "tenant-a", "alice"); !errors.Is(err, errs.ErrCursor) {
		t.Fatalf("expired token must be rejected: %v", err)
	}
}

func TestCursorTamperingRejected(t *testing.T) {
	c := newClock()
	codec, _ := NewCursorCodec(testKey, c.Now)
	tok, _ := codec.Encode("tenant-a", "alice", map[string]string{"k": "v"})
	parts := strings.Split(tok, ".")
	payload, _ := base64.RawURLEncoding.DecodeString(parts[0])
	edited := bytes.Replace(payload, []byte(`"v"`), []byte(`"w"`), 1)
	forged := base64.RawURLEncoding.EncodeToString(edited) + "." + parts[1]
	cases := map[string]string{
		"payload edited": forged,
		"mac edited":     parts[0] + "." + strings.Repeat("A", len(parts[1])),
		"no separator":   strings.Replace(tok, ".", "", 1),
		"extra part":     tok + ".AAAA",
		"not base64":     "!!!." + parts[1],
		"empty":          "",
		"oversized":      strings.Repeat("a", MaxCursorBytes+1),
	}
	for name, v := range cases {
		if _, err := codec.Decode(v, "tenant-a", "alice"); !errors.Is(err, errs.ErrCursor) {
			t.Errorf("%s: want ErrCursor, got %v", name, err)
		}
	}
	other, _ := NewCursorCodec(bytes.Repeat([]byte{1}, 32), c.Now)
	if _, err := other.Decode(tok, "tenant-a", "alice"); !errors.Is(err, errs.ErrCursor) {
		t.Errorf("token from another key must be rejected: %v", err)
	}
}

// seal signs an arbitrary payload with the codec key, as an attacker with the
// key would. It proves the decoder's strict parsing, not just the MAC.
func seal(c *CursorCodec, payload string) string { return c.seal([]byte(payload)) }

func TestTrailingJSONRejectedAfterSignatureVerifies(t *testing.T) {
	c := newClock()
	codec, _ := NewCursorCodec(testKey, c.Now)
	exp := c.Now().Add(time.Minute).Unix()
	valid := fmt.Sprintf(`{"v":1,"tenant":"tenant-a","subject":"alice","exp":%d,"key":{"k":"v"}}`, exp)
	if _, err := codec.Decode(seal(codec, valid), "tenant-a", "alice"); err != nil {
		t.Fatalf("control token must verify: %v", err)
	}
	for name, payload := range map[string]string{
		"second object": valid + `{"v":1}`,
		"trailing text": valid + ` trailing`,
		"unknown field": fmt.Sprintf(`{"v":1,"tenant":"tenant-a","subject":"alice","exp":%d,"key":{"k":"v"},"extra":1}`, exp),
		"array":         `[` + valid + `]`,
		"null":          `null`,
	} {
		if _, err := codec.Decode(seal(codec, payload), "tenant-a", "alice"); !errors.Is(err, errs.ErrCursor) {
			t.Errorf("%s: must be rejected, got %v", name, err)
		}
	}
}

func TestNewCursorCodecRequiresLongKey(t *testing.T) {
	if _, err := NewCursorCodec(make([]byte, 16), nil); err == nil {
		t.Fatal("short key must be rejected")
	}
}

func TestEncodeFailsClosedOnOversizedKey(t *testing.T) {
	codec, _ := NewCursorCodec(testKey, nil)
	big := map[string]string{"k": strings.Repeat("x", MaxCursorKeyBytes+10)}
	if _, err := codec.Encode("t", "s", big); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("oversized key must fail closed as unavailable: %v", err)
	}
}

// --- DynamoDB-specific behaviour ---

func TestDynamoMalformedStoredRowIsDataIntegrity(t *testing.T) {
	c := newClock()
	f := newFake()
	codec, _ := NewCursorCodec(testKey, c.Now)
	dyn, _ := NewDynamoApprovalInbox(f, inboxTable, "", codec)
	_, _ = dyn.Deliver(context.Background(), note("bad", "alice", c.Now()))
	_, _ = f.UpdateItem(context.Background(), ddb.Update{Table: inboxTable,
		Key: ddb.Item{"tenant_id": ddb.S("tenant-a"), "notification_id": ddb.S("bad")},
		Set: ddb.Item{"created_at": ddb.S("yesterday")}})
	if _, err := dyn.List(context.Background(), alice, 10, ""); !errors.Is(err, errs.ErrDataIntegrity) {
		t.Fatalf("malformed timestamp must fail closed: %v", err)
	}
}

func TestDynamoNegativeCounterIsDataIntegrity(t *testing.T) {
	c := newClock()
	f := newFake()
	codec, _ := NewCursorCodec(testKey, c.Now)
	dyn, _ := NewDynamoApprovalInbox(f, inboxTable, "", codec)
	_, _ = dyn.Deliver(context.Background(), note("x", "alice", c.Now()))
	_, _ = f.UpdateItem(context.Background(), ddb.Update{Table: inboxTable,
		Key: ddb.Item{"tenant_id": ddb.S("tenant-a"), "notification_id": ddb.S(CounterID("alice"))},
		Set: ddb.Item{"unread_count": ddb.Int(-4)}})
	if _, err := dyn.UnreadCount(context.Background(), alice); !errors.Is(err, errs.ErrDataIntegrity) {
		t.Fatalf("negative counter must fail closed: %v", err)
	}
}

// ambiguousDeliver commits the transaction and then reports a transport error.
type ambiguousDeliver struct {
	*ddbtest.Fake
	once bool
}

func (a *ambiguousDeliver) TransactWriteItems(ctx context.Context, ops []ddb.WriteOp) error {
	if err := a.Fake.TransactWriteItems(ctx, ops); err != nil {
		return err
	}
	if !a.once {
		a.once = true
		return errs.ErrUnavailable
	}
	return nil
}

func TestDeliveryAfterAmbiguousCommitDoesNotDoubleCount(t *testing.T) {
	c := newClock()
	codec, _ := NewCursorCodec(testKey, c.Now)
	f := newFake()
	api := &ambiguousDeliver{Fake: f}
	dyn, _ := NewDynamoApprovalInbox(api, inboxTable, "", codec)
	n := note("amb", "alice", c.Now())
	if _, err := dyn.Deliver(context.Background(), n); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("ambiguous failure must surface: %v", err)
	}
	created, err := dyn.Deliver(context.Background(), n)
	if err != nil || created {
		t.Fatalf("retry must reconcile as duplicate: %v %v", created, err)
	}
	if cnt, _ := dyn.UnreadCount(context.Background(), alice); cnt != 1 {
		t.Fatalf("counter must be 1, got %d", cnt)
	}
}

// nonStringKeyQuery returns a continuation key that cannot be safely wrapped.
type nonStringKeyQuery struct{ *ddbtest.Fake }

func (q nonStringKeyQuery) Query(ctx context.Context, in ddb.QueryInput) (ddb.QueryOutput, error) {
	out, err := q.Fake.Query(ctx, in)
	if err != nil {
		return out, err
	}
	out.LastKey = ddb.Item{"tenant_id": ddb.S("tenant-a"), "created_at_notification_id": ddb.Int(7)}
	return out, nil
}

func TestUnwrappableContinuationKeyFailsClosed(t *testing.T) {
	c := newClock()
	codec, _ := NewCursorCodec(testKey, c.Now)
	f := newFake()
	_, _ = NewDynamoApprovalInbox(f, inboxTable, "", codec)
	dyn, _ := NewDynamoApprovalInbox(nonStringKeyQuery{f}, inboxTable, "", codec)
	_, _ = dyn.Deliver(context.Background(), note("k1", "alice", c.Now()))
	_, _ = dyn.Deliver(context.Background(), note("k2", "alice", c.Now()))
	if _, err := dyn.List(context.Background(), alice, 1, ""); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("non-string key must fail closed as unavailable: %v", err)
	}
}

func TestDynamoQueryFailureIsUnavailable(t *testing.T) {
	c := newClock()
	codec, _ := NewCursorCodec(testKey, c.Now)
	f := newFake()
	f.FailOn["Query"] = errs.ErrUnavailable
	dyn, _ := NewDynamoApprovalInbox(f, inboxTable, "", codec)
	if _, err := dyn.List(context.Background(), alice, 5, ""); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("query failure must be unavailable: %v", err)
	}
}

func TestPrincipalWithReservedSeparatorRejected(t *testing.T) {
	c := newClock()
	for name, b := range newBackends(t, c) {
		if _, err := b.List(context.Background(), authz.Principal{TenantID: "t#x", Subject: "s"}, 5, ""); !errors.Is(err, errs.ErrInvalid) {
			t.Errorf("%s: separator in tenant must be rejected: %v", name, err)
		}
	}
}
