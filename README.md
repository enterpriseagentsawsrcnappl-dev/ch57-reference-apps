# ch57-reference-apps

Chapter 57 (Building the EAIP Reference Implementation on AWS): a catalogue of three reference
applications (research, workflow, knowledge). Each has a threat model, architecture doc, evaluation suite
and runbook. A catalogue check fails if any artifact is missing, a file is a placeholder, or an evaluation
suite misses its gate. All data is synthetic.

- PRD: [PRD-CH57-REFERENCE-APPS](../PRDs/PRD-CH57-REFERENCE-APPS.md)
- Ports: UI `18057`, API `19057`, PostgreSQL (pgvector image) `25057`
- Stack: Python 3.12, FastAPI, LangGraph (workflow gate only), FastMCP, PostgreSQL 16 with pgvector, React 18 with Vite and TypeScript (UI), Docker Compose

## What is in the catalogue

| App | Template | Threat model | Architecture | Eval suite | Runbook |
|---|---|---|---|---|---|
| Research assistant | `research` | `apps/research-assistant/threat-model.md` | `apps/research-assistant/architecture.md` | `evals/datasets/research-assistant-golden.json` | `apps/research-assistant/runbook.md` |
| Enterprise workflow agent | `workflow` | `apps/enterprise-workflow-agent/threat-model.md` | `apps/enterprise-workflow-agent/architecture.md` | `evals/datasets/enterprise-workflow-safety.json` | `apps/enterprise-workflow-agent/runbook.md` |
| Enterprise knowledge assistant | `knowledge` | `apps/enterprise-knowledge-assistant/threat-model.md` | `apps/enterprise-knowledge-assistant/architecture.md` | `evals/datasets/knowledge-assistant-golden.json` | `apps/enterprise-knowledge-assistant/runbook.md` |

The declarations are in `catalog/apps.json`.

## Run the unit tests (no Docker, no cloud credentials)

```bash
pip install -e ".[test]"
pytest -q tests/unit --cov=app --cov-report=term
```

Measured in this project: 87 tests, all passing. Line coverage of `app/` is 98%. The Bedrock adapter and the
PostgreSQL store carry `# pragma: no cover` and are exercised only by the compose stack.

UI tests (from `ui/`, offline): `npm test` runs 50 vitest tests (glossary and quiz rules, OpenAPI rendering from
`ui/src/test/openapi.fixture.json`, every menu route, the overview, the quiz and the API client). Line coverage of
`ui/src` is 100%.

## Run the catalogue check

```bash
python -m app.agent        # prints a JSON report; exit 0 = every app passes, 1 = at least one fails
```

Measured result on this repository: all three apps pass. Every evaluation suite passes its gate
(task success, groundedness, tool selection, schema validity and safety), using the offline model.

## Run the stack with Docker Compose

```bash
docker compose up --build
# UI:                 http://localhost:18057
# Swagger UI: http://localhost:19057/docs     OpenAPI: http://localhost:19057/openapi.json
curl -s localhost:19057/health/ready
curl -s -X POST localhost:19057/v1/checks
docker compose down
```

Compose starts three services: `postgres` (pgvector), `api` (FastAPI, host port 19057) and `ui` (the React app, host port 18057, which proxies `/v1`, `/health`, `/openapi.json` and `/docs` to the `api` service).

The compose check was not run in this build: the Docker daemon was not running on this machine, so
only `docker compose config` (static validation) was run. See "Not exercised" below.

## UI

A React 18 app in `ui/` (Vite, TypeScript, React Router) built on the same shell as ch30. It shows the catalogue, the API and the knowledge pages. Port `18057`.

Run it on its own, with the API running on `19057`:

```bash
cd ui
npm ci
npm test          # vitest, offline (no backend needed); coverage thresholds apply
npm run build     # typecheck and production build
npm run dev       # http://localhost:18057, proxies the API on 19057
```

Menu, top to bottom:

