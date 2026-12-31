import { TOOLS } from '../../content/tools';
import { Card, PageHeader } from '../../components/ui';
import { KnowledgeTabs } from './KnowledgeTabs';

export function ToolsFrameworksPage() {
  const groups = [...new Set(TOOLS.map((t) => t.group))];
  return (
    <>
      <PageHeader eyebrow="Knowledge Base" title="Tools & Frameworks" subtitle="Each tool, library or framework this project uses, with its version and role. Versions are the pinned ones." />
      <KnowledgeTabs />
      {groups.map((group, gi) => (
        <section key={group}>
          <h2 className="section-title">{group}</h2>
          <div className="tool-grid">
            {TOOLS.filter((t) => t.group === group).map((t, i) => (
              <Card key={t.name} delay={gi * 80 + i * 30} className="tool-card">
                <div className="card-head">
                  <h3>{t.name}</h3>
                  <span className="version">{t.version}</span>
                </div>
                <p className="small">{t.role}</p>
                <p className="small muted">Used in <code>{t.used_in}</code></p>
              </Card>
            ))}
          </div>
        </section>
      ))}
    </>
  );
}
