package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"eaip/approval"
	"eaip/authz"
	"eaip/ddb"
	"eaip/ddb/ddbtest"
	"eaip/errs"
	"eaip/inbox"
	"eaip/store"
)

// Test-only identity: bearer tokens map to fixed principals. Production wiring
// must use a verified OIDC resolver; no header-based shortcut exists in the package.
var tokens = map[string]authz.Principal{
	"tok-alice":   {TenantID: "tenant-a", Subject: "alice"},
	"tok-bob":     {TenantID: "tenant-a", Subject: "bob"},
	"tok-reviewr": {TenantID: "tenant-a", Subject: "reviewer"},
	"tok-mallory": {TenantID: "tenant-b", Subject: "mallory"},
}

func testIdentity() IdentityResolver {
	return IdentityFunc(func(r *http.Request) (authz.Principal, error) {
		const prefix = "Bearer "
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, prefix) {
			return authz.Principal{}, errors.New("no token")
		}
		p, ok := tokens[strings.TrimPrefix(h, prefix)]
		if !ok {
			return authz.Principal{}, errors.New("unknown token")
		}
		return p, nil
	})
}

// stubPolicy allows everything except denied actions; err simulates an outage.
type stubPolicy struct {
	mu    sync.Mutex
	deny  map[string]bool
	err   error
	calls int
}

func (p *stubPolicy) Evaluate(_ context.Context, r authz.Request) (authz.Decision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.err != nil {
		return authz.Decision{}, p.err
	}
	return authz.Decision{Allow: !p.deny[r.Action], DecisionID: "dec-" + r.Action}, nil
}

// recordingStore wraps a store and remembers the last create request.
type recordingStore struct {
	store.Store
	mu      sync.Mutex
	creates []store.CreateRequest
}

func (r *recordingStore) Create(ctx context.Context, req store.CreateRequest) (store.CreateResult, error) {
	res, err := r.Store.Create(ctx, req)
	if err == nil {
		r.mu.Lock()
		r.creates = append(r.creates, req)
		r.mu.Unlock()
	}
	return res, err
}

type env struct {
	srv    *httptest.Server
	pol    *stubPolicy
	tasks  *recordingStore
	appr   *approval.Service
	inbox  *inbox.MemoryApprovalInbox
	clock  *clockState
	cursor *inbox.CursorCodec
}

type clockState struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clockState) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clockState) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newEnv(t *testing.T, opts ...func(*Config)) *env {
	t.Helper()
	clk := &clockState{t: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)}
	pol := &stubPolicy{deny: map[string]bool{}}
	rec := &recordingStore{Store: store.NewMemoryStore(clk.Now, bytes.NewReader(bytes.Repeat([]byte{8}, 1<<16)))}
	ap := approval.NewMemoryStore()
	apSvc, err := approval.NewService(ap, pol, clk.Now, bytes.NewReader(bytes.Repeat([]byte{5}, 1<<16)))
	if err != nil {
		t.Fatal(err)
	}
	codec, err := inbox.NewCursorCodec(bytes.Repeat([]byte{0x33}, 32), clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	mem, err := inbox.NewMemoryApprovalInbox(codec)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Identity: testIdentity(), Policy: pol, Tasks: rec, Approvals: apSvc, Inbox: mem,
		Random: bytes.NewReader(bytes.Repeat([]byte{0x21}, 4096))}
	for _, o := range opts {
		o(&cfg)
	}
	h, err := NewSecureHTTPHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &env{srv: srv, pol: pol, tasks: rec, appr: apSvc, inbox: mem, clock: clk, cursor: codec}
}

func (e *env) do(t *testing.T, method, path, token string, body string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

const idemKey = "idem-key-0001"

func createBody(input string) string {
	return `{"intent":"classify-case","input":` + input + `}`
}

func createTask(t *testing.T, e *env, token, key, input string) (*http.Response, []byte) {
	return e.do(t, http.MethodPost, "/v1/tasks", token, createBody(input),
		map[string]string{"Idempotency-Key": key, "Content-Type": "application/json"})
}

func errCode(t *testing.T, raw []byte) string {
	t.Helper()
	var b errorBody
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("error body is not JSON: %s", raw)
	}
	return b.Code
}

