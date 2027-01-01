import { expect, test } from '@playwright/test';
import { FakeReviewerApi, inboxItem } from './support/fakeApi';

// Browser behaviour of the reviewer console against intercepted API responses.
// This does not exercise the live OIDC provider, OPA, DynamoDB or SES.

test.describe('approval detail', () => {
  test('renders tenant-scoped decision metadata without raw arguments or nonce fields', async ({ page }) => {
    const api = new FakeReviewerApi();
    await api.install(page);
    await page.goto('/approvals/apr-test-001');

    await expect(page.getByRole('heading', { level: 1, name: 'Approval detail' })).toBeVisible();
    await expect(page.locator('dd', { hasText: 'billing.refund' })).toBeVisible();
    await expect(page.locator('dd', { hasText: 'f'.repeat(64) })).toBeVisible();
    await expect(page.locator('dd [data-status]')).toHaveText('PENDING');
    await expect(page.getByText('tenant-test-a')).toBeVisible();
    await expect(page.getByText(/nonce/i)).toHaveCount(0);

    // The bearer token comes from the injected provider, never from storage.
    const getCall = api.calls.find((c) => c.method === 'GET' && c.path === '/v1/approvals/apr-test-001');
    expect(getCall?.authorization).toBe('Bearer test-token-not-a-credential');
  });

  test('approve records the decision and shows the server state', async ({ page }) => {
    const api = new FakeReviewerApi();
    await api.install(page);
    await page.goto('/approvals/apr-test-001');

    await page.getByRole('button', { name: 'Approve', exact: true }).click();
    await expect(page.getByRole('group', { name: 'Confirm approve' })).toBeVisible();
    await page.getByRole('button', { name: 'Confirm approve' }).click();

    await expect(page.getByText('Approval recorded. Status is now APPROVED.')).toBeVisible();
    await expect(page.locator('dd [data-status]')).toHaveText('APPROVED');
    await expect(page.locator('dd', { hasText: 'reviewer-test' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0);
    expect(api.calls.some((c) => c.method === 'POST' && c.path === '/v1/approvals/apr-test-001/approve')).toBe(true);
  });

  test('revoke succeeds and reloads the authoritative state', async ({ page }) => {
    const api = new FakeReviewerApi();
    await api.install(page);
    await page.goto('/approvals/apr-test-001');

    await page.getByRole('button', { name: 'Revoke', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm revoke' }).click();

    await expect(page.getByText('Approval revoked. Status from the server: REVOKED.')).toBeVisible();
    await expect(page.locator('dd [data-status]')).toHaveText('REVOKED');
    await expect(page.getByRole('button', { name: 'Revoke', exact: true })).toHaveCount(0);

    const revokeIndex = api.calls.findIndex((c) => c.method === 'POST' && c.path.endsWith('/revoke'));
    const reloadIndex = api.calls.findIndex((c, i) => i > revokeIndex && c.method === 'GET' && c.path === '/v1/approvals/apr-test-001');
    expect(revokeIndex).toBeGreaterThanOrEqual(0);
    expect(reloadIndex).toBeGreaterThan(revokeIndex);
  });

  test('OPA denial (403) shows the not-authorized state and no decision data', async ({ page }) => {
    const api = new FakeReviewerApi();
    api.getStatus = 403;
    await api.install(page);
    await page.goto('/approvals/apr-test-001');

    await expect(page.getByRole('heading', { name: 'Not authorized' })).toBeVisible();
    await expect(page.getByRole('alert')).toContainText('not authorized to view this approval');
    await expect(page.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Revoke', exact: true })).toHaveCount(0);
    await expect(page.getByText('billing.refund')).toHaveCount(0);
  });

  test('a competing reviewer conflict shows the reloaded authoritative state', async ({ page }) => {
    const api = new FakeReviewerApi();
    // Another reviewer decides first. The server rejects this approve with 409 and its record is APPROVED.
    api.onApprove = (server) => {
      server.approval = { ...server.approval, state: 'APPROVED', reviewer: 'other-reviewer-test', updated_at: '2099-01-01T00:00:00Z' };
      return { status: 409, body: { code: 'conflict', message: 'conflict' } };
    };
    await api.install(page);
    await page.goto('/approvals/apr-test-001');

    await page.getByRole('button', { name: 'Approve', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm approve' }).click();

    await expect(page.getByText(/Another reviewer already decided this approval/)).toBeVisible();
    await expect(page.getByText('Approval recorded.')).toHaveCount(0);
    await expect(page.locator('dd [data-status]')).toHaveText('APPROVED');
    await expect(page.locator('dd', { hasText: 'other-reviewer-test' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0);
    const gets = api.calls.filter((c) => c.method === 'GET' && c.path === '/v1/approvals/apr-test-001');
    expect(gets.length).toBeGreaterThanOrEqual(2);
  });
});

test.describe('reviewer inbox', () => {
  test('unread total comes from the separate endpoint, not the loaded page', async ({ page }) => {
    const api = new FakeReviewerApi();
    // The page holds two rows, but the server's materialized total is 7 (more rows exist on later pages).
    api.pages[''] = { items: [inboxItem(1), inboxItem(2)], next_cursor: 'cursor-page-2' };
    api.unread = 7;
    await api.install(page);
    await page.goto('/inbox');

    const unreadTile = page.locator('.kpi').filter({ hasText: 'Unread notifications' });
    await expect(unreadTile.locator('.kpi-value')).toHaveText('7');
    await expect(page.getByRole('list', { name: 'Inbox items' }).getByRole('listitem')).toHaveCount(2);
    expect(api.calls.some((c) => c.method === 'GET' && c.path === '/v1/inbox/unread-count')).toBe(true);
  });

  test('load more appends the next page using the returned cursor', async ({ page }) => {
    const api = new FakeReviewerApi();
    api.pages[''] = { items: [inboxItem(1), inboxItem(2)], next_cursor: 'cursor-page-2' };
    api.pages['cursor-page-2'] = { items: [inboxItem(3, true)] };
    api.unread = 1;
    await api.install(page);
    await page.goto('/inbox');

    const list = page.getByRole('list', { name: 'Inbox items' });
    await expect(list.getByRole('listitem')).toHaveCount(2);
    await page.getByRole('button', { name: 'Load more' }).click();
    await expect(list.getByRole('listitem')).toHaveCount(3);
    await expect(page.getByRole('button', { name: 'Load more' })).toHaveCount(0);
    expect(api.calls.some((c) => c.path === '/v1/inbox' && c.method === 'GET')).toBe(true);
  });
});
