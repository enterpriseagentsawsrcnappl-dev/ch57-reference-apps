import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { mockFetch, reply } from '../test/fetchMock';
import { baseRoutes } from '../test/routes';
import { renderAt } from '../test/render';
import { APPS } from '../test/fixtures';
import openapi from '../test/openapi.fixture.json';
import { ApiReferencePage } from './ApiReferencePage';
import { OverviewPage, artifactStatus } from './OverviewPage';
import { LearnPage } from './LearnPage';
import { GlossaryPage } from './knowledge/GlossaryPage';
import { AboutPage } from './knowledge/AboutPage';
import { ToolsFrameworksPage } from './knowledge/ToolsFrameworksPage';
import { CodeExplainerPage } from './knowledge/CodeExplainerPage';
import { QUIZ } from '../content/quizzes';
import { GLOSSARY } from '../content/glossary';
import { MISSING, PRESENT, TINY } from '../test/fixtures';
import type { OpenApiDocument } from '../api/types';
import { flattenOperations } from '../lib/openapi';

describe('API reference page', () => {
  it('renders every operation in the OpenAPI document with its method, path and models', async () => {
    mockFetch(baseRoutes());
    renderAt(<ApiReferencePage />);
    const ops = flattenOperations(openapi as OpenApiDocument);
    await screen.findByText(`${ops.length} operations · Reference Application Catalogue (ch57) 0.1.0`);
    for (const op of ops) {
      const row = screen.getByText(op.path, { selector: 'code.op-path' }).closest('li') as HTMLElement;
      expect(within(row).getByText(op.method)).toBeTruthy();
    }
    expect(screen.getAllByText('AnswerOut', { selector: 'code' }).length).toBeGreaterThan(0);
    expect(screen.getByRole('link', { name: 'Open Swagger UI' }).getAttribute('href')).toBe('/docs');
  });

  it('filters the list and shows an empty message when nothing matches', async () => {
    mockFetch(baseRoutes());
    renderAt(<ApiReferencePage />);
    await screen.findByText(/operations/);
    fireEvent.change(screen.getByLabelText('Filter operations'), { target: { value: 'approvals' } });
    expect(screen.getAllByRole('listitem').filter((li) => li.className === 'op-row')).toHaveLength(2);
    fireEvent.change(screen.getByLabelText('Filter operations'), { target: { value: 'zzz-none' } });
    expect(screen.getByText('No operation matches this filter.')).toBeTruthy();
  });

  it('shows an error banner when /openapi.json cannot be loaded', async () => {
    mockFetch([['GET', '/openapi.json', reply({ code: 'x', message: 'down' }, 500)]]);
    renderAt(<ApiReferencePage />);
    expect(await screen.findByText(/Could not load \/openapi.json/)).toBeTruthy();
  });
});

describe('Overview page', () => {
  it('shows the apps, per-artifact status and the stored check', async () => {
    mockFetch(baseRoutes([['GET', '/v1/checks/latest', { passed: false, checked_at: '2026-12-31T00:00:00+00:00', apps: [] }]]));
    renderAt(<OverviewPage />);
    expect(await screen.findByText('Research assistant')).toBeTruthy();
    expect(screen.getByText('Enterprise workflow agent')).toBeTruthy();
    expect(screen.getByText('missing')).toBeTruthy();
    expect(screen.getByText('placeholder')).toBeTruthy();
    expect(screen.getByText('1 / 3')).toBeTruthy();
    expect(screen.getAllByText('present').length).toBeGreaterThan(0);
  });

  it('runs the catalogue check and reloads the apps', async () => {
    const m = mockFetch(baseRoutes());
    renderAt(<OverviewPage />);
    await screen.findByText('Research assistant');
    fireEvent.click(screen.getByRole('button', { name: 'Run catalogue check' }));
    await waitFor(() => expect(m.to('POST', '/v1/checks')).toHaveLength(1));
    await waitFor(() => expect(m.to('GET', '/v1/apps').length).toBeGreaterThan(1));
  });

  it('reports a failed check run', async () => {
    mockFetch(baseRoutes([['POST', '/v1/checks', reply({ code: 'boom', message: 'check crashed' }, 500)]]));
    renderAt(<OverviewPage />);
    await screen.findByText('Research assistant');
    fireEvent.click(screen.getByRole('button', { name: 'Run catalogue check' }));
    expect(await screen.findByText('check crashed')).toBeTruthy();
  });

  it('maps artifact problems to status words', () => {
    expect(artifactStatus(PRESENT)).toBe('present');
    expect(artifactStatus(MISSING)).toBe('missing');
    expect(artifactStatus(TINY)).toBe('placeholder');
    expect(artifactStatus({ ...MISSING, problem: 'not declared in catalog' })).toBe('not declared');
    expect(artifactStatus({ ...MISSING, problem: 'path is outside the repository' })).toBe('path is outside the repository');
    expect(APPS).toHaveLength(3);
  });

  it('shows an error when the API is unreachable', async () => {
    mockFetch([['GET', '/v1/apps', reply({ code: 'x', message: 'down' }, 503)], ['GET', '/v1/checks/latest', reply({}, 404)]]);
    renderAt(<OverviewPage />);
    expect(await screen.findByText(/The API could not be reached/)).toBeTruthy();
  });
});

