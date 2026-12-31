import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Banner, Card, Kpi, Loading, PageHeader, Pill } from './ui';
import { CheckFlow, RequestFlow } from './ArchitectureFlow';

describe('UI primitives', () => {
  it('renders a pill with the status word and a label override', () => {
    const { container, rerender } = render(<Pill status="failing" />);
    expect(container.querySelector('.pill-bad')).toBeTruthy();
    expect(screen.getByText('failing')).toBeTruthy();
    rerender(<Pill status="met" label="met" />);
    expect(container.querySelector('.pill-good')).toBeTruthy();
    rerender(<Pill status="something_else" />);
    expect(screen.getByText('something else')).toBeTruthy();
  });

  it('renders a banner with an alert role for bad news', () => {
    render(<Banner tone="bad">broken</Banner>);
    expect(screen.getByRole('alert').textContent).toBe('broken');
  });

  it('renders a banner with a status role for good news', () => {
    render(<Banner tone="good">fine</Banner>);
    expect(screen.getByRole('status').textContent).toBe('fine');
  });

  it('renders the page header, cards, KPIs and the loading line', () => {
    render(
      <>
        <PageHeader eyebrow="e" title="T" subtitle="S" actions={<button type="button">act</button>} />
        <Card title="C" aside={<span>aside</span>}>body</Card>
        <Card>no head</Card>
        <Kpi label="L" value={3} hint="h" />
        <Loading />
      </>,
    );
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('T');
    expect(screen.getByText('aside')).toBeTruthy();
    expect(screen.getByText('h')).toBeTruthy();
    expect(screen.getByText(/Loading/)).toBeTruthy();
  });
});

describe('animated diagrams', () => {
  it('draws every stage of the catalogue check', () => {
    render(<CheckFlow />);
    for (const label of ['Catalogue', 'Artifact check', 'Evaluation gate', 'Stored report']) {
      expect(screen.getByText(label)).toBeTruthy();
    }
    expect(screen.getByRole('img', { name: /Catalogue check pipeline/ })).toBeTruthy();
  });

  it('lists the request path steps', () => {
    render(<RequestFlow />);
    expect(screen.getByLabelText('Request path')).toBeTruthy();
    expect(screen.getByText('FastAPI route')).toBeTruthy();
  });
});
