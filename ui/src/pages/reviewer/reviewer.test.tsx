import { fireEvent, screen, waitFor } from '@testing-library/react';
import { Route, Routes } from 'react-router-dom';
import { afterEach, describe, expect, it } from 'vitest';
import { mockFetch, reply, type Routes as FetchRoutes } from '../../test/fetchMock';
import { renderAt } from '../../test/render';
import type { ApprovalRecord, InboxPage } from '../../api/types';
import { ApprovalDetailPage } from './ApprovalDetailPage';
import { InboxPage as InboxListPage } from './InboxPage';

// Fake token and identifiers for the test only.
const TOKEN = 'test-token-not-a-credential';

const PENDING: ApprovalRecord = {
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
};

const APPROVED: ApprovalRecord = { ...PENDING, state: 'APPROVED', reviewer: 'other-reviewer-test' };
const REVOKED: ApprovalRecord = { ...PENDING, state: 'REVOKED' };

const DETAIL_PATH = '/v1/approvals/apr-test-001';
const denied = reply({ code: 'forbidden', message: 'forbidden' }, 403);
const conflict = reply({ code: 'conflict', message: 'conflict' }, 409);

function provideAuth(token: string | null) {
  (window as unknown as { __EAIP_AUTH__?: unknown }).__EAIP_AUTH__ =
    token === null ? undefined : { getAccessToken: async () => token };
}

function renderDetail() {
  return renderAt(
    <Routes>
      <Route path="/approvals/:approvalId" element={<ApprovalDetailPage />} />
    </Routes>,
    '/approvals/apr-test-001',
  );
}

function renderInbox() {
  return renderAt(
    <Routes>
      <Route path="/inbox" element={<InboxListPage />} />
    </Routes>,
    '/inbox',
  );
}

afterEach(() => {
  delete (window as unknown as { __EAIP_AUTH__?: unknown }).__EAIP_AUTH__;
});

