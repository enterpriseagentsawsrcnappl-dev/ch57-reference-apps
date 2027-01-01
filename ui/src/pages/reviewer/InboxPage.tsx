import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { AuthUnavailableError, getUnreadCount, isForbidden, isInvalidCursor, listInbox } from '../../api/eaip';
import type { InboxItem } from '../../api/types';
import { Banner, Card, Kpi, Loading, PageHeader, Pill } from '../../components/ui';
import { AuthorizationDenied, LoadError } from './ReviewerStates';

export const INBOX_PAGE_SIZE = 20;

type UnreadState =
  | { kind: 'loading' }
  | { kind: 'ready'; count: number }
  | { kind: 'error'; message: string };

function describeError(err: unknown): string {
  if (err instanceof AuthUnavailableError) return err.message;
  return err instanceof Error ? err.message : 'Request failed';
}

/** Reviewer inbox: one page at a time, with the unread total fetched separately from the server. */
export function InboxPage() {
  const [items, setItems] = useState<InboxItem[]>([]);
  const [nextCursor, setNextCursor] = useState<string | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [forbidden, setForbidden] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [unread, setUnread] = useState<UnreadState>({ kind: 'loading' });

  // Restarts listing from the first page. Used on mount, on refresh and after an expired cursor.
  const loadFirstPage = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const page = await listInbox({ limit: INBOX_PAGE_SIZE });
      setItems(page.items);
      setNextCursor(page.next_cursor || undefined);
      setForbidden(false);
    } catch (err) {
      setItems([]);
      setNextCursor(undefined);
      if (isForbidden(err)) setForbidden(true);
      else setError(describeError(err));
    } finally {
      setLoading(false);
    }
  }, []);

  // The unread total is its own request. It is never computed from the rows on this page.
  const loadUnread = useCallback(async () => {
    setUnread({ kind: 'loading' });
    try {
      const { unread_count } = await getUnreadCount();
      setUnread({ kind: 'ready', count: unread_count });
    } catch (err) {
      setUnread({ kind: 'error', message: describeError(err) });
    }
  }, []);

  const refresh = useCallback(() => {
    setNotice(null);
    void loadFirstPage();
    void loadUnread();
  }, [loadFirstPage, loadUnread]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  async function loadMore() {
    if (!nextCursor) return;
    setLoadingMore(true);
    setError(null);
    try {
      const page = await listInbox({ limit: INBOX_PAGE_SIZE, cursor: nextCursor });
      setItems((current) => [...current, ...page.items]);
      setNextCursor(page.next_cursor || undefined);
    } catch (err) {
      if (isInvalidCursor(err)) {
        // The cursor is discarded, not retried. Start again from the first page.
        setNotice('Your place in the inbox expired, so the list was restarted.');
        await loadFirstPage();
      } else {
        setError(describeError(err));
      }
    } finally {
      setLoadingMore(false);
    }
  }

  return (
    <>
      <PageHeader
        eyebrow="Reviewer console"
        title="Reviewer inbox"
        subtitle="Approval notifications for your account. Open one to review its decision metadata."
        actions={<button type="button" className="btn btn-ghost" onClick={refresh}>Refresh</button>}
      />

      {unread.kind === 'loading' && <Loading label="Loading unread total" />}
      {unread.kind === 'ready' && (
        <Kpi label="Unread notifications" value={unread.count} hint="Server total for your account, not a sum of this page." />
      )}
      {unread.kind === 'error' && <LoadError message={`Unread total unavailable: ${unread.message}`} />}

      {notice && <Banner tone="info">{notice}</Banner>}

      {forbidden && <AuthorizationDenied action="read the reviewer inbox" />}
      {error && <LoadError message={error} />}
      {loading && !forbidden && <Loading label="Loading inbox" />}

      {!loading && !forbidden && !error && (
        <Card title="Notifications">
          {items.length === 0 ? (
            <p className="muted">No notifications.</p>
          ) : (
            <ul className="list" aria-label="Inbox items">
              {items.map((item) => (
                <li key={item.notification_id} className="inbox-item">
                  <Link to={`/approvals/${encodeURIComponent(item.approval_id)}`}>{item.title}</Link>{' '}
                  <Pill status={item.read ? 'read' : 'unread'} label={item.read ? 'Read' : 'Unread'} />
                  <time className="muted small" dateTime={item.created_at}> {new Date(item.created_at).toLocaleString()}</time>
                </li>
              ))}
            </ul>
          )}
          {nextCursor && (
            <div className="card-actions">
              <button type="button" className="btn btn-ghost" disabled={loadingMore} onClick={() => void loadMore()}>
                {loadingMore ? 'Loading' : 'Load more'}
              </button>
            </div>
          )}
        </Card>
      )}
    </>
  );
}
