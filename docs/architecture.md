# Architecture: reference application catalogue

Three reference apps (research, workflow, knowledge) are listed in `catalog/apps.json`. Each entry names
its template and four artifacts: threat model, architecture, evaluation suite and runbook. The catalogue
check reads those artifacts, runs every evaluation suite against its gate, and fails if anything is missing.

```mermaid
flowchart TD
  Catalog["catalog/apps.json: three app records"] --> Check["catalogue check: app/agent.py run_catalogue_check"]
  Check --> Artifacts["artifact_status: threat model, architecture, runbook present and substantive"]
  Check --> Suites["evals/datasets: eval suite JSON"]
  Suites --> Harness["run_suite: task, grounding, tool use, schema, safety gates"]
  Harness --> Apps["app runtimes: research, knowledge (loop), workflow (LangGraph)"]
  Apps --> Store[("record store: MemoryStore or PostgresStore")]
  Check --> Report["check report: pass or fail with problems"]
  Report --> Store
  API["FastAPI /docs"] --> Check
  API --> Apps
  MCP["FastMCP tools"] --> Apps
```

## Components

| Module | Role |
|---|---|
| `app/config.py` | Settings (`REFAPPS_` prefix), repo root for catalogue files |
| `app/store.py` | Record store protocol; idempotent upserts; memory and pgvector-image PostgreSQL |
| `app/llm.py` | Deterministic offline synthesizer; Bedrock adapter (not exercised) |
| `app/tools.py` | Retrieval with clearance filter, masking, ticket lookup, approvals, artifact checks |
| `app/agent.py` | Three apps, the eval harness and the catalogue check (`python -m app.agent`) |
| `app/mcp_server.py` | MCP tools over the same functions as the REST routes |
| `app/seed.py` | Synthetic documents and tickets only |
| `app/main.py` | FastAPI routes with tags, summaries and typed models |

## Boundaries

- Scope (clearance, principal) comes from gateway headers, never from the request body or model output.
- Writes exist only behind the approval gate, and only run from the decision endpoint.
- The check never treats a failure as success: a missing file, a failed gate or an unreadable suite fails the app.

AWS targets named in the PRD (Terraform, S3 artifact storage, CodeBuild or GitHub Actions for the check)
are not built here. Local tests need no cloud credentials.
