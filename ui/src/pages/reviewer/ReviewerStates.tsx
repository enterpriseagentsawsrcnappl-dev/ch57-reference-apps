import { Card } from '../../components/ui';

/** Shown when the API answers 403 (OPA denial). Says nothing about the policy itself. */
export function AuthorizationDenied({ action }: { action: string }) {
  return (
    <Card title="Not authorized" className="state-denied">
      <div role="alert" data-state="denied">
        <p>Your account is not authorized to {action}.</p>
        <p className="muted small">If you believe this is wrong, ask your platform administrator to review your reviewer role.</p>
      </div>
    </Card>
  );
}

/** Shown for any other failure. The message comes from the public error envelope only. */
export function LoadError({ message }: { message: string }) {
  return (
    <div className="banner banner-bad" role="alert">
      <span className="banner-text">{message}</span>
    </div>
  );
}
