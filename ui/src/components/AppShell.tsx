import { NavLink, Outlet, useLocation } from 'react-router-dom';
import { useState } from 'react';
import { apiGet } from '../api/client';
import { useFetch } from '../hooks/useFetch';
import { Icon, type IconName } from './icons';
import { Pill } from './ui';

export interface NavItem {
  to: string;
  label: string;
  icon: IconName;
  end?: boolean;
}

/** Left menu, top to bottom. Check My Understanding sits at the bottom, outside the groups. */
export const MAIN_NAV: NavItem[] = [
  { to: '/', label: 'Overview', icon: 'dashboard', end: true },
  { to: '/api', label: 'API reference', icon: 'api' },
  { to: '/inbox', label: 'Reviewer inbox', icon: 'approvals' },
];

export const KNOWLEDGE_NAV: NavItem[] = [
  { to: '/knowledge/glossary', label: 'Term glossary', icon: 'glossary' },
  { to: '/knowledge/about', label: 'About this Project', icon: 'about' },
  { to: '/knowledge/tools', label: 'Tools & Frameworks', icon: 'tools' },
  { to: '/knowledge/code', label: 'Code explainer', icon: 'code' },
];

export const LEARN_NAV: NavItem = { to: '/learn', label: 'Check My Understanding', icon: 'learn' };

function link(item: NavItem, close: () => void) {
  return (
    <li key={item.to}>
      <NavLink to={item.to} end={item.end} className={({ isActive }) => `nav-link ${isActive ? 'nav-link-active' : ''}`} onClick={close}>
        <Icon name={item.icon} />
        <span>{item.label}</span>
      </NavLink>
    </li>
  );
}

export function AppShell() {
  const location = useLocation();
  const [navOpen, setNavOpen] = useState(false);
  const health = useFetch(() => apiGet<{ status: string; model: string; store: string }>('/health/ready'));
  const close = () => setNavOpen(false);
  const inKnowledge = location.pathname.startsWith('/knowledge');

  return (
    <div className={`shell ${navOpen ? 'nav-open' : ''}`}>
      <aside className="sidebar" id="primary-nav" aria-label="Primary">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true"><Icon name="agents" size={20} /></span>
          <div>
            <strong>Reference Apps</strong>
            <span className="brand-sub">ch57 · catalogue and check</span>
          </div>
        </div>
        <nav aria-label="Main navigation" className="nav">
          <div className="nav-group">
            <ul>{MAIN_NAV.map((i) => link(i, close))}</ul>
          </div>
          <div className="nav-group">
            <p className="nav-label" id="nav-knowledge">Knowledge Base</p>
            <ul aria-labelledby="nav-knowledge" className={inKnowledge ? 'nav-open-group' : ''}>
              {KNOWLEDGE_NAV.map((i) => link(i, close))}
            </ul>
          </div>
        </nav>
        <div className="nav-footer">
          <hr className="nav-divider" />
          <ul>{link(LEARN_NAV, close)}</ul>
        </div>
      </aside>

      <div className="main-col">
        <header className="topbar">
          <button type="button" className="btn btn-ghost btn-icon nav-toggle" aria-expanded={navOpen} aria-controls="primary-nav" onClick={() => setNavOpen((v) => !v)} aria-label="Toggle navigation">
            <Icon name="menu" />
          </button>
          <div className="topbar-meta">
            <span className="chip"><span className="chip-label">API</span> port 19057</span>
            {health.data && (
              <span className="chip chip-muted" title="Readiness probe">
                status {health.data.status} · model {health.data.model} · store {health.data.store}
              </span>
            )}
            {health.error && <Pill status="failing" label="API unavailable" />}
          </div>
        </header>
        <main id="main" className="content" key={location.pathname.split('/')[1] ?? 'root'} tabIndex={-1}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}