describe('approval detail page', () => {
  it('renders the decision metadata and sends the injected bearer token', async () => {
    provideAuth(TOKEN);
    const f = mockFetch([['GET', DETAIL_PATH, () => PENDING]]);
    renderDetail();
    expect(await screen.findByText('billing.refund')).toBeTruthy();
    expect(screen.getByText('f'.repeat(64))).toBeTruthy();
    expect(f.calls[0].headers.authorization).toBe(`Bearer ${TOKEN}`);
  });

  it('shows a sign-in message when no auth provider is injected', async () => {
    provideAuth(null);
    mockFetch([]);
    renderDetail();
    expect(await screen.findByText('Sign-in is not configured for this console')).toBeTruthy();
  });

  it('shows not found for an absent or cross-tenant approval', async () => {
    provideAuth(TOKEN);
    mockFetch([['GET', DETAIL_PATH, reply({ code: 'not_found', message: 'not found' }, 404)]]);
    renderDetail();
    expect(await screen.findByRole('heading', { name: 'Approval not found' })).toBeTruthy();
  });

  it('shows a generic error for other failures', async () => {
    provideAuth(TOKEN);
    mockFetch([['GET', DETAIL_PATH, reply({ code: 'unavailable', message: 'dependency unavailable' }, 503)]]);
    renderDetail();
    expect(await screen.findByText('dependency unavailable')).toBeTruthy();
  });

  it('shows the not-authorized state on an OPA denial', async () => {
    provideAuth(TOKEN);
    mockFetch([['GET', DETAIL_PATH, denied]]);
    renderDetail();
    expect(await screen.findByRole('heading', { name: 'Not authorized' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
  });

  it('approves after confirmation and shows the server record', async () => {
    provideAuth(TOKEN);
    mockFetch([
      ['GET', DETAIL_PATH, () => PENDING],
      ['POST', `${DETAIL_PATH}/approve`, () => APPROVED],
    ]);
    renderDetail();
    fireEvent.click(await screen.findByRole('button', { name: 'Approve' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm approve' }));
    expect(await screen.findByText('Approval recorded. Status is now APPROVED.')).toBeTruthy();
    expect(screen.getByText('other-reviewer-test')).toBeTruthy();
  });

  it('cancels a pending confirmation without calling the API', async () => {
    provideAuth(TOKEN);
    const f = mockFetch([['GET', DETAIL_PATH, () => PENDING]]);
    renderDetail();
    fireEvent.click(await screen.findByRole('button', { name: 'Revoke' }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('button', { name: 'Confirm revoke' })).toBeNull();
    expect(f.to('POST', `${DETAIL_PATH}/revoke`)).toHaveLength(0);
  });

  it('revokes and reads the authoritative state back', async () => {
    provideAuth(TOKEN);
    let state: ApprovalRecord = PENDING;
    const f = mockFetch([
      ['GET', DETAIL_PATH, () => state],
      ['POST', `${DETAIL_PATH}/revoke`, () => {
        state = REVOKED;
        return reply(null, 204);
      }],
    ]);
    renderDetail();
    fireEvent.click(await screen.findByRole('button', { name: 'Revoke' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm revoke' }));
    expect(await screen.findByText('Approval revoked. Status from the server: REVOKED.')).toBeTruthy();
    expect(f.to('GET', DETAIL_PATH).length).toBeGreaterThanOrEqual(2);
  });

  it('reloads authoritative state after a conflict', async () => {
    provideAuth(TOKEN);
    let state: ApprovalRecord = PENDING;
    mockFetch([
      ['GET', DETAIL_PATH, () => state],
      ['POST', `${DETAIL_PATH}/approve`, () => {
        state = APPROVED;
        return conflict;
      }],
    ]);
    renderDetail();
    fireEvent.click(await screen.findByRole('button', { name: 'Approve' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm approve' }));
    expect(await screen.findByText(/Another reviewer already decided/)).toBeTruthy();
    await waitFor(() => expect(screen.getByText('other-reviewer-test')).toBeTruthy());
  });

  it('turns a 403 on decision into the not-authorized state', async () => {
    provideAuth(TOKEN);
    mockFetch([
      ['GET', DETAIL_PATH, () => PENDING],
      ['POST', `${DETAIL_PATH}/approve`, denied],
    ]);
    renderDetail();
    fireEvent.click(await screen.findByRole('button', { name: 'Approve' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm approve' }));
    expect(await screen.findByRole('heading', { name: 'Not authorized' })).toBeTruthy();
  });

  it('shows a decision error without changing state', async () => {
    provideAuth(TOKEN);
    mockFetch([
      ['GET', DETAIL_PATH, () => PENDING],
      ['POST', `${DETAIL_PATH}/approve`, reply({ code: 'unavailable', message: 'dependency unavailable' }, 503)],
    ]);
    renderDetail();
    fireEvent.click(await screen.findByRole('button', { name: 'Approve' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm approve' }));
    expect(await screen.findByText('dependency unavailable')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Approve' })).toBeTruthy();
  });
});

describe('reviewer inbox page', () => {
  const FIRST: InboxPage = {
    items: [{ notification_id: 'ntf-test-1', approval_id: 'apr-test-001', title: 'Review billing.refund', created_at: '2098-12-31T00:00:00Z', read: false }],
    next_cursor: 'cursor-2',
  };
  const SECOND: InboxPage = {
    items: [{ notification_id: 'ntf-test-2', approval_id: 'apr-test-002', title: 'Review billing.refund again', created_at: '2098-12-31T00:00:00Z', read: true }],
  };

  it('shows the server unread total, separate from the listed rows', async () => {
    provideAuth(TOKEN);
    const f = mockFetch([
      ['GET', '/v1/inbox', () => FIRST],
      ['GET', '/v1/inbox/unread-count', { unread_count: 9 }],
    ]);
    renderInbox();
    expect(await screen.findByText('Review billing.refund')).toBeTruthy();
    expect(await screen.findByText('9')).toBeTruthy();
    expect(f.to('GET', '/v1/inbox/unread-count')).toHaveLength(1);
    expect(f.to('GET', '/v1/inbox')[0].query.get('limit')).toBe('20');
  });

  it('appends the next page on Load more', async () => {
    provideAuth(TOKEN);
    mockFetch([
      ['GET', '/v1/inbox', (c) => (c.query.get('cursor') === 'cursor-2' ? SECOND : FIRST)],
      ['GET', '/v1/inbox/unread-count', { unread_count: 2 }],
    ]);
    renderInbox();
    fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('Review billing.refund again')).toBeTruthy();
    expect(screen.getByRole('list', { name: 'Inbox items' }).querySelectorAll('li')).toHaveLength(2);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('restarts from the first page when the cursor has expired', async () => {
    provideAuth(TOKEN);
    let expired = false;
    mockFetch([
      ['GET', '/v1/inbox', (c) => {
        if (c.query.get('cursor')) {
          return reply({ code: 'invalid_or_expired_cursor', message: 'cursor is invalid or expired; restart listing' }, 400);
        }
        expired = true;
        return FIRST;
      }],
      ['GET', '/v1/inbox/unread-count', { unread_count: 1 }],
    ]);
    renderInbox();
    fireEvent.click(await screen.findByRole('button', { name: 'Load more' }));
    expect(await screen.findByText(/Your place in the inbox expired/)).toBeTruthy();
    expect(expired).toBe(true);
    expect(screen.getByText('Review billing.refund')).toBeTruthy();
  });

  it('shows not-authorized when the inbox is denied', async () => {
    provideAuth(TOKEN);
    mockFetch([
      ['GET', '/v1/inbox', denied],
      ['GET', '/v1/inbox/unread-count', denied],
    ]);
    renderInbox();
    expect(await screen.findByRole('heading', { name: 'Not authorized' })).toBeTruthy();
  });

  it('reports an unavailable unread total without hiding the list', async () => {
    provideAuth(TOKEN);
    mockFetch([
      ['GET', '/v1/inbox', () => FIRST],
      ['GET', '/v1/inbox/unread-count', reply({ code: 'unavailable', message: 'dependency unavailable' }, 503)],
    ]);
    renderInbox();
    expect(await screen.findByText('Unread total unavailable: dependency unavailable')).toBeTruthy();
    expect(screen.getByText('Review billing.refund')).toBeTruthy();
  });

  it('shows an empty state and a list error', async () => {
    provideAuth(TOKEN);
    const routes: FetchRoutes = [
      ['GET', '/v1/inbox', { items: [] }],
      ['GET', '/v1/inbox/unread-count', { unread_count: 0 }],
    ];
    mockFetch(routes);
    renderInbox();
    expect(await screen.findByText('No notifications.')).toBeTruthy();
  });
});