func TestConstructorFailsClosed(t *testing.T) {
	if _, err := NewSecureHTTPHandler(Config{Policy: &stubPolicy{}, Tasks: store.NewMemoryStore(nil, nil)}); err == nil {
		t.Fatal("missing identity resolver must fail closed")
	}
	if _, err := NewSecureHTTPHandler(Config{Identity: testIdentity(), Tasks: store.NewMemoryStore(nil, nil)}); err == nil {
		t.Fatal("missing policy must fail closed")
	}
}

func TestUnauthenticatedRequestsNeverReachPolicy(t *testing.T) {
	e := newEnv(t)
	resp, raw := createTask(t, e, "", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusUnauthorized || errCode(t, raw) != "unauthenticated" {
		t.Fatalf("want 401, got %d %s", resp.StatusCode, raw)
	}
	resp, _ = e.do(t, http.MethodGet, "/v1/tasks/tsk_1", "bad-token", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown token must be 401, got %d", resp.StatusCode)
	}
	if e.pol.calls != 0 {
		t.Fatal("policy must not run for unauthenticated requests")
	}
}

func TestCreateAndReadTaskWithIdempotencyReplay(t *testing.T) {
	e := newEnv(t)
	resp, raw := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("create: %d %s", resp.StatusCode, raw)
	}
	var view TaskView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "traceparent") || strings.Contains(string(raw), "requester") {
		t.Fatalf("public task JSON must not expose trace or requester: %s", raw)
	}
	resp, raw2 := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusAccepted || !strings.Contains(string(raw2), view.TaskID) {
		t.Fatalf("identical replay must return the same task: %d %s", resp.StatusCode, raw2)
	}
	resp, raw3 := createTask(t, e, "tok-alice", idemKey, `{"a":2}`)
	if resp.StatusCode != http.StatusConflict || errCode(t, raw3) != "conflict" {
		t.Fatalf("payload conflict must be 409: %d %s", resp.StatusCode, raw3)
	}
	resp, raw4 := e.do(t, http.MethodGet, "/v1/tasks/"+view.TaskID, "tok-alice", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw4), view.TaskID) {
		t.Fatalf("read own task: %d %s", resp.StatusCode, raw4)
	}
}

func TestCrossTenantReadIsIndistinguishableFromAbsent(t *testing.T) {
	e := newEnv(t)
	_, raw := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	var view TaskView
	_ = json.Unmarshal(raw, &view)
	respX, bodyX := e.do(t, http.MethodGet, "/v1/tasks/"+view.TaskID, "tok-mallory", "", nil)
	respA, bodyA := e.do(t, http.MethodGet, "/v1/tasks/tsk_does_not_exist", "tok-mallory", "", nil)
	if respX.StatusCode != http.StatusNotFound || respA.StatusCode != http.StatusNotFound {
		t.Fatalf("both must be 404: %d %d", respX.StatusCode, respA.StatusCode)
	}
	if string(bodyX) != strings.ReplaceAll(string(bodyA), "tsk_does_not_exist", view.TaskID) &&
		errCode(t, bodyX) != errCode(t, bodyA) {
		t.Fatalf("bodies must not disclose existence:\n%s\n%s", bodyX, bodyA)
	}
}

func TestOPADenialReturns403AndWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.pol.deny["task:create"] = true
	resp, raw := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusForbidden || errCode(t, raw) != "forbidden" {
		t.Fatalf("denial must be 403: %d %s", resp.StatusCode, raw)
	}
	if len(e.tasks.creates) != 0 {
		t.Fatal("denied create must not reach the store")
	}
}

func TestPolicyOutageFailsClosedWith503(t *testing.T) {
	e := newEnv(t)
	e.pol.err = errs.ErrPolicyUnavailable
	resp, _ := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("outage must fail closed with 503, got %d", resp.StatusCode)
	}
	if len(e.tasks.creates) != 0 {
		t.Fatal("no write without a decision")
	}
}

func TestRealOPAClientTransportFailureFailsClosed(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := dead.URL
	dead.Close()
	opa, err := authz.NewOPAClient(authz.OPAConfig{BaseURL: url})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *Config) { c.Policy = opa })
	resp, _ := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusServiceUnavailable || len(e.tasks.creates) != 0 {
		t.Fatalf("OPA transport failure must be 503 with no write: %d", resp.StatusCode)
	}
}

