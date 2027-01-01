// Package authz is the task and tool authorization boundary. Authentication
// (who presented the credential) is separate; a policy decision asks whether
// this principal may perform this action on this resource.
//
// Failure semantics: an error from AuthorizationPolicy means the decision is
// unknown and callers must refuse the operation (errs.ErrPolicyUnavailable).
// An explicit deny is a successful evaluation with Allow=false.
package authz

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"eaip/errs"
)

// Principal is the verified caller. It is derived from identity, never from request bodies.
type Principal struct {
	TenantID string `json:"tenant_id"`
	Subject  string `json:"subject"`
}

// Resource is the object the action targets.
type Resource struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
}

// Request is the typed, minimal policy input. Raw bearer tokens and
// unbounded user content never reach the policy engine.
type Request struct {
	Principal Principal `json:"principal"`
	Action    string    `json:"action"`
	Resource  Resource  `json:"resource"`
}

// Decision is the outcome of one evaluation.
type Decision struct {
	Allow          bool
	DecisionID     string
	PolicyRevision string
}

// AuthorizationPolicy evaluates a request. A non-nil error means the decision
// is unknown and must be treated as a refusal.
type AuthorizationPolicy interface {
	Evaluate(ctx context.Context, req Request) (Decision, error)
}

// RevisionSource reports the active policy revision. It is part of cache keys.
type RevisionSource interface {
	Revision(ctx context.Context) (string, error)
}

// FixedRevision is a RevisionSource with a constant value, for tests and single-bundle deployments.
type FixedRevision string

// Revision implements RevisionSource.
func (f FixedRevision) Revision(context.Context) (string, error) { return string(f), nil }

const (
	maxResponseBytes = 64 << 10
	maxDecisionIDLen = 128
	defaultTimeout   = 2 * time.Second
	// DefaultPolicyPath is the OPA Data API path for the EAIP authorization decision.
	DefaultPolicyPath = "/v1/data/eaip/authz/allow"
)

// OPAConfig configures the OPA Data API client.
type OPAConfig struct {
	// BaseURL is the OPA origin. Plain HTTP is accepted only for loopback hosts.
	BaseURL string
	// PolicyPath defaults to DefaultPolicyPath.
	PolicyPath string
	// Timeout bounds each request. Defaults to two seconds.
	Timeout time.Duration
	// HTTPClient is optional. Its redirect policy is always overridden.
	HTTPClient *http.Client
}

// OPAClient is a fail-closed OPA Data API client.
type OPAClient struct {
	endpoint string
	client   *http.Client
}

