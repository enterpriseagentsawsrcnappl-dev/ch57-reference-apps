package authz

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"eaip/errs"
)

func req(tenant, subject string) Request {
	return Request{
		Principal: Principal{TenantID: tenant, Subject: subject},
		Action:    "task:read",
		Resource:  Resource{Type: "task", ID: "tsk_1", TenantID: tenant},
	}
}

func opaServer(t *testing.T, status int, body string) (*httptest.Server, *OPAClient) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != DefaultPolicyPath {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := NewOPAClient(OPAConfig{BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func TestOPAAllow(t *testing.T) {
	_, c := opaServer(t, 200, `{"decision_id":"dec-1","result":{"allow":true,"policy_revision":"rev-7"}}`)
	d, err := c.Evaluate(context.Background(), req("tenant-a", "s1"))
	if err != nil || !d.Allow || d.DecisionID != "dec-1" || d.PolicyRevision != "rev-7" {
		t.Fatalf("unexpected decision %+v %v", d, err)
	}
}

func TestOPAExplicitDenyIsDeny(t *testing.T) {
	_, c := opaServer(t, 200, `{"decision_id":"dec-2","result":{"allow":false}}`)
	d, err := c.Evaluate(context.Background(), req("tenant-a", "s1"))
	if err != nil {
		t.Fatalf("explicit deny is an evaluation, got error %v", err)
	}
	if d.Allow || d.DecisionID != "dec-2" {
		t.Fatalf("expected deny with decision id, got %+v", d)
	}
}

func TestOPATransportFailureFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	c, err := NewOPAClient(OPAConfig{BaseURL: url})
	if err != nil {
		t.Fatal(err)
	}
	d, err := c.Evaluate(context.Background(), req("tenant-a", "s1"))
	if !errors.Is(err, errs.ErrPolicyUnavailable) || d.Allow {
		t.Fatalf("transport failure must fail closed, got %+v %v", d, err)
	}
}

func TestOPABadShapesFailClosed(t *testing.T) {
	cases := map[string]string{
		"malformed":        `{"decision_id":`,
		"trailing json":    `{"decision_id":"d","result":{"allow":true}} {"x":1}`,
		"trailing garbage": `{"decision_id":"d","result":{"allow":true}} x`,
		"missing id":       `{"result":{"allow":true}}`,
		"empty id":         `{"decision_id":"","result":{"allow":true}}`,
		"missing result":   `{"decision_id":"d"}`,
		"non-bool allow":   `{"decision_id":"d","result":{"allow":"yes"}}`,
		"missing allow":    `{"decision_id":"d","result":{}}`,
		"array":            `[]`,
	}
	for name, body := range cases {
		_, c := opaServer(t, 200, body)
		d, err := c.Evaluate(context.Background(), req("tenant-a", "s1"))
		if !errors.Is(err, errs.ErrPolicyUnavailable) || d.Allow {
			t.Errorf("%s: must fail closed, got %+v %v", name, d, err)
		}
	}
}

func TestOPANon200AndOversizedFailClosed(t *testing.T) {
	_, c := opaServer(t, 500, `{"decision_id":"d","result":{"allow":true}}`)
	if _, err := c.Evaluate(context.Background(), req("t", "s")); !errors.Is(err, errs.ErrPolicyUnavailable) {
		t.Fatalf("status 500 must fail closed: %v", err)
	}
	big := `{"decision_id":"d","result":{"allow":true},"pad":"` + strings.Repeat("x", 70<<10) + `"}`
	_, c2 := opaServer(t, 200, big)
	if _, err := c2.Evaluate(context.Background(), req("t", "s")); !errors.Is(err, errs.ErrPolicyUnavailable) {
		t.Fatalf("oversized response must fail closed: %v", err)
	}
}

func TestOPARedirectFailsClosed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"decision_id":"d","result":{"allow":true}}`)
	}))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+DefaultPolicyPath, http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	c, err := NewOPAClient(OPAConfig{BaseURL: redir.URL})
	if err != nil {
		t.Fatal(err)
	}
	if d, err := c.Evaluate(context.Background(), req("t", "s")); err == nil || d.Allow {
		t.Fatalf("redirect must not become an allow: %+v %v", d, err)
	}
}

func TestOPAInputIsMinimal(t *testing.T) {
	var seen map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&seen)
		_, _ = io.WriteString(w, `{"decision_id":"d","result":{"allow":true}}`)
	}))
	defer srv.Close()
	c, _ := NewOPAClient(OPAConfig{BaseURL: srv.URL})
	if _, err := c.Evaluate(context.Background(), req("tenant-a", "s1")); err != nil {
		t.Fatal(err)
	}
	in, ok := seen["input"].(map[string]any)
	if !ok || len(seen) != 1 || len(in) != 3 {
		t.Fatalf("policy input must contain only principal, action and resource: %v", seen)
	}
	for _, k := range []string{"principal", "action", "resource"} {
		if _, ok := in[k]; !ok {
			t.Fatalf("missing %s", k)
		}
	}
}

func TestNewOPAClientRejectsPlainHTTPOffLoopback(t *testing.T) {
	bad := []string{"http://opa.internal.example:8181", "ftp://x", "https://user:pw@opa.example", "not a url"}
	for _, u := range bad {
		if _, err := NewOPAClient(OPAConfig{BaseURL: u}); err == nil {
			t.Errorf("%q must be rejected", u)
		}
	}
	if _, err := NewOPAClient(OPAConfig{BaseURL: "http://127.0.0.1:8181"}); err != nil {
		t.Errorf("loopback http is allowed for local development: %v", err)
	}
	if _, err := NewOPAClient(OPAConfig{BaseURL: "https://opa.example.internal"}); err != nil {
		t.Errorf("https must be accepted: %v", err)
	}
}

type countingPolicy struct {
	calls atomic.Int64
	allow bool
	err   error
}

func (p *countingPolicy) Evaluate(context.Context, Request) (Decision, error) {
	p.calls.Add(1)
	if p.err != nil {
		return Decision{}, p.err
	}
	return Decision{Allow: p.allow, DecisionID: "d"}, nil
}

func TestCachingAuthorizerKeysOnFullInput(t *testing.T) {
	p := &countingPolicy{allow: true}
	c, err := NewCachingAuthorizer(p, FixedRevision("rev-1"), time.Minute, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := c.Evaluate(ctx, req("tenant-a", "s1")); err != nil {
			t.Fatal(err)
		}
	}
	if p.calls.Load() != 1 {
		t.Fatalf("identical request should hit cache, calls=%d", p.calls.Load())
	}
	if _, err := c.Evaluate(ctx, req("tenant-b", "s1")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Evaluate(ctx, req("tenant-a", "s2")); err != nil {
		t.Fatal(err)
	}
	other := req("tenant-a", "s1")
	other.Resource.ID = "tsk_2"
	if _, err := c.Evaluate(ctx, other); err != nil {
		t.Fatal(err)
	}
	if p.calls.Load() != 4 {
		t.Fatalf("different tenant, subject or resource must miss the cache, calls=%d", p.calls.Load())
	}
}

func TestCachingAuthorizerRevisionAndInvalidation(t *testing.T) {
	p := &countingPolicy{allow: true}
	rev := &mutableRevision{v: "rev-1"}
	c, _ := NewCachingAuthorizer(p, rev, time.Minute, 100, nil)
	ctx := context.Background()
	_, _ = c.Evaluate(ctx, req("t", "s"))
	rev.v = "rev-2"
	_, _ = c.Evaluate(ctx, req("t", "s"))
	if p.calls.Load() != 2 {
		t.Fatalf("policy revision must be part of the key, calls=%d", p.calls.Load())
	}
	c.Invalidate()
	_, _ = c.Evaluate(ctx, req("t", "s"))
	if p.calls.Load() != 3 || c.Len() != 1 {
		t.Fatalf("invalidate must clear entries, calls=%d len=%d", p.calls.Load(), c.Len())
	}
}

type mutableRevision struct{ v string }

func (m *mutableRevision) Revision(context.Context) (string, error) { return m.v, nil }

func TestCachingAuthorizerNeverCachesErrors(t *testing.T) {
	p := &countingPolicy{err: errs.ErrPolicyUnavailable}
	c, _ := NewCachingAuthorizer(p, FixedRevision("rev-1"), time.Minute, 100, nil)
	ctx := context.Background()
	if _, err := c.Evaluate(ctx, req("t", "s")); err == nil {
		t.Fatal("error must propagate")
	}
	p.err = nil
	p.allow = true
	d, err := c.Evaluate(ctx, req("t", "s"))
	if err != nil || !d.Allow {
		t.Fatalf("after recovery the decision must be fetched: %+v %v", d, err)
	}
	if p.calls.Load() != 2 {
		t.Fatalf("error must not be cached, calls=%d", p.calls.Load())
	}
}

func TestCachingAuthorizerTTLCapAndSizeCap(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	p := &countingPolicy{allow: true}
	c, _ := NewCachingAuthorizer(p, FixedRevision("rev-1"), 24*time.Hour, 2, clock)
	if c.ttl != MaxCacheTTL {
		t.Fatalf("ttl must be capped at %s, got %s", MaxCacheTTL, c.ttl)
	}
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		r := req("t", "s")
		r.Resource.ID = string(rune('a' + i))
		_, _ = c.Evaluate(ctx, r)
	}
	if c.Len() > 2 {
		t.Fatalf("cache must be capped, len=%d", c.Len())
	}
	now = now.Add(MaxCacheTTL + time.Second)
	before := p.calls.Load()
	_, _ = c.Evaluate(ctx, req("t", "s"))
	if p.calls.Load() != before+1 {
		t.Fatal("expired entries must not be served")
	}
}
