import { describe, expect, it } from 'vitest';
import openapi from '../test/openapi.fixture.json';
import type { OpenApiDocument } from '../api/types';
import { filterOperations, flattenOperations, groupByTag, requestModelName, responseModelName } from './openapi';

const doc = openapi as OpenApiDocument;
const ops = flattenOperations(doc);

describe('OpenAPI helpers', () => {
  it('flattens every operation of the real API (11, including the two health probes)', () => {
    expect(ops).toHaveLength(11);
    const pairs = ops.map((o) => `${o.method} ${o.path}`);
    expect(pairs).toContain('POST /v1/checks');
    expect(pairs).toContain('POST /v1/workflow/approvals/{approval_id}/decision');
    expect(pairs).toContain('GET /v1/apps/{app_id}');
  });

  it('groups by tag in first-seen order', () => {
    const groups = groupByTag(ops);
    expect(groups.map(([t]) => t)).toEqual(['health', 'catalogue', 'research', 'knowledge', 'workflow']);
  });

  it('filters by method, path, summary or tag, case-insensitively', () => {
    expect(filterOperations(ops, '  ')).toHaveLength(11);
    expect(filterOperations(ops, 'post').every((o) => o.method === 'POST')).toBe(true);
    expect(filterOperations(ops, 'APPROVAL').length).toBeGreaterThan(0);
    expect(filterOperations(ops, 'no-such-thing')).toHaveLength(0);
  });

  it('names the request and response models', () => {
    const research = ops.find((o) => o.path === '/v1/research/questions')!;
    expect(requestModelName(research.op)).toBe('QuestionIn');
    expect(responseModelName(research.op)).toBe('AnswerOut');
    const list = ops.find((o) => o.path === '/v1/apps')!;
    expect(responseModelName(list.op)).toBe('AppOut[]');
    const checks = ops.find((o) => o.path === '/v1/checks')!;
    expect(requestModelName(checks.op)).toBeNull();
  });

  it('returns null for missing bodies and responses', () => {
    expect(requestModelName({})).toBeNull();
    expect(responseModelName({})).toBeNull();
    expect(requestModelName({ requestBody: { content: { 'text/plain': { schema: { type: 'string' } } } } })).toBe('string');
    expect(responseModelName({ responses: { '200': { content: { 'application/json': { schema: { type: 'object' } } } } } })).toBe('object');
  });

  it('handles a document with no paths', () => {
    expect(flattenOperations({})).toEqual([]);
  });
});