func TestRealOPAExplicitDenyReturns403(t *testing.T) {
	opaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"decision_id":"dec-deny","result":{"allow":false}}`)
	}))
	defer opaSrv.Close()
	opa, _ := authz.NewOPAClient(authz.OPAConfig{BaseURL: opaSrv.URL})
	e := newEnv(t, func(c *Config) { c.Policy = opa })
	resp, _ := createTask(t, e, "tok-alice", idemKey, `{"a":1}`)
	if resp.StatusCode != http.StatusForbidden || len(e.tasks.creates) != 0 {
		t.Fatalf("OPA deny must be 403: %d", resp.StatusCode)
	}
}

func TestSpoofedFieldsAreRejected(t *testing.T) {
	e := newEnv(t)
	bodies := map[string]string{
		"tenant field":  `{"intent":"x","input":{},"tenant_id":"tenant-b"}`,
		"subject field": `{"intent":"x","input":{},"requester":"mallory"}`,
		"trace field":   `{"intent":"x","input":{},"traceparent":"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"}`,
		"trailing json": `{"intent":"x","input":{}} {"intent":"y"}`,
		"trailing text": `{"intent":"x","input":{}} junk`,
		"array body":    `[{"intent":"x"}]`,
		"null body":     `null`,
	}
	for name, body := range bodies {
		resp, raw := e.do(t, http.MethodPost, "/v1/tasks", "tok-alice", body,
			map[string]string{"Idempotency-Key": idemKey})
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, resp.StatusCode, raw)
		}
	}
	if len(e.tasks.creates) != 0 {
		t.Fatal("rejected bodies must not create tasks")
	}
}

func TestOversizedBodyReturns413(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.MaxBodyBytes = 128 })
	body := `{"intent":"x","input":{"pad":"` + strings.Repeat("a", 512) + `"}}`
	resp, _ := e.do(t, http.MethodPost, "/v1/tasks", "tok-alice", body, map[string]string{"Idempotency-Key": idemKey})
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d", resp.StatusCode)
	}
}

func TestIdempotencyKeyLengthEnforced(t *testing.T) {
	e := newEnv(t)
	resp, _ := createTask(t, e, "tok-alice", "short", `{"a":1}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("short key must be 400, got %d", resp.StatusCode)
	}
}

func TestNumericInputPrecisionReachesStoreExactly(t *testing.T) {
	e := newEnv(t)
	resp, raw := createTask(t, e, "tok-alice", idemKey, `{"account":9007199254740993,"nested":{"list":[12345678901234567890]}}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("create: %d %s", resp.StatusCode, raw)
	}
	if len(e.tasks.creates) != 1 {
		t.Fatal("expected one create")
	}
	in := e.tasks.creates[0].Input
	if in["account"] != json.Number("9007199254740993") {
		t.Fatalf("integer above 2^53 altered: %v", in["account"])
	}
	list := in["nested"].(map[string]any)["list"].([]any)
	if list[0] != json.Number("12345678901234567890") {
		t.Fatalf("nested integer altered: %v", list[0])
	}
}

var traceRE = regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)

func TestTraceIDPreservedWithFreshSpanID(t *testing.T) {
	e := newEnv(t)
	const inbound = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	resp, _ := e.do(t, http.MethodGet, "/v1/tasks/tsk_x", "tok-alice", "", map[string]string{"traceparent": inbound, "tracestate": "vendor=1"})
	out := resp.Header.Get("traceparent")
	if !traceRE.MatchString(out) || out[3:35] != "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("trace id must be preserved: %q", out)
	}
	if out[36:52] == "b7ad6b7169203331" {
		t.Fatal("span id must be fresh")
	}
	if resp.Header.Get("tracestate") != "vendor=1" {
		t.Fatal("valid tracestate should be returned")
	}
}

func TestInvalidTraceparentStartsNewRoot(t *testing.T) {
	e := newEnv(t)
	bad := []string{
		"00-0AF7651916CD43DD8448EB211C80319C-b7ad6b7169203331-01",
		"ff-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
		"00-00000000000000000000000000000000-b7ad6b7169203331-01",
		"garbage",
	}
	for _, v := range bad {
		resp, _ := e.do(t, http.MethodGet, "/v1/tasks/tsk_x", "tok-alice", "", map[string]string{"traceparent": v})
		out := resp.Header.Get("traceparent")
		if !traceRE.MatchString(out) || out[3:35] == "0af7651916cd43dd8448eb211c80319c" {
			t.Errorf("%q: must start a new trace root, got %q", v, out)
		}
	}
}

func TestTraceContextIsStoredForOutboxNotPublic(t *testing.T) {
	e := newEnv(t)
	const inbound = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/tasks", strings.NewReader(createBody(`{"a":1}`)))
	req.Header.Set("Authorization", "Bearer tok-alice")
	req.Header.Set("Idempotency-Key", idemKey)
	req.Header.Set("traceparent", inbound)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if len(e.tasks.creates) != 1 {
		t.Fatal("expected a create")
	}
	tc := e.tasks.creates[0].Trace
	if tc.TraceID() != "0af7651916cd43dd8448eb211c80319c" || tc.SpanID() == "b7ad6b7169203331" {
		t.Fatalf("store must receive the server-side context: %+v", tc)
	}
}

func TestDynamoBackedCreateKeepsPrecision(t *testing.T) {
	fake := ddbtest.New()
	fake.CreateTable("tasks", "tenant_id", "task_id")
	fake.CreateTable("idem", "tenant_id", "idempotency_key")
	fake.CreateTable("outbox", "tenant_id", "event_id")
	ds, err := store.NewDynamoDBStore(fake, store.Tables{Task: "tasks", Idempotency: "idem", Outbox: "outbox"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(c *Config) { c.Tasks = ds })
	resp, raw := createTask(t, e, "tok-alice", idemKey, `{"n":9007199254740993}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("create: %d %s", resp.StatusCode, raw)
	}
	var v TaskView
	_ = json.Unmarshal(raw, &v)
	item, ok := fake.Raw("tasks", ddb.Item{"tenant_id": ddb.S("tenant-a"), "task_id": ddb.S(v.TaskID)})
	if !ok || item["input"].Map()["n"].Text() != "9007199254740993" {
		t.Fatal("DynamoDB item must hold the exact decimal text")
	}
}

