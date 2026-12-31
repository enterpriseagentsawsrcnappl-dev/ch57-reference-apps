import type { CSSProperties } from 'react';

interface FlowNode {
  id: string;
  label: string;
  sub: string;
  x: number;
  y: number;
}

// Left to right on one row. Each node is a stage of the catalogue check.
const NODES: FlowNode[] = [
  { id: 'catalog', label: 'Catalogue', sub: 'catalog/apps.json', x: 110, y: 80 },
  { id: 'artifacts', label: 'Artifact check', sub: '4 files per app', x: 340, y: 80 },
  { id: 'suites', label: 'Evaluation gate', sub: 'run_suite per app', x: 570, y: 80 },
  { id: 'store', label: 'Stored report', sub: 'key "latest"', x: 800, y: 80 },
];

const NODE_W = 170;
const NODE_H = 62;

/** Animated pipeline of the catalogue check. Dots travel along each link with CSS keyframes. */
export function CheckFlow() {
  const links = NODES.slice(1).map((n, i) => ({ from: NODES[i], to: n, delay: i * 0.8 }));
  return (
    <figure className="arch" aria-labelledby="check-flow-caption">
      <svg viewBox="0 0 1000 170" role="img" aria-label="Catalogue check pipeline: catalogue, artifact check, evaluation gate, stored report" className="arch-svg">
        <defs>
          <linearGradient id="check-grad" x1="0" x2="1">
            <stop offset="0%" stopColor="var(--accent)" />
            <stop offset="100%" stopColor="var(--accent-2)" />
          </linearGradient>
        </defs>
        {links.map((l) => (
          <g key={`${l.from.id}-${l.to.id}`}>
            <line x1={l.from.x + NODE_W / 2} y1={l.from.y} x2={l.to.x - NODE_W / 2} y2={l.to.y} className="flow-line" stroke="url(#check-grad)" />
            <g transform={`translate(${l.from.x + NODE_W / 2} ${l.from.y})`}>
              <circle r={5} className="flow-dot" style={{ '--dx': `${l.to.x - l.from.x - NODE_W}px`, '--dy': '0px', animationDelay: `${l.delay}s` } as CSSProperties} />
            </g>
          </g>
        ))}
        {NODES.map((n) => (
          <g key={n.id} className="arch-node node-api" transform={`translate(${n.x - NODE_W / 2} ${n.y - NODE_H / 2})`}>
            <rect width={NODE_W} height={NODE_H} rx={12} />
            <text x={NODE_W / 2} y={26} textAnchor="middle" className="node-label">{n.label}</text>
            <text x={NODE_W / 2} y={46} textAnchor="middle" className="node-sub">{n.sub}</text>
          </g>
        ))}
      </svg>
      <figcaption id="check-flow-caption" className="muted small">
        POST /v1/checks reads the catalogue, checks the four artifacts of each app, runs each evaluation suite against its gate, then stores the report.
      </figcaption>
    </figure>
  );
}

/** Diagram of the request path for the three apps. */
export function RequestFlow() {
  const rows = [
    { label: 'Client', sub: 'X-Clearance or X-Principal-Id' },
    { label: 'FastAPI route', sub: 'app/main.py' },
    { label: 'Agent', sub: 'research · knowledge · workflow' },
    { label: 'Tools', sub: 'app/tools.py (scope, mask, approvals)' },
    { label: 'Store', sub: 'MemoryStore or PostgresStore' },
  ];
  return (
    <div className="flow-steps" aria-label="Request path">
      {rows.map((r, i) => (
        <div className="flow-step" key={r.label} style={{ animationDelay: `${i * 120}ms` } as CSSProperties}>
          <div className="flow-step-name">{r.label}</div>
          <div className="flow-step-sub muted small">{r.sub}</div>
          {i < rows.length - 1 && <span className="flow-arrow" aria-hidden="true">→</span>}
        </div>
      ))}
    </div>
  );
}
