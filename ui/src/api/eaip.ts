// Client for the reviewer approval and inbox routes of the EAIP API.
// Bearer tokens come from the injected provider window.__EAIP_AUTH__.getAccessToken().
// Tokens are never written to localStorage or sessionStorage.
import type { ApiErrorBody, ApprovalRecord, InboxPage, UnreadCount } from './types';

export interface EaipAuth {
  getAccessToken(): Promise<string>;
}

declare global {
  interface Window {
    __EAIP_AUTH__?: EaipAuth;
  }
}

/** Any non-2xx answer. `code` is the stable public code from the {code, message} envelope. */
export class EaipApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'EaipApiError';
    this.status = status;
    this.code = code;
  }
}

/** Raised when no bearer provider is injected, so the page can show a sign-in state. */
export class AuthUnavailableError extends Error {
  constructor() {
    super('Sign-in is not configured for this console');
    this.name = 'AuthUnavailableError';
  }
}

export const isForbidden = (err: unknown): boolean => err instanceof EaipApiError && err.status === 403;
export const isConflict = (err: unknown): boolean => err instanceof EaipApiError && err.status === 409;
export const isNotFound = (err: unknown): boolean => err instanceof EaipApiError && err.status === 404;
export const isInvalidCursor = (err: unknown): boolean =>
  err instanceof EaipApiError && err.status === 400 && err.code === 'invalid_or_expired_cursor';

async function authorization(): Promise<string> {
  const provider = typeof window !== 'undefined' ? window.__EAIP_AUTH__ : undefined;
  if (!provider) throw new AuthUnavailableError();
  return `Bearer ${await provider.getAccessToken()}`;
}

async function request<T>(method: 'GET' | 'POST', path: string, init: { query?: Record<string, string | number | undefined> } = {}): Promise<T> {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(init.query ?? {})) {
    if (value !== undefined) search.set(key, String(value));
  }
  const qs = search.toString();
  const headers: Record<string, string> = { Accept: 'application/json', Authorization: await authorization() };
  // fetch is read at call time so tests can stub it.
  const res = await fetch(qs ? `${path}?${qs}` : path, { method, headers });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let payload: unknown = null;
  if (text) {
    try {
      payload = JSON.parse(text) as unknown;
    } catch {
      payload = null;
    }
  }
  if (!res.ok) {
    const body = payload as Partial<ApiErrorBody> | null;
    const code = body && typeof body.code === 'string' ? body.code : 'http_error';
    const message = body && typeof body.message === 'string' ? body.message : `Request failed with HTTP ${res.status}`;
    throw new EaipApiError(res.status, code, message);
  }
  return payload as T;
}

const approvalPath = (approvalId: string) => `/v1/approvals/${encodeURIComponent(approvalId)}`;

/** GET /v1/approvals/{approvalId}. A record outside the caller's tenant is 404. */
export const getApproval = (approvalId: string) => request<ApprovalRecord>('GET', approvalPath(approvalId));

/** POST /v1/approvals/{approvalId}/approve. 409 means a competing decision or a state change won. */
export const approveApproval = (approvalId: string) =>
  request<ApprovalRecord>('POST', `${approvalPath(approvalId)}/approve`);

/** POST /v1/approvals/{approvalId}/revoke. Returns 204 with no body. */
export const revokeApproval = (approvalId: string) => request<void>('POST', `${approvalPath(approvalId)}/revoke`);

/** GET /v1/inbox. Pass the previous page's next_cursor to continue. */
export const listInbox = (options: { limit?: number; cursor?: string } = {}) =>
  request<InboxPage>('GET', '/v1/inbox', { query: { limit: options.limit, cursor: options.cursor } });

/** GET /v1/inbox/unread-count. The materialized total, separate from the paginated list. */
export const getUnreadCount = () => request<UnreadCount>('GET', '/v1/inbox/unread-count');
