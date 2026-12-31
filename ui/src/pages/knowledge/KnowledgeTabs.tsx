import { NavLink } from 'react-router-dom';

/** Tab strip shared by the Knowledge Base pages. The Code explainer is one of these tabs. */
export const KNOWLEDGE_TABS = [
  { to: '/knowledge/glossary', label: 'Term glossary' },
  { to: '/knowledge/about', label: 'About this Project' },
  { to: '/knowledge/tools', label: 'Tools & Frameworks' },
  { to: '/knowledge/code', label: 'Code explainer' },
];

export function KnowledgeTabs() {
  return (
    <nav className="tabbar" aria-label="Knowledge Base sections">
      {KNOWLEDGE_TABS.map((t) => (
        <NavLink key={t.to} to={t.to} className={({ isActive }) => `tab ${isActive ? 'tab-active' : ''}`}>
          {t.label}
        </NavLink>
      ))}
    </nav>
  );
}