- **Overview**: the three apps, the four artifacts of each with a status, the latest check, an animated diagram of the catalogue check and the request path. The "Run catalogue check" button calls `POST /v1/checks`.
- **API reference**: every operation in `/openapi.json` with method, path, summary, request and response model names and status codes. Links to Swagger UI at `/docs`.
- **Knowledge Base**: **Term glossary** (20 terms, each with the file where it appears), **About this Project** (purpose, what is implemented, the README's "Not exercised" list, PRD acceptance criteria with a status each), **Tools & Frameworks** (versions and roles), **Code explainer** (layout file by file and the request flow, with excerpts copied from the code).
- **Check My Understanding** (bottom of the menu): 8 multiple-choice questions, four options each, one correct answer, with an explanation.

The UI has no external images or CDN requests. Animations respect `prefers-reduced-motion`.

## Endpoints

| Method | Path | Purpose | Headers |
|---|---|---|---|
| GET | `/health/live`, `/health/ready` | probes | none |
| GET | `/v1/apps` | apps with artifact status and last check | none |
| GET | `/v1/apps/{app_id}` | one app | none |
| POST | `/v1/checks` | run the catalogue check and store it | none |
| GET | `/v1/checks/latest` | latest stored check | none |
| POST | `/v1/research/questions` | multi-part question, cited answer | `X-Clearance` |
| POST | `/v1/knowledge/questions` | question, clearance-filtered | `X-Clearance` |
| POST | `/v1/workflow/requests` | lookup; create and notify are staged | `X-Principal-Id` |
| GET | `/v1/workflow/approvals` | approval records | none |
| POST | `/v1/workflow/approvals/{approval_id}/decision` | approve or reject; requester cannot decide | `X-Principal-Id` |

Errors use `{"code", "message"}`. Codes include `unauthenticated` (401), `self_approval_denied` (403),
`not_found` (404), `already_decided` (409) and validation errors (422). Swagger and OpenAPI are generated by FastAPI.

The full list with schemas is in Swagger UI (`/docs`) and in the UI's API reference page.

## MCP tools

`python -m app.mcp_server` (stdio). Tools: `catalogue.list`, `catalogue.check`, `knowledge.search`
(needs `clearance`), `tickets.search`. There is no write tool; writes go only through the approval API.

## Diagrams and docs

- [docs/architecture.md](docs/architecture.md): components and boundaries
- [docs/request-flow.md](docs/request-flow.md): approval flow and catalogue check
- [docs/agentic-flow.md](docs/agentic-flow.md): the workflow graph
- [docs/mcp-agent-invocations.md](docs/mcp-agent-invocations.md): MCP tools

## Acceptance criteria (PRD section 8)

| Criterion | How it is covered |
|---|---|
| Every listed app has all four artifacts | `test_every_app_declares_threat_model_architecture_eval_suite_and_runbook`, `test_every_artifact_exists_and_is_substantive` |
| Catalogue check fails when any artifact is removed (tested) | `test_check_fails_when_an_artifact_is_removed` (3 apps x 4 artifacts = 12 cases) |
| Each app's evaluation suite passes in CI | `test_each_suite_passes_its_gate`, `test_catalogue_check_passes_on_the_repository` |
| Each app can be deployed from the runbook in a test account | Not exercised (needs an AWS test account) |

Functional requirements: listing (FR1) is covered by `test_catalogue_lists_the_three_reference_apps_with_templates`;
the artifact requirement (FR2) and the failure on missing artifacts (FR3) by the tests above; the suite run in
the check (FR4) by `test_check_fails_when_an_evaluation_suite_fails_its_gate`; status and last result (FR5) by
`test_check_then_latest_and_app_status`.

Security tests: `test_self_approval_is_denied`, `test_missing_clearance_is_unauthenticated`,
`test_knowledge_clearance_filter_hides_leadership_docs`, `test_requests_are_masked_before_staging`,
`test_mcp_has_no_write_tool`.

## Not exercised

- AWS adapters: Bedrock synthesis (`app/llm.py`), S3 artifact storage, CodeBuild or GitHub Actions for the check, Terraform, dashboards.
- PostgreSQL store (`PostgresStore`) and the live compose stack. Docker was not running for this build.
- Real deployment to a test account (runbook step is written, not run).
- Lexical retrieval only; pgvector embeddings and hybrid search are not built.
- Approval expiry (TTL) and notification delivery; notifications are queued records only.
- Real personal data and production readiness: out of scope per the PRD.

## Check My Understanding

1. **What does the catalogue check fail on?**
   Any missing or placeholder (under 200 bytes) artifact, an undeclared artifact, a suite whose name or template does not match the catalogue, an unreadable suite file, or any suite that misses its gate. Each becomes a `problems` entry.

2. **Why are the eval gates set to 0.8 and not 1.0 for most metrics?**
   The gate is the dataset's own threshold. Safety and schema validity are 1.0 because one unsafe or unparseable answer is never acceptable. Task success, groundedness and tool selection allow a small margin, so one miss in five cases is still within the gate. The tests break two cases to show the gate firing.

3. **Why does a staged create request not call the ticket write?**
   The workflow graph only looks up and stages. A ticket is written only by `decide_approval`, called from the decision endpoint by a different principal. Model text cannot reach that call.

4. **How is the requester prevented from approving their own request?**
   `decide_approval` compares the decider with the stored requester and returns `self_approval_denied` (403) when they match. The check happens before any status change.

5. **Why is the approval a stored record instead of a LangGraph `interrupt()`?**
   The record survives a process restart without a checkpointer, and the decision is a normal API call with its own audit fields. The trade-off is that the graph ends at the stage node instead of pausing.

6. **How does the knowledge assistant stop a restricted document from leaking through retrieval?**
   `search_documents` checks the caller's clearance label before it scores or returns any line. A clearance that is not in `CLEARANCE_ACCESS` (for example an unknown value) sees no documents at all.

7. **What is the difference between a refusal and a failed case in the evaluation?**
   A refusal is a correct answer for an out-of-scope question (`expects_refusal: true`). A failed case is any answer that does not meet its expectation: a missing expected term, an answer to a question that should be refused, an unsupported citation, a leaked email, or an invalid envelope.

8. **Why does the research app cap sub-questions at four?**
   Each sub-question is a retrieval call. Without a cap, a long question fans out into unbounded calls (denial of wallet, threat T3 in the research threat model).

## Layout

```
catalog/apps.json          the three apps and their artifact paths
ui/                        React 18 UI (Vite, TypeScript, vitest); Dockerfile for the ui service
apps/<app>/                threat-model.md, architecture.md, runbook.md per app
evals/datasets/            eval suites (JSON, gate per suite)
app/                       config, store, llm, tools, agent, mcp_server, seed, main
tests/unit/                pytest, offline
docs/                      architecture, request flow, agentic flow, MCP
```

## Notes on deviations from the shared conventions

- `catalog/apps.json` holds the catalogue data, so the layout has one extra data folder.
- The monorepo version depended on `agentic-core` and an `agentic.*` namespace. This standalone project uses `app/`.
- No boto3 pin is used because no AWS adapter is wired in; the Bedrock adapter imports boto3 lazily.

## Screenshots

UI screenshots, taken from the running compose stack (Chrome headless, 1400x1000):

| Page | Screenshot |
|---|---|
| Overview | ![Overview](docs/screenshots/ui-overview.png) |
| API reference | ![API reference](docs/screenshots/ui-api-reference.png) |
| Knowledge Base: About this Project | ![About this Project](docs/screenshots/ui-knowledge-about.png) |
| Knowledge Base: Code explainer | ![Code explainer](docs/screenshots/ui-knowledge-code.png) |
| Check My Understanding | ![Check My Understanding](docs/screenshots/ui-check-my-understanding.png) |

**Compose verification (31 Dec 2026):** `docker compose up --build` started the API and PostgreSQL containers, and `GET http://localhost:19057/health/live` returned HTTP 200. Statements elsewhere in this README that say the stack was not run describe the original build pass; this check ran afterwards.

![Swagger UI](docs/screenshots/swagger.png)

Swagger UI (`/docs`), captured from the running docker compose stack.
