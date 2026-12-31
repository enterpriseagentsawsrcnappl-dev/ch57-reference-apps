import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiGet, apiPost, ApiError } from './client';

afterEach(() => vi.unstubAllGlobals());

function stubFetch(status: number, body: string) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(body, { status, headers: { 'content-type': 'application/json' } })));
}

describe('API client', () => {
  it('returns parsed JSON on success', async () => {
    stubFetch(200, '{"status":"ok"}');
    await expect(apiGet<{ status: string }>('/health/live')).resolves.toEqual({ status: 'ok' });
  });

  it('returns null for an empty body', async () => {
    stubFetch(200, '');
    await expect(apiGet('/x')).resolves.toBeNull();
  });

  it('sends a JSON body with POST', async () => {
    const spy = vi.fn(async (_url: string, _init?: RequestInit) => new Response('{}', { status: 200 }));
    vi.stubGlobal('fetch', spy);
    await apiPost('/v1/research/questions', { question: 'q' });
    const init = spy.mock.calls[0][1] as RequestInit;
    expect(init.method).toBe('POST');
    expect(init.body).toBe('{"question":"q"}');
    expect((init.headers as Record<string, string>)['content-type']).toBe('application/json');
  });

  it('raises ApiError with the code and message from the envelope', async () => {
    stubFetch(403, '{"code":"self_approval_denied","message":"the requester cannot approve their own request"}');
    const err = await apiPost('/v1/workflow/approvals/APR-1/decision', { decision: 'approve' }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe('self_approval_denied');
    expect((err as ApiError).status).toBe(403);
  });

  it('falls back to an http_error code for a FastAPI validation body', async () => {
    stubFetch(422, '{"detail":[{"msg":"field required"}]}');
    const err = (await apiGet('/v1/apps/x').catch((e: unknown) => e)) as ApiError;
    expect(err.code).toBe('http_error');
    expect(err.message).toContain('422');
  });
});
