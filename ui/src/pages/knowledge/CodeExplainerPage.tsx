import { CODE_FILES, FLOW_STEPS } from '../../content/codeExplainer';
import { Card, PageHeader } from '../../components/ui';
import { KnowledgeTabs } from './KnowledgeTabs';

export function CodeExplainerPage() {
  return (
    <>
      <PageHeader eyebrow="Knowledge Base" title="Code explainer" subtitle="The layout file by file, then the request flow. Excerpts are copied from the real files." />
      <KnowledgeTabs />
      <h2 className="section-title">Layout, file by file</h2>
      <div className="grid grid-2">
        {CODE_FILES.map((f, i) => (
          <Card key={f.path} delay={Math.min(i, 8) * 50} className="code-file">
            <h3><code>{f.path}</code></h3>
            <p className="small">{f.purpose}</p>
            {f.excerpts.map((x) => (
              <pre key={x} className="code-block"><code>{x}</code></pre>
            ))}
          </Card>
        ))}
      </div>
      <h2 className="section-title">Request flow</h2>
      <ol className="timeline flow-timeline">
        {FLOW_STEPS.map((s, i) => (
          <li key={s.title} className="timeline-item" style={{ animationDelay: `${i * 90}ms` }}>
            <span className="timeline-node" aria-hidden="true" />
            <Card title={`${i + 1}. ${s.title}`} className="timeline-card">
              <p className="small">{s.detail}</p>
              <p className="small muted"><code>{s.path}</code></p>
              <pre className="code-block"><code>{s.excerpt}</code></pre>
            </Card>
          </li>
        ))}
      </ol>
    </>
  );
}
