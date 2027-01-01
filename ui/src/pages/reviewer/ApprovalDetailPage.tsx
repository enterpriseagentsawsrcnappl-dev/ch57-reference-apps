import { useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import {
  AuthUnavailableError,
  approveApproval,
  getApproval,
  isConflict,
  isForbidden,
  isNotFound,
  revokeApproval,
} from '../../api/eaip';
import type { ApprovalRecord } from '../../api/types';
import { Banner, Loading, PageHeader, Pill, Card } from '../../components/ui';
import { AuthorizationDenied, LoadError } from './ReviewerStates';

type LoadState =
  | { kind: 'loading' }
  | { kind: 'ready'; record: ApprovalRecord }
  | { kind: 'forbidden' }
  | { kind: 'not_found' }
  | { kind: 'error'; message: string };

type Decision = 'approve' | 'revoke';
type Notice = { tone: 'good' | 'bad' | 'info'; text: string } | null;

function describeError(err: unknown): string {
  if (err instanceof AuthUnavailableError) return err.message;
  return err instanceof Error ? err.message : 'Request failed';
}

/** Reads the authoritative approval. Used on load, after a conflict and after a revoke. */
async function readState(approvalId: string): Promise<LoadState> {
  try {
    return { kind: 'ready', record: await getApproval(approvalId) };
  } catch (err) {
    if (isForbidden(err)) return { kind: 'forbidden' };
    if (isNotFound(err)) return { kind: 'not_found' };
    return { kind: 'error', message: describeError(err) };
  }
}

/** Approval detail for one tenant-scoped approval, with approve and revoke behind explicit confirmation. */
export function ApprovalDetailPage() {
  const { approvalId = '' } = useParams();
  const [load, setLoad] = useState<LoadState>({ kind: 'loading' });
  const [decision, setDecision] = useState<Decision | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<Notice>(null);

  useEffect(() => {
    let live = true;
    setLoad({ kind: 'loading' });
    setNotice(null);
    void readState(approvalId).then((state) => {
      if (live) setLoad(state);
    });
    return () => {
      live = false;
    };
  }, [approvalId]);

  async function reloadAuthoritative(): Promise<LoadState> {
    const state = await readState(approvalId);
    setLoad(state);
    return state;
  }

  async function confirm(action: Decision) {
    setBusy(true);
    setNotice(null);
    try {
      if (action === 'approve') {
        // The response is the server's record after the conditional transition.
        const record = await approveApproval(approvalId);
        setLoad({ kind: 'ready', record });
        setNotice({ tone: 'good', text: `Approval recorded. Status is now ${record.state}.` });
      } else {
        await revokeApproval(approvalId);
        // 204 carries no body, so the status shown is read back from the server.
        const state = await reloadAuthoritative();
        if (state.kind === 'ready') {
          setNotice({ tone: 'good', text: `Approval revoked. Status from the server: ${state.record.state}.` });
        }
      }
    } catch (err) {
      if (isForbidden(err)) {
        setLoad({ kind: 'forbidden' });
      } else if (isConflict(err)) {
        await reloadAuthoritative();
        setNotice({
          tone: 'bad',
          text: 'Another reviewer already decided this approval, or its state changed. The status below was reloaded from the server and your action was not applied.',
        });
      } else {
        setNotice({ tone: 'bad', text: describeError(err) });
      }
    } finally {
      setDecision(null);
      setBusy(false);
    }
  }

  const actions = load.kind === 'ready' ? load.record.state : null;

  return (
    <>
      <PageHeader
        eyebrow="Reviewer console"
        title="Approval detail"
        subtitle="Decision metadata for one approval. Compare the tool and digest with the trusted task context before deciding."
        actions={<Link className="btn btn-ghost" to="/inbox">Back to inbox</Link>}
      />

      {load.kind === 'loading' && <Loading label="Loading approval" />}
      {load.kind === 'forbidden' && <AuthorizationDenied action="view this approval" />}
      {load.kind === 'not_found' && (
        <Card title="Approval not found">
          <p>No approval with this ID is visible to your tenant.</p>
        </Card>
      )}
      {load.kind === 'error' && <LoadError message={load.message} />}

      {load.kind === 'ready' && (
        <>
          {notice && <Banner tone={notice.tone}>{notice.text}</Banner>}
          <Card title="Approval">
            <dl className="approval-detail" aria-label="Approval metadata">
              <dt>Status</dt>
              <dd><Pill status={load.record.state.toLowerCase()} label={load.record.state} /></dd>
              <dt>Tenant</dt>
              <dd>{load.record.tenant_id}</dd>
              <dt>Approval ID</dt>
              <dd><code>{load.record.approval_id}</code></dd>
              <dt>Task ID</dt>
              <dd><code>{load.record.task_id}</code></dd>
              <dt>Requested tool</dt>
              <dd>{load.record.tool}</dd>
              <dt>Requester</dt>
              <dd>{load.record.requester}</dd>
              <dt>Policy revision</dt>
              <dd>{load.record.policy_revision}</dd>
              <dt>Argument digest</dt>
              <dd><code className="wrap-text">{load.record.arg_digest}</code></dd>
              <dt>Expires</dt>
              <dd><time dateTime={load.record.expires_at}>{new Date(load.record.expires_at).toLocaleString()}</time></dd>
              <dt>Reviewer</dt>
              <dd>{load.record.reviewer ?? 'Not yet decided'}</dd>
            </dl>
            <p className="muted small">
              The digest identifies the arguments; it does not show them. Raw tool arguments are not displayed here.
            </p>
          </Card>

          {(actions === 'PENDING' || actions === 'APPROVED') && (
            <Card title="Decision">
              {decision === null ? (
                <div className="card-actions">
                  {actions === 'PENDING' && (
                    <button type="button" className="btn btn-good" disabled={busy} onClick={() => setDecision('approve')}>
                      Approve
                    </button>
                  )}
                  <button type="button" className="btn btn-bad" disabled={busy} onClick={() => setDecision('revoke')}>
                    Revoke
                  </button>
                </div>
              ) : (
                <div role="group" aria-label={`Confirm ${decision}`}>
                  <p>
                    {decision === 'approve'
                      ? 'Approve this request? The server will record you as the reviewer.'
                      : 'Revoke this approval? It cannot be used after revocation.'}
                  </p>
                  <div className="card-actions">
                    <button type="button" className="btn btn-primary" disabled={busy} onClick={() => void confirm(decision)}>
                      {decision === 'approve' ? 'Confirm approve' : 'Confirm revoke'}
                    </button>
                    <button type="button" className="btn btn-ghost" disabled={busy} onClick={() => setDecision(null)}>
                      Cancel
                    </button>
                  </div>
                </div>
              )}
            </Card>
          )}
        </>
      )}
    </>
  );
}
