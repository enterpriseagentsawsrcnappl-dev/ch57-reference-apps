import { CRITERIA, IMPLEMENTED, NOT_EXERCISED, PRD_PATH, PURPOSE } from '../../content/about';
import { Card, PageHeader, Pill } from '../../components/ui';
import { KnowledgeTabs } from './KnowledgeTabs';

export function AboutPage() {
  return (
    <>
      <PageHeader eyebrow="Knowledge Base" title="About this Project" subtitle="What the project is, what it does, and what it does not do yet." />
      <KnowledgeTabs />
      <div className="grid grid-2">
        <Card title="Purpose" delay={0}>
          <p>{PURPOSE}</p>
          <p className="small">
            PRD: <code>{PRD_PATH}</code> (in the course repository, outside this project folder).
          </p>
        </Card>
        <Card title="What is implemented" delay={60}>
          <ul className="check-list">
            {IMPLEMENTED.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
        </Card>
      </div>
      <div className="grid grid-2">
        <Card title="Not exercised" delay={120} aside={<Pill status="partial" label="from the README" />}>
          <ul className="check-list warn-list">
            {NOT_EXERCISED.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
        </Card>
        <Card title="PRD acceptance criteria" delay={180}>
          <ul className="criteria">
            {CRITERIA.map((c) => (
              <li key={c.text} className="criterion">
                <div className="criterion-head">
                  <span>{c.text}</span>
                  <Pill status={c.status} label={c.status === 'met' ? 'met' : c.status === 'partial' ? 'partly met' : 'not exercised'} />
                </div>
                <p className="small muted">{c.evidence}</p>
              </li>
            ))}
          </ul>
        </Card>
      </div>
    </>
  );
}
