import type { OpenApiDocument, OpenApiOperation, OpenApiSchemaRef } from '../api/types';

export const HTTP_METHODS = ['get', 'post', 'put', 'patch', 'delete'] as const;

export interface FlatOperation {
  method: string;
  path: string;
  tag: string;
  op: OpenApiOperation;
}

/** Flattens paths x methods into one list, tagged with the first tag (or "Other"). */
export function flattenOperations(doc: OpenApiDocument): FlatOperation[] {
  const out: FlatOperation[] = [];
  for (const [path, methods] of Object.entries(doc.paths ?? {})) {
    for (const method of HTTP_METHODS) {
      const op = methods[method];
      if (!op) continue;
      out.push({ method: method.toUpperCase(), path, tag: op.tags?.[0] ?? 'Other', op });
    }
  }
  return out;
}

/** Groups operations by tag, keeping first-seen order. */
export function groupByTag(items: FlatOperation[]): [string, FlatOperation[]][] {
  const map = new Map<string, FlatOperation[]>();
  for (const item of items) map.set(item.tag, [...(map.get(item.tag) ?? []), item]);
  return [...map.entries()];
}

/** Case-insensitive search across method, path, summary, description and tag. */
export function filterOperations(items: FlatOperation[], query: string): FlatOperation[] {
  const q = query.trim().toLowerCase();
  if (!q) return items;
  return items.filter((i) => `${i.method} ${i.path} ${i.op.summary ?? ''} ${i.op.description ?? ''} ${i.tag}`.toLowerCase().includes(q));
}

function schemaName(schema: OpenApiSchemaRef | undefined): string | null {
  if (!schema) return null;
  if (schema.$ref) return schema.$ref.split('/').pop() ?? null;
  if (schema.type === 'array' && schema.items) return `${schemaName(schema.items) ?? 'object'}[]`;
  return schema.type ?? 'object';
}

/** Model name of the JSON request body, e.g. "QuestionIn", or null when there is none. */
export function requestModelName(op: OpenApiOperation): string | null {
  const content = op.requestBody?.content;
  if (!content) return null;
  return schemaName(content['application/json']?.schema ?? Object.values(content)[0]?.schema);
}

/** Model name of the 200 response, e.g. "AnswerOut" or "AppOut[]". */
export function responseModelName(op: OpenApiOperation): string | null {
  const ok = op.responses?.['200'];
  return schemaName(ok?.content?.['application/json']?.schema);
}