describe('Check My Understanding', () => {
  it('scores all correct answers and restarts', async () => {
    renderAt(<LearnPage />);
    for (const q of QUIZ) {
      fireEvent.click(screen.getByRole('radio', { name: q.options[q.answer] }));
      expect(screen.getByText('Correct.')).toBeTruthy();
      fireEvent.click(screen.getByRole('button', { name: /Next question|See result/ }));
    }
    expect(screen.getByTestId('score').textContent).toBe(`${QUIZ.length} / ${QUIZ.length}`);
    fireEvent.click(screen.getByRole('button', { name: 'Start again' }));
    expect(screen.getByText(`Question 1 of ${QUIZ.length}`)).toBeTruthy();
  });

  it('marks a wrong answer and locks the choice', async () => {
    renderAt(<LearnPage />);
    const wrong = QUIZ[0].options.findIndex((_, i) => i !== QUIZ[0].answer);
    fireEvent.click(screen.getByRole('radio', { name: QUIZ[0].options[wrong] }));
    expect(screen.getByText('Not quite.')).toBeTruthy();
    const radios = screen.getAllByRole('radio') as HTMLButtonElement[];
    expect(radios.every((r) => r.disabled)).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: 'Next question' }));
    expect(screen.getByText(`Question 2 of ${QUIZ.length}`)).toBeTruthy();
  });
});

describe('Knowledge Base pages', () => {
  it('filters the glossary', () => {
    renderAt(<GlossaryPage />);
    expect(screen.getAllByRole('heading', { level: 3 })).toHaveLength(GLOSSARY.length);
    fireEvent.change(screen.getByLabelText('Search terms'), { target: { value: 'clearance' } });
    expect(screen.getByRole('heading', { name: 'Clearance' })).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Search terms'), { target: { value: 'nothing-like-this' } });
    expect(screen.getByText('No term matches.')).toBeTruthy();
  });

  it('shows the About page with the README Not exercised list and the criteria', () => {
    renderAt(<AboutPage />);
    expect(screen.getByText('Not exercised')).toBeTruthy();
    expect(screen.getByText(/Real deployment to a test account/)).toBeTruthy();
    expect(screen.getByText('PRD acceptance criteria')).toBeTruthy();
    expect(screen.getByText('partly met')).toBeTruthy();
  });

  it('lists the tools by group', () => {
    renderAt(<ToolsFrameworksPage />);
    expect(screen.getByRole('heading', { name: 'Backend' })).toBeTruthy();
    expect(screen.getByText('0.169.0')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'UI' })).toBeTruthy();
  });

  it('shows the code explainer with the request flow', () => {
    renderAt(<CodeExplainerPage />);
    expect(screen.getByRole('heading', { name: 'Layout, file by file' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Request flow' })).toBeTruthy();
    expect(screen.getByText('1. Route receives the request')).toBeTruthy();
  });
});
