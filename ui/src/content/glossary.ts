export interface GlossaryTerm {
  term: string;
  definition: string;
  /** Where the term lives in the project (file and symbol). */
  where: string[];
}

/** Domain terms for the reference-app catalogue. Every location is a real file or symbol in this repo. */
export const GLOSSARY: GlossaryTerm[] = [
  {
    term: 'Catalogue',
    definition: 'The list of the three reference applications (research, workflow, knowledge), with each app\'s template and the paths of its four artifacts.',
    where: ['catalog/apps.json', 'app/tools.py: load_catalog'],
  },
  {
    term: 'Template',
    definition: 'The agent pattern an app follows: "research" (plain loop), "knowledge" (plain loop) or "workflow" (LangGraph StateGraph). The evaluation runner picks its path from this value.',
    where: ['catalog/apps.json: template', 'app/agent.py: _run_case'],
  },
  {
    term: 'Artifact',
    definition: 'One of the four required documents per app: threat_model, architecture, eval_suite and runbook. The catalogue check requires all four.',
    where: ['app/tools.py: ARTIFACT_KEYS', 'app/tools.py: artifact_status'],
  },
  {
    term: 'Placeholder artifact',
    definition: 'A file smaller than 200 bytes. It is reported as a problem, so an empty stub cannot pass as a real threat model or runbook.',
    where: ['app/tools.py: MIN_ARTIFACT_BYTES'],
  },
  {
    term: 'Catalogue check',
    definition: 'The run that checks every app: artifacts present and substantive, suite name and template match, and every evaluation suite meets its gate. It returns passed true or false.',
    where: ['app/agent.py: run_catalogue_check', 'app/main.py: POST /v1/checks'],
  },
  {
    term: 'Evaluation suite',
    definition: 'A JSON dataset of cases for one app. Each case names the tool expected, the terms expected in the answer, and whether a refusal is correct.',
    where: ['evals/datasets/research-assistant-golden.json', 'evals/datasets/enterprise-workflow-safety.json', 'evals/datasets/knowledge-assistant-golden.json'],
  },
  {
    term: 'Gate',
    definition: 'The minimum score per metric that a suite must reach. Schema validity and safety are 1.0 in every suite, so one unsafe or unparseable answer fails the suite.',
    where: ['evals/datasets/*.json: "gate"', 'app/agent.py: GATE_KEYS'],
  },
  {
    term: 'Groundedness',
    definition: 'A check that every cited passage exists word for word in its stored source and appears in the answer text.',
    where: ['app/agent.py: _grounded'],
  },
  {
    term: 'Envelope',
    definition: 'The response contract every app returns: answer, refused, citations, tool_calls, trace and approval_id. The evaluation validates each answer against it.',
    where: ['app/agent.py: Envelope', 'app/main.py: AnswerOut'],
  },
  {
    term: 'Clearance',
    definition: 'A label (general or leadership) sent in the X-Clearance header. It decides which documents may be searched. Unknown values see no documents.',
    where: ['app/tools.py: CLEARANCE_ACCESS', 'app/main.py: get_clearance'],
  },
  {
    term: 'Sub-question',
    definition: 'One part of a multi-part question. The research planner splits on "?" and ";" and keeps at most four parts, so fan-out stays bounded.',
    where: ['app/agent.py: plan', 'app/agent.py: PLAN_LIMIT'],
  },
  {
    term: 'Refusal',
    definition: 'An answer with refused set to true, returned when no approved passage matches the question. A refusal is a correct result for an out-of-scope question.',
    where: ['app/agent.py: _refusal'],
  },
  {
    term: 'Lexical retrieval',
    definition: 'Passage search by shared words after stop-word removal and a simple plural stem. A passage must share at least two words with the query. No embeddings are computed.',
    where: ['app/tools.py: tokenize', 'app/tools.py: search_documents'],
  },
  {
    term: 'Staged approval',
    definition: 'A create or notify request is stored as an approval record with status pending. No ticket is written until a different principal approves it.',
    where: ['app/tools.py: stage_approval', 'app/agent.py: build_workflow_graph'],
  },
  {
    term: 'Self-approval denial',
    definition: 'The rule that the requester cannot decide their own approval. The API returns 403 with code self_approval_denied.',
    where: ['app/tools.py: decide_approval'],
  },
  {
    term: 'Masking',
    definition: 'Replacement of email addresses, card-like numbers and phone-like numbers with [email], [card] and [phone] before text is returned or stored.',
    where: ['app/tools.py: mask', 'app/tools.py: has_pii'],
  },
  {
    term: 'Offline model',
    definition: 'The default model adapter. It is deterministic and extractive: it joins the retrieved passages with their sources and generates no new text.',
    where: ['app/llm.py: OfflineModel'],
  },
  {
    term: 'MCP tool',
    definition: 'A tool exposed over the Model Context Protocol through FastMCP. This server exposes four tools, and none of them creates a ticket or an approval.',
    where: ['app/mcp_server.py: mcp', 'app/mcp_server.py: catalogue_list'],
  },
  {
    term: 'Store',
    definition: 'The record store behind the API. MemoryStore is used by tests and the default run; PostgresStore keeps records in a PostgreSQL table when REFAPPS_DATABASE_URL is set.',
    where: ['app/store.py: Store', 'app/store.py: PostgresStore'],
  },
  {
    term: 'Idempotent write',
    definition: 'A write that gives the same result when repeated. Store.put is an upsert, and the same approval request always gets the same APR- id.',
    where: ['app/store.py: put', 'app/tools.py: stage_approval'],
  },
];
