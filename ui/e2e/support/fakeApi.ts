// In-memory stand-in for the reviewer API. Every /v1 call made by the page is answered here,
// so the browser suite needs no backend. All identifiers and tokens are fake test values.
import type { Page, Request, Route } from '@playwright/test';
import type { ApprovalRecord, InboxItem, InboxPage } from '../../src/api/types';

export const TEST_TOKEN = 'test-token-not-a-credential';

export interface ApiCall {
  method: string;
  path: string;
  authorization: string;
}

interface Reply {
  status: number;
  body?: unknown;
}

export function approvalFixture(overrides: Partial<ApprovalRecord> = {}): ApprovalRecord {
  return {
    tenant_id: 'tenant-test-a',
    approval_id: 'apr-test-001',
    task_id: 'task-test-001',
    requester: 'requester-test',
    tool: 'billing.refund',
    arg_digest: 'f'.repeat(64),
    policy_revision: 'policy-rev-test-1',
    state: 'PENDING',
    expires_at: '2099-01-01T00:00:00Z',
    created_at: '2098-12-31T00:00:00Z',
    updated_at: '2098-12-31T00:00:00Z',
    ...overrides,
  };
}

export function inboxItem(n: number, read = false): InboxItem {
  return {
    notification_id: `ntf-test-${n}`,
    approval_id: `apr-test-00${n}`,
    title: `Approval requested for billing.refund (test ${n})`,
    created_at: '2098-12-31T00:00:00Z',
    read,
  };
}

export class FakeReviewerApi {
  /** The authoritative approval record the fake server holds. */
  approval: ApprovalRecord = approvalFixture();
  /** When set, GET /v1/approvals/{id} answers with this status (for example 403). */
  getStatus = 200;
  /** Answers POST .../approve. Default records the reviewer and returns the new record. */
  onApprove: (api: FakeReviewerApi) => Reply = (api) => {
    api.approval = { ...api.approval, state: 'APPROVED', reviewer: 'reviewer-test', updated_at: '2099-01-01T00:00:00Z' };
    return { status: 200, body: api.approval };
  };
  /** Answers POST .../revoke. Default moves the record to REVOKED and returns 204. */
  onRevoke: (api: FakeReviewerApi) => Reply = (api) => {
    api.approval = { ...api.approval, state: 'REVOKED', updated_at: '2099-01-01T00:00:00Z' };
    return { status: 204 };
  };
  /** Inbox pages keyed by the cursor they are requested with ('' for the first page). */
  pages: Record<string, InboxPage> = {};
  /** Server-side materialized unread total, deliberately independent of the pages. */
  unread = 0;
  calls: ApiCall[] = [];

  async install(page: Page): Promise<void> {
    await page.addInitScript((token: string) => {
      // The console reads its bearer token only through this injected provider.
      (globalThis as unknown as Record<string, unknown>).__EAIP_AUTH__ = {
        getAccessToken: async () => token,
      };
    }, TEST_TOKEN);
    await page.route('**/health/ready', (route) =>
      route.fulfill({ json: { status: 'ok', model: 'offline', store: 'memory' } }),
    );
    // Every /v1 call is answered here; unknown calls get a 404 and are recorded in `calls`.
    await page.route('**/v1/**', (route, request) => this.handle(route, request));
  }

  private async handle(route: Route, request: Request): Promise<void> {
    const url = new URL(request.url());
    const method = request.method();
    const path = url.pathname;
    this.calls.push({ method, path, authorization: request.headers().authorization ?? '' });

    const approval = /^\/v1\/approvals\/([^/]+)(\/(approve|revoke))?$/.exec(path);
    if (approval) {
      const action = approval[3];
      if (!action && method === 'GET') {
        if (this.getStatus === 403) {
          return route.fulfill({ status: 403, json: { code: 'forbidden', message: 'forbidden' } });
        }
        return route.fulfill({ json: this.approval });
      }
      if (action === 'approve' && method === 'POST') return this.reply(route, this.onApprove(this));
      if (action === 'revoke' && method === 'POST') return this.reply(route, this.onRevoke(this));
    }

    if (path === '/v1/inbox/unread-count' && method === 'GET') {
      return route.fulfill({ json: { unread_count: this.unread } });
    }
    if (path === '/v1/inbox' && method === 'GET') {
      const cursor = url.searchParams.get('cursor') ?? '';
      const page = this.pages[cursor];
      if (!page) {
        return route.fulfill({ status: 400, json: { code: 'invalid_or_expired_cursor', message: 'cursor is invalid or expired; restart listing' } });
      }
      return route.fulfill({ json: page });
    }
    return route.fulfill({ status: 404, json: { code: 'unmocked', message: 'no fake route for this call' } });
  }

  private reply(route: Route, reply: Reply): Promise<void> {
    if (reply.status === 204) return route.fulfill({ status: 204 });
    return route.fulfill({ status: reply.status, json: reply.body });
  }
}
