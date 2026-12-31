import { useEffect, useMemo, useState } from 'react';
import { apiGet } from '../api/client';
import type { OpenApiDocument } from '../api/types';
import { filterOperations, flattenOperations, groupByTag, requestModelName, responseModelName, type FlatOperation } from '../lib/openapi';
import { Banner, Card, Loading, PageHeader } from '../components/ui';

export function methodClass(method: string): string {
  return `method method-${method.toLowerCase()}`;
}

export function ApiReferencePage() {
  const [doc, setDoc] = useState<OpenApiDocument | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [query, setQuery] = useState('');
  useEffect(() => {
    let live = true;
    apiGet<OpenApiDocument>('/openapi.json')
      .then((d) => live && setDoc(d))
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : 'failed'));
    return () => {
      live = false;
    };
  }, []);

  const ops: FlatOperation[] = useMemo(() => (doc ? flattenOperations(doc) : []), [doc]);
  const groups = useMemo(() => groupByTag(filterOperations(ops, query)), [ops, query]);

  return (
    <>
      <PageHeader
        eyebrow="Developer"
        title="API reference"
        subtitle="Every operation in the OpenAPI document served by the API. Swagger UI is the interactive version."
        actions={
          <div className="page-actions">
            <a className="btn btn-primary" href="/docs" target="_blank" rel="noreferrer">Open Swagger UI</a>
            <a className="btn" href="/openapi.json" target="_blank" rel="noreferrer">openapi.json</a>
          </div>
        }
      />
      {error && <Banner tone="bad">Could not load /openapi.json: {error}</Banner>}
      {!doc && !error && <Loading label="Loading OpenAPI document" />}
      {doc && (
        <>
          <div className="search-box">
            <input
              type="search"
              aria-label="Filter operations"
              placeholder="Filter by method, path, summary or tag"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          <p className="small muted">
            {ops.length} operations · {doc.info?.title ?? 'API'} {doc.info?.version ?? ''}
          </p>
          {groups.map(([tag, items], gi) => (
            <Card key={tag} title={<span className="tag-title">{tag}</span>} delay={gi * 60} className="api-group">
              <ul className="op-list">
                {items.map((item) => (
                  <li key={`${item.method} ${item.path}`} className="op-row">
                    <div className="op-head">
                      <span className={methodClass(item.method)}>{item.method}</span>
                      <code className="op-path">{item.path}</code>
                    </div>
                    <div className="op-summary">{item.op.summary ?? 'No summary'}</div>
                    <div className="op-models small">
                      <span>Request: <code>{requestModelName(item.op) ?? 'none'}</code></span>
                      <span>Response: <code>{responseModelName(item.op) ?? 'none'}</code></span>
                      <span>Codes: {Object.keys(item.op.responses ?? {}).join(', ')}</span>
                    </div>
                  </li>
                ))}
              </ul>
            </Card>
          ))}
          {groups.length === 0 && <p className="muted">No operation matches this filter.</p>}
        </>
      )}
    </>
  );
}