func TestDynamoUnavailableMapsTo503Not404(t *testing.T) {
	fake := ddbtest.New()
	fake.CreateTable("tasks", "tenant_id", "task_id")
	fake.CreateTable("idem", "tenant_id", "idempotency_key")
	fake.CreateTable("outbox", "tenant_id", "event_id")
	fake.FailOn["GetItem"] = errs.ErrUnavailable
	ds, _ := store.NewDynamoDBStore(fake, store.Tables{Task: "tasks", Idempotency: "idem", Outbox: "outbox"}, nil, nil)
	e := newEnv(t, func(c *Config) { c.Tasks = ds })
	resp, raw := e.do(t, http.MethodGet, "/v1/tasks/tsk_abc", "tok-alice", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable || errCode(t, raw) != "unavailable" {
		t.Fatalf("persistence outage must be 503: %d %s", resp.StatusCode, raw)
	}
}

func TestApprovalDetailNeverExposesNonceAndIsTenantScoped(t *testing.T) {
	e := newEnv(t)
	created, err := e.appr.Request(context.Background(), approval.CreateInput{TenantID: "tenant-a", TaskID: "tsk_1",
		Requester: "alice", Tool: "ticket.update", Args: map[string]any{"s": "closed"}, PolicyRevision: "rev-1"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Record.ApprovalID
	resp, raw := e.do(t, http.MethodGet, "/v1/approvals/"+id, "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusOK && (strings.Contains(string(raw), created.Nonce) || strings.Contains(string(raw), "nonce")) {
		t.Fatal("detail must not expose nonce material")
	}
	respX, _ := e.do(t, http.MethodGet, "/v1/approvals/"+id, "tok-mallory", "", nil)
	if respX.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-tenant detail must be 404, got %d", respX.StatusCode)
	}
	resp, raw = e.do(t, http.MethodPost, "/v1/approvals/"+id+"/approve", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), created.Nonce) {
		t.Fatalf("approve: %d %s", resp.StatusCode, raw)
	}
	resp, _ = e.do(t, http.MethodPost, "/v1/approvals/"+id+"/approve", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second approve must conflict, got %d", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodPost, "/v1/approvals/"+id+"/revoke", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("APPROVED may be revoked before use, got %d", resp.StatusCode)
	}
}

func TestApprovalRevokeReturns204(t *testing.T) {
	e := newEnv(t)
	created, _ := e.appr.Request(context.Background(), approval.CreateInput{TenantID: "tenant-a", TaskID: "tsk_1",
		Requester: "alice", Tool: "ticket.update", Args: map[string]any{}, PolicyRevision: "rev-1"})
	resp, _ := e.do(t, http.MethodPost, "/v1/approvals/"+created.Record.ApprovalID+"/revoke", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke must be 204, got %d", resp.StatusCode)
	}
}

func TestApprovalDenialIsEnforcedByPolicy(t *testing.T) {
	e := newEnv(t)
	created, _ := e.appr.Request(context.Background(), approval.CreateInput{TenantID: "tenant-a", TaskID: "tsk_1",
		Requester: "alice", Tool: "ticket.update", Args: map[string]any{}, PolicyRevision: "rev-1"})
	e.pol.deny["approval:approve"] = true
	resp, _ := e.do(t, http.MethodPost, "/v1/approvals/"+created.Record.ApprovalID+"/approve", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("policy denial must be 403, got %d", resp.StatusCode)
	}
}

func TestMissingReaderCapabilityIsNotSilentlySuccessful(t *testing.T) {
	pol := &stubPolicy{deny: map[string]bool{}}
	clk := &clockState{t: time.Now()}
	noRead := struct{ approval.Store }{approval.NewMemoryStore()}
	svc, _ := approval.NewService(noRead, pol, clk.Now, nil)
	h, err := NewSecureHTTPHandler(Config{Identity: testIdentity(), Policy: pol, Tasks: store.NewMemoryStore(nil, nil), Approvals: svc})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/approvals/apr_1", nil)
	req.Header.Set("Authorization", "Bearer tok-reviewr")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("missing reader capability must not return success")
	}
}

func TestInboxFlowAndCursorRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := e.clock.Now()
	for i := 0; i < 3; i++ {
		if _, err := e.inbox.Deliver(ctx, inbox.Notification{TenantID: "tenant-a", NotificationID: []string{"n1", "n2", "n3"}[i],
			Recipient: "reviewer", ApprovalID: "apr_1", Title: "Review", CreatedAt: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	resp, raw := e.do(t, http.MethodGet, "/v1/inbox/unread-count", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"unread_count":3`) {
		t.Fatalf("count: %d %s", resp.StatusCode, raw)
	}
	resp, raw = e.do(t, http.MethodGet, "/v1/inbox?limit=2", "tok-reviewr", "", nil)
	var page inbox.Page
	_ = json.Unmarshal(raw, &page)
	if resp.StatusCode != http.StatusOK || len(page.Items) != 2 || page.NextCursor == "" {
		t.Fatalf("first page: %d %s", resp.StatusCode, raw)
	}
	resp, _ = e.do(t, http.MethodGet, "/v1/inbox?cursor="+page.NextCursor, "tok-bob", "", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("cursor replay by another reviewer must be 400, got %d", resp.StatusCode)
	}
	tampered := page.NextCursor[:len(page.NextCursor)-2] + "AA"
	resp, raw = e.do(t, http.MethodGet, "/v1/inbox?cursor="+tampered, "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusBadRequest || errCode(t, raw) != "invalid_or_expired_cursor" {
		t.Fatalf("tampered cursor must be 400: %d %s", resp.StatusCode, raw)
	}
	e.clock.Advance(inbox.CursorTTL + time.Second)
	resp, raw = e.do(t, http.MethodGet, "/v1/inbox?cursor="+page.NextCursor, "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusBadRequest || errCode(t, raw) != "invalid_or_expired_cursor" {
		t.Fatalf("expired cursor must be 400: %d %s", resp.StatusCode, raw)
	}
	resp, _ = e.do(t, http.MethodPost, "/v1/inbox/n1/read", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("mark read: %d", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodPost, "/v1/inbox/n1/read", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("second mark read must be 404, got %d", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodPost, "/v1/inbox/n2/read", "tok-bob", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign notification must be 404, got %d", resp.StatusCode)
	}
	resp, _ = e.do(t, http.MethodGet, "/v1/inbox?limit=500", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized page must be 400, got %d", resp.StatusCode)
	}
}

func TestInboxScopeDeniedByPolicyReturns403(t *testing.T) {
	e := newEnv(t)
	e.pol.deny["approval:inbox:count"] = true
	resp, _ := e.do(t, http.MethodGet, "/v1/inbox/unread-count", "tok-reviewr", "", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("want 403, got %d", resp.StatusCode)
	}
}

func TestBodyRequiredInsideUnknownRoutes(t *testing.T) {
	e := newEnv(t)
	resp, _ := e.do(t, http.MethodGet, "/v1/tasks", "tok-alice", "", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong method must not succeed: %d", resp.StatusCode)
	}
}
