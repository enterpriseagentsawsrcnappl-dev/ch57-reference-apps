import { apiGet, apiPost } from '../api/client';
import type { AppOut, ArtifactKey, ArtifactOut, CheckOut } from '../api/types';
import { useFetch } from '../hooks/useFetch';
import { Banner, Card, Kpi, Loading, PageHeader, Pill } from '../components/ui';
import { CheckFlow, RequestFlow } from '../components/ArchitectureFlow';
import { useState } from 'react';

export const ARTIFACT_LABELS: Record<ArtifactKey, string> = {
  threat_model: 'Threat model',
  architecture: 'Architecture',
  eval_suite: 'Evaluation suite',
  runbook: 'Runbook',
};

export const ARTIFACT_ORDER: ArtifactKey[] = ['threat_model', 'architecture', 'eval_suite', 'runbook'];

/** Turns one artifact's status into a word for the status pill. */
export function artifactStatus(a: ArtifactOut): string {
  if (a.problem === null && a.present) return 'present';
  if (a.problem === 'file is missing') return 'missing';
  if (a.problem?.startsWith('file is smaller')) return 'placeholder';
  if (a.problem === 'not declared in catalog') return 'not declared';
  return a.problem ?? 'missing';
}

/** Endpoints for each app, as the API defines them (app/main.py). */
export const APP_ROUTES: Record<string, string> = {
  research: 'POST /v1/research/questions',
  workflow: 'POST /v1/workflow/requests',
  knowledge: 'POST /v1/knowledge/questions',
};

export function OverviewPage() {
  const apps = useFetch(() => apiGet<AppOut[]>('/v1/apps'));
  const latest = useFetch<CheckOut>(() => apiGet<CheckOut>('/v1/checks/latest'));
  const [running, setRunning] = useState(false);
  const [runError, setRunError] = useState<string | null>(null);

  async function runCheck() {
    setRunning(true);
    setRunError(null);
    try {
      await apiPost<CheckOut>('/v1/checks');
      apps.reload();
      latest.reload();
    } catch (err) {
      setRunError(err instanceof Error ? err.message : 'The check could not run');
    } finally {
      setRunning(false);
    }
  }

  const list = apps.data ?? [];
  const artifactsPresent = list.reduce((n, a) => n + ARTIFACT_ORDER.filter((k) => a.artifacts[k]?.present).length, 0);
  const passing = list.filter((a) => a.check_status === 'passing').length;
  const checkLabel = latest.data ? (latest.data.passed ? 'passing' : 'failing') : 'not checked';

  return (
    <>
      <PageHeader
        eyebrow="Chapter 57 · reference applications"
        title="Reference application catalogue"
        subtitle="Three reference apps (research, workflow, knowledge). Each must have four artifacts and pass its evaluation gate before it is listed."
        actions={
          <button type="button" className="btn btn-primary" onClick={runCheck} disabled={running}>
            {running ? 'Running check...' : 'Run catalogue check'}
          </button>
        }
      />
      {runError && <Banner tone="bad">{runError}</Banner>}
      {apps.error && <Banner tone="bad">The API could not be reached: {apps.error}</Banner>}

      <div className="grid grid-4">
        <Kpi label="Apps listed" value={list.length} hint="research, workflow, knowledge" delay={0} />
        <Kpi label="Artifacts present" value={`${artifactsPresent} / ${list.length * 4}`} hint="threat model, architecture, suite, runbook" delay={80} />
        <Kpi label="Apps passing" value={`${passing} / ${list.length}`} hint="from the latest stored check" delay={160} />
        <Kpi label="Latest check" value={<Pill status={checkLabel} />} hint={latest.data ? `checked ${latest.data.checked_at}` : 'POST /v1/checks to run it'} delay={240} />
      </div>

      <div className="overview-row">
        <Card title="How the catalogue check works" delay={120} className="wide-card">
          <CheckFlow />
        </Card>
      </div>
      <div className="overview-row">
        <Card title="Request path for every app" delay={200} className="wide-card">
          <RequestFlow />
          <p className="small muted">Clearance and principal come from headers set by the gateway. The request body never sets them.</p>
        </Card>
      </div>

      <h2 className="section-title">Applications and artifact status</h2>
      {apps.loading && !apps.data && <Loading label="Loading apps" />}
      <div className="grid grid-3 app-grid">
        {list.map((app, i) => (
          <Card key={app.id} delay={i * 90} className="app-card">
            <div className="app-card-head">
              <div>
                <h3>{app.name}</h3>
                <span className="chip chip-muted">template: {app.template}</span>
              </div>
              <Pill status={app.check_status === 'not_checked' ? 'not checked' : app.check_status} />
            </div>
            <p className="small">{app.description}</p>
            <p className="small muted mono">{APP_ROUTES[app.template] ?? ''}</p>
            <ul className="artifact-list" aria-label={`${app.name} artifacts`}>
              {ARTIFACT_ORDER.map((key) => {
                const a = app.artifacts[key];
                return (
                  <li key={key} className="artifact-row">
                    <span>{ARTIFACT_LABELS[key]}</span>
                    <Pill status={artifactStatus(a)} />
                  </li>
                );
              })}
            </ul>
            {app.last_check && app.last_check.problems.length > 0 && (
              <ul className="small problem-list">
                {app.last_check.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            )}
          </Card>
        ))}
      </div>
    </>
  );
}