// NewOPAClient validates the endpoint and returns the client.
func NewOPAClient(cfg OPAConfig) (*OPAClient, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, errors.New("authz: OPA base URL must be an absolute URL without credentials")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return nil, errors.New("authz: OPA endpoint must use HTTPS outside loopback")
		}
	default:
		return nil, errors.New("authz: OPA endpoint scheme must be https")
	}
	path := cfg.PolicyPath
	if path == "" {
		path = DefaultPolicyPath
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{}
	}
	cp := *hc
	cp.Timeout = timeout
	// Redirects are refused: a redirected policy call is an unexpected endpoint.
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &OPAClient{endpoint: strings.TrimRight(cfg.BaseURL, "/") + path, client: &cp}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Evaluate implements AuthorizationPolicy. Transport failures, non-200
// responses, oversized or malformed bodies, trailing JSON, a missing
// decision ID or a non-boolean allow all return errs.ErrPolicyUnavailable.
// An explicit allow=false with a decision ID returns Allow=false and no error.
func (c *OPAClient) Evaluate(ctx context.Context, req Request) (Decision, error) {
	body, err := json.Marshal(map[string]any{"input": req})
	if err != nil {
		return Decision{}, fmt.Errorf("%w: encode input", errs.ErrPolicyUnavailable)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return Decision{}, fmt.Errorf("%w: build request", errs.ErrPolicyUnavailable)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Decision{}, ctxErr
		}
		return Decision{}, fmt.Errorf("%w: transport", errs.ErrPolicyUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Decision{}, fmt.Errorf("%w: status %d", errs.ErrPolicyUnavailable, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Decision{}, fmt.Errorf("%w: read body", errs.ErrPolicyUnavailable)
	}
	if len(raw) > maxResponseBytes {
		return Decision{}, fmt.Errorf("%w: response too large", errs.ErrPolicyUnavailable)
	}
	return parseDecision(raw)
}

type opaResponse struct {
	DecisionID string `json:"decision_id"`
	Result     *struct {
		Allow          *bool  `json:"allow"`
		PolicyRevision string `json:"policy_revision"`
	} `json:"result"`
}

// parseDecision decodes exactly one JSON object and validates its shape.
func parseDecision(raw []byte) (Decision, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out opaResponse
	if err := dec.Decode(&out); err != nil {
		return Decision{}, fmt.Errorf("%w: malformed JSON", errs.ErrPolicyUnavailable)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Decision{}, fmt.Errorf("%w: trailing data", errs.ErrPolicyUnavailable)
	}
	if out.DecisionID == "" || len(out.DecisionID) > maxDecisionIDLen {
		return Decision{}, fmt.Errorf("%w: missing decision id", errs.ErrPolicyUnavailable)
	}
	if out.Result == nil || out.Result.Allow == nil {
		return Decision{}, fmt.Errorf("%w: missing allow decision", errs.ErrPolicyUnavailable)
	}
	return Decision{Allow: *out.Result.Allow, DecisionID: out.DecisionID, PolicyRevision: out.Result.PolicyRevision}, nil
}

// MaxCacheTTL caps how long an allow or deny decision may be reused.
const MaxCacheTTL = 5 * time.Minute

// DefaultCacheEntries bounds the cache size.
const DefaultCacheEntries = 4096

// CachingAuthorizer memoizes decisions for a short time. The key covers the
// full principal, action, resource and policy revision, so no decision is
// reused across tenants, subjects or revisions. Errors are never cached.
// This is an optimization, not a security boundary: privileged actions must
// still be re-evaluated synchronously before side effects.
type CachingAuthorizer struct {
	next     AuthorizationPolicy
	revision RevisionSource
	ttl      time.Duration
	max      int
	now      func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	decision Decision
	expires  time.Time
}

// NewCachingAuthorizer wraps next. ttl is capped at MaxCacheTTL. maxEntries <= 0 uses the default. now may be nil.
func NewCachingAuthorizer(next AuthorizationPolicy, revision RevisionSource, ttl time.Duration, maxEntries int, now func() time.Time) (*CachingAuthorizer, error) {
	if next == nil || revision == nil {
		return nil, errors.New("authz: policy and revision source are required")
	}
	if ttl <= 0 || ttl > MaxCacheTTL {
		ttl = MaxCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = DefaultCacheEntries
	}
	if now == nil {
		now = time.Now
	}
	return &CachingAuthorizer{next: next, revision: revision, ttl: ttl, max: maxEntries, now: now,
		entries: map[string]cacheEntry{}}, nil
}

// Evaluate implements AuthorizationPolicy.
func (c *CachingAuthorizer) Evaluate(ctx context.Context, req Request) (Decision, error) {
	rev, err := c.revision.Revision(ctx)
	if err != nil || rev == "" {
		return Decision{}, fmt.Errorf("%w: policy revision unknown", errs.ErrPolicyUnavailable)
	}
	key, err := cacheKey(rev, req)
	if err != nil {
		return Decision{}, err
	}
	now := c.now()
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && now.Before(e.expires) {
		c.mu.Unlock()
		return e.decision, nil
	}
	c.mu.Unlock()

	decision, err := c.next.Evaluate(ctx, req)
	if err != nil {
		return Decision{}, err
	}
	if decision.PolicyRevision == "" {
		decision.PolicyRevision = rev
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.max {
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
	}
	if len(c.entries) < c.max {
		c.entries[key] = cacheEntry{decision: decision, expires: now.Add(c.ttl)}
	}
	return decision, nil
}

// Invalidate drops every cached decision, for example after a policy rollout or deprovisioning.
func (c *CachingAuthorizer) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[string]cacheEntry{}
}

// Len reports the number of cached entries.
func (c *CachingAuthorizer) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func cacheKey(revision string, req Request) (string, error) {
	raw, err := json.Marshal(struct {
		Revision string `json:"revision"`
		Request  Request
	}{revision, req})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

var _ AuthorizationPolicy = (*OPAClient)(nil)
var _ AuthorizationPolicy = (*CachingAuthorizer)(nil)
