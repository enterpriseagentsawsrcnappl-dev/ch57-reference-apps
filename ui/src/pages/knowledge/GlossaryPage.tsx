import { useState } from 'react';
import { GLOSSARY } from '../../content/glossary';
import { Card, PageHeader } from '../../components/ui';
import { KnowledgeTabs } from './KnowledgeTabs';

export function GlossaryPage() {
  const [query, setQuery] = useState('');
  const q = query.trim().toLowerCase();
  const terms = GLOSSARY.filter((t) => !q || `${t.term} ${t.definition}`.toLowerCase().includes(q));
  return (
    <>
      <PageHeader eyebrow="Knowledge Base" title="Term glossary" subtitle={`${GLOSSARY.length} terms from this project, each with the file where it appears.`} />
      <KnowledgeTabs />
      <div className="search-box">
        <input type="search" aria-label="Search terms" placeholder="Search terms" value={query} onChange={(e) => setQuery(e.target.value)} />
      </div>
      <div className="grid grid-2">
        {terms.map((t, i) => (
          <Card key={t.term} delay={Math.min(i, 8) * 40} className="term-card">
            <h3>{t.term}</h3>
            <p className="small">{t.definition}</p>
            <p className="small muted">Where it appears:</p>
            <ul className="where-list">
              {t.where.map((w) => (
                <li key={w}><code>{w}</code></li>
              ))}
            </ul>
          </Card>
        ))}
      </div>
      {terms.length === 0 && <p className="muted">No term matches.</p>}
    </>
  );
}
