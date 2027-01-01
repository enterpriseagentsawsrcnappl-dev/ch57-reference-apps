import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  AuthUnavailableError,
  EaipApiError,
  approveApproval,
  getApproval,
  getUnreadCount,
  isConflict,
  isForbidden,
  isInvalidCursor,
  isNotFound,
  listInbox,
  revokeApproval,
} from './eaip';

// Fake token for the test only. Nothing here is a credential.
const FAKE_TOKEN = 'test-token-not-a-credential';

function stubFetch(status: number, body: unknown = null) {
  const text = body === null ? null : JSON.stringify(body);
  const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => new Response(text, { status }));
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function provideAuth() {
  (window as unknown as { __EAIP_AUTH__?: { getAccessToken(): Promise<string> } }).__EAIP_AUTH__ = {
    getAccessToken: async () => FAKE_TOKEN,
  };
}

afterEach(() => {
  delete (window as unknown as { __EAIP_AUTH__?: unknown }).__EAIP_AUTH__;
});

describe('eaip client', () => {
  it('sends the bearer token from the injected provider and never touches storage', async () => {
    provideAuth();
    const setItem = vi.spyOn(Storage.prototype, 'setItem');
    const fetchMock = stubFetch(200, { unread_count: 3 });
    await getUnreadCount();
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/v1/inbox/unread-count');
    expect((init?.headers as Record<string, string>).Authorization).toBe(`Bearer ${FAKE_TOKEN}`);
    expect(setItem).not.toHaveBeenCalled();
  });

  it('fails clearly when no auth provider is injected', async () => {
    const fetchMock = stubFetch(200, {});
    await expect(getApproval('apr-1')).rejects.toBeInstanceOf(AuthUnavailableError);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('reads one approval with an encoded identifier', async () => {
    provideAuth();
    const fetchMock = stubFetch(200, { approval_id: 'apr-1', state: 'PENDING' });
    const record = await getApproval('apr-1');
    expect(record.state).toBe('PENDING');
    expect(fetchMock.mock.calls[0][0]).toBe('/v1/approvals/apr-1');
  });

  it('posts approve and revoke to their own routes; revoke accepts 204', async () => {
    provideAuth();
    const approveFetch = stubFetch(200, { approval_id: 'apr-1', state: 'APPROVED' });
    expect((await approveApproval('apr-1')).state).toBe('APPROVED');
    expect(approveFetch.mock.calls[0][0]).toBe('/v1/approvals/apr-1/approve');
    expect(approveFetch.mock.calls[0][1]?.method).toBe('POST');

    const revokeFetch = stubFetch(204);
    await expect(revokeApproval('apr-1')).resolves.toBeUndefined();
    expect(revokeFetch.mock.calls[0][0]).toBe('/v1/approvals/apr-1/revoke');
  });

  it('passes limit and cursor as query parameters and omits absent ones', async () => {
    provideAuth();
    const fetchMock = stubFetch(200, { items: [] });
    await listInbox({ limit: 20, cursor: 'abc' });
    expect(fetchMock.mock.calls[0][0]).toBe('/v1/inbox?limit=20&cursor=abc');
    await listInbox();
    expect(fetchMock.mock.calls[1][0]).toBe('/v1/inbox');
  });

  it('maps error envelopes to EaipApiError with status, code and predicates', async () => {
    provideAuth();
    stubFetch(409, { code: 'conflict', message: 'conflict' });
    const err = await approveApproval('apr-1').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(EaipApiError);
    expect(isConflict(err)).toBe(true);

    stubFetch(403, { code: 'forbidden', message: 'forbidden' });
    expect(isForbidden(await getUnreadCount().catch((e: unknown) => e))).toBe(true);

    stubFetch(404, { code: 'not_found', message: 'not found' });
    expect(isNotFound(await getApproval('apr-1').catch((e: unknown) => e))).toBe(true);

    stubFetch(400, { code: 'invalid_or_expired_cursor', message: 'cursor is invalid or expired; restart listing' });
    expect(isInvalidCursor(await listInbox({ cursor: 'x' }).catch((e: unknown) => e))).toBe(true);
  });

  it('falls back to a generic code when the error body is not an envelope', async () => {
    provideAuth();
    stubFetch(503, { detail: 'upstream' });
    const err = (await getUnreadCount().catch((e: unknown) => e)) as EaipApiError;
    expect(err.status).toBe(503);
    expect(err.code).toBe('http_error');
    expect(isForbidden(err)).toBe(false);
  });
});
