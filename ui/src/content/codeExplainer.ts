export interface CodeFile {
  path: string;
  purpose: string;
  /** Short excerpts copied from the real file. Each one appears verbatim in that file. */
  excerpts: string[];
}

export interface FlowStep {
  title: string;
  detail: string;
  path: string;
  excerpt: string;
}

/** File by file layout. Each excerpt is a line or two taken from the real file. */
export const CODE_FILES: CodeFile[] = [
  {
    path: 'app/config.py',
    purpose: 'Settings from REFAPPS_ environment variables (database URL, model provider, repository root).',
    excerpts: ['model_config = SettingsConfigDict(env_prefix="REFAPPS_", extra="ignore")'],
  },
  {
    path: 'app/store.py',
    purpose: 'Store protocol with MemoryStore (tests and default run) and PostgresStore (compose). Writes are upserts.',
    excerpts: ['def put(self, kind: str, record_id: str, body: dict[str, Any]) -> None: ...'],
  },
  {
    path: 'app/llm.py',
    purpose: 'Model adapter. OfflineModel is deterministic; BedrockModel is an AWS adapter that the unit tests do not exercise.',
    excerpts: ['return " ".join(f"{hit[\'text\']} (source: {hit[\'source\']})" for hit in hits)'],
  },
  {
    path: 'app/tools.py',
    purpose: 'Plain-Python tools: retrieval, masking, ticket lookup, approvals and artifact checks. The only place with side effects.',
    excerpts: ['allowed = CLEARANCE_ACCESS.get(clearance, frozenset())', 'if decider == record["requester"]:'],
  },
  {
    path: 'app/agent.py',
    purpose: 'The three agents (research, knowledge, workflow), the Envelope contract, the evaluation runner and the catalogue check.',
    excerpts: [
      'parts = [p.strip() for p in re.split(r"[?;]", question) if p.strip()]',
      'graph.add_conditional_edges("classify", route, {"stage": "stage", "answer": "answer"})',
    ],
  },
  {
    path: 'app/mcp_server.py',
    purpose: 'FastMCP server with four tools. It calls the same tools.py functions as the REST routes.',
    excerpts: ['@mcp.tool(name="knowledge.search")'],
  },
  {
    path: 'app/main.py',
    purpose: 'FastAPI app. Every route has tags, a summary and typed models. Headers set the principal and the clearance.',
    excerpts: ['def get_clearance(x_clearance: str | None = Header(default=None)) -> str:', '@app.post("/v1/checks", response_model=CheckOut, tags=["catalogue"],'],
  },
  {
    path: 'catalog/apps.json',
    purpose: 'Data: the three apps, their templates, evaluation suite names and artifact paths.',
    excerpts: ['"template": "research",'],
  },
  {
    path: 'tests/unit/',
    purpose: 'Offline pytest suite: tools, agent paths, masking, API, MCP and evaluation gates.',
    excerpts: ['def test_check_fails_when_an_artifact_is_removed'],
  },
];

/** The request flow of the research and workflow endpoints and the catalogue check, in order. */
export const FLOW_STEPS: FlowStep[] = [
  {
    title: 'Route receives the request',
    detail: 'The route checks the header. A missing X-Clearance or X-Principal-Id returns 401 before any work starts.',
    path: 'app/main.py',
    excerpt: 'raise HTTPException(status_code=401, detail={"code": "unauthenticated", "message": "X-Clearance header is required"})',
  },
  {
    title: 'Agent plans and retrieves',
    detail: 'The research agent splits the question into at most four parts and searches once per part. Clearance is applied inside search_documents.',
    path: 'app/agent.py',
    excerpt: 'for hit in tools.search_documents(store, sub, clearance):',
  },
  {
    title: 'Refuse or synthesize',
    detail: 'With no approved passage the agent returns refused true. Otherwise the model joins the passages and the answer is masked.',
    path: 'app/agent.py',
    excerpt: 'return _refusal(tool_calls, trace + ["refused: no approved passage matched"])',
  },
  {
    title: 'Workflow gate',
    detail: 'The LangGraph graph looks up tickets, classifies the request and routes create or notify to the stage node. Only decide_approval writes a ticket.',
    path: 'app/tools.py',
    excerpt: 'record["status"] = "executed"',
  },
  {
    title: 'Catalogue check',
    detail: 'The check reads each artifact, runs each evaluation suite against its gate and stores the report under the key "latest".',
    path: 'app/agent.py',
    excerpt: 'evaluation = run_suite(suite, model)',
  },
];
