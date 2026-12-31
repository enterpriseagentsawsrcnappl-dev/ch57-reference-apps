import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import App from './App';
import { mockFetch } from './test/fetchMock';
import { baseRoutes } from './test/routes';
import { renderAt } from './test/render';

// Each menu item must render its own page. The heading text is the page title.
const ROUTES: [string, string][] = [
  ['/', 'Reference application catalogue'],
  ['/api', 'API reference'],
  ['/knowledge/glossary', 'Term glossary'],
  ['/knowledge/about', 'About this Project'],
  ['/knowledge/tools', 'Tools & Frameworks'],
  ['/knowledge/code', 'Code explainer'],
  ['/learn', 'Check My Understanding'],
];

describe('routing', () => {
  for (const [path, heading] of ROUTES) {
    it(`renders ${path} as "${heading}"`, async () => {
      mockFetch(baseRoutes());
      renderAt(<App />, path);
      expect((await screen.findAllByRole('heading', { level: 1 })).some((h) => h.textContent === heading)).toBe(true);
    });
  }

  it('renders the not-found page for an unknown route', async () => {
    mockFetch(baseRoutes());
    renderAt(<App />, '/no-such-page');
    expect(await screen.findByRole('heading', { name: 'Page not found' })).toBeTruthy();
  });

  it('puts Check My Understanding in the bottom footer of the menu', async () => {
    mockFetch(baseRoutes());
    renderAt(<App />, '/');
    const footer = document.querySelector('.nav-footer') as HTMLElement;
    expect(footer.textContent).toContain('Check My Understanding');
    const knowledge = screen.getByText('Knowledge Base');
    expect(knowledge).toBeTruthy();
  });

  it('shows the API readiness chip from /health/ready', async () => {
    mockFetch(baseRoutes());
    renderAt(<App />, '/');
    expect(await screen.findByText(/status ok · model offline · store memory/)).toBeTruthy();
  });
});
