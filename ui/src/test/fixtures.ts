import type { AppOut, ArtifactKey, ArtifactOut, CheckOut } from '../api/types';

/** Synthetic fixtures shaped like the API responses (app/main.py models). No network is used. */
export const PRESENT: ArtifactOut = { path: 'x.md', present: true, bytes: 1200, problem: null };
export const MISSING: ArtifactOut = { path: 'x.md', present: false, bytes: 0, problem: 'file is missing' };
export const TINY: ArtifactOut = { path: 'x.md', present: false, bytes: 40, problem: 'file is smaller than 200 bytes' };

export function artifacts(overrides: Partial<Record<ArtifactKey, ArtifactOut>> = {}): Record<ArtifactKey, ArtifactOut> {
  return { threat_model: PRESENT, architecture: PRESENT, eval_suite: PRESENT, runbook: PRESENT, ...overrides };
}

export function app(over: Partial<AppOut> & { id: string; template: string }): AppOut {
  return {
    name: over.id,
    description: 'Synthetic app for tests.',
    status: 'reference',
    eval_suite: `${over.id}-suite`,
    check_status: 'not_checked',
    last_check: null,
    artifacts: artifacts(),
    ...over,
  };
}

export const APPS: AppOut[] = [
  app({ id: 'research-assistant', name: 'Research assistant', template: 'research', check_status: 'passing' }),
  app({ id: 'enterprise-workflow-agent', name: 'Enterprise workflow agent', template: 'workflow', artifacts: artifacts({ runbook: MISSING }), check_status: 'failing', last_check: { passed: false, problems: ['runbook: file is missing'], checked_at: '2026-12-31T00:00:00+00:00' } }),
  app({ id: 'enterprise-knowledge-assistant', name: 'Enterprise knowledge assistant', template: 'knowledge', artifacts: artifacts({ architecture: TINY }) }),
];

export const CHECK_PASSING = { passed: true, checked_at: "2026-12-31T00:00:00+00:00", apps: [] as CheckOut["apps"] };

export const HEALTH = { status: 'ok', model: 'offline', store: 'memory' };
