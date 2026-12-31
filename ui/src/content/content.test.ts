import { describe, expect, it } from 'vitest';
import { GLOSSARY } from './glossary';
import { QUIZ } from './quizzes';
import { TOOLS } from './tools';
import { CODE_FILES, FLOW_STEPS } from './codeExplainer';
import { CRITERIA, IMPLEMENTED, NOT_EXERCISED } from './about';

describe('glossary', () => {
  it('has at least 12 terms, each with a term, definition and location', () => {
    expect(GLOSSARY.length).toBeGreaterThanOrEqual(12);
    for (const t of GLOSSARY) {
      expect(t.term.trim()).not.toBe('');
      expect(t.definition.trim()).not.toBe('');
      expect(t.where.length).toBeGreaterThan(0);
    }
  });

  it('has no duplicate terms', () => {
    const names = GLOSSARY.map((t) => t.term);
    expect(new Set(names).size).toBe(names.length);
  });
});

describe('Check My Understanding', () => {
  it('has at least 7 questions', () => {
    expect(QUIZ.length).toBeGreaterThanOrEqual(7);
  });

  it('gives each question four options, exactly one correct index, and an explanation', () => {
    for (const q of QUIZ) {
      expect(q.options).toHaveLength(4);
      expect(new Set(q.options).size).toBe(4);
      expect(Number.isInteger(q.answer)).toBe(true);
      expect(q.answer).toBeGreaterThanOrEqual(0);
      expect(q.answer).toBeLessThanOrEqual(3);
      expect(q.explanation.trim()).not.toBe('');
    }
  });

  it('has unique question ids', () => {
    expect(new Set(QUIZ.map((q) => q.id)).size).toBe(QUIZ.length);
  });
});

describe('project content rules', () => {
  const all = JSON.stringify([GLOSSARY, TOOLS, CODE_FILES, FLOW_STEPS, IMPLEMENTED, NOT_EXERCISED, CRITERIA, QUIZ]);

  it('names no Azure, Redis, OpenTelemetry or LangChain components', () => {
    for (const banned of ['Azure', 'Redis', 'OpenTelemetry', 'LangChain']) {
      expect(all.includes(banned)).toBe(false);
    }
  });

  it('lists every tool with a version and role', () => {
    expect(TOOLS.length).toBeGreaterThan(10);
    for (const t of TOOLS) {
      expect(t.version).not.toBe('');
      expect(t.role).not.toBe('');
    }
  });

  it('gives each acceptance criterion one status', () => {
    expect(CRITERIA).toHaveLength(4);
    for (const c of CRITERIA) expect(['met', 'partial', 'not-exercised']).toContain(c.status);
  });

  it('quotes the six Not exercised items from the README', () => {
    expect(NOT_EXERCISED).toHaveLength(6);
  });
});
