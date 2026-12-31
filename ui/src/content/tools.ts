export interface ToolEntry {
  name: string;
  version: string;
  role: string;
  /** Where it is used in this project. */
  used_in: string;
  group: 'Backend' | 'Data' | 'Agent' | 'Test' | 'Runtime' | 'UI';
}

/** Versions come from pyproject.toml (pinned), ui/package.json and ui/node_modules (installed). */
export const TOOLS: ToolEntry[] = [
  { name: 'FastAPI', version: '0.169.0', role: 'HTTP API, typed request and response models, Swagger UI and OpenAPI', used_in: 'app/main.py', group: 'Backend' },
  { name: 'Uvicorn', version: '0.38.0', role: 'ASGI server that runs the API', used_in: 'Dockerfile (CMD)', group: 'Backend' },
  { name: 'Pydantic', version: '2.14.4', role: 'Envelope and API models; validation of request bodies', used_in: 'app/agent.py, app/main.py', group: 'Backend' },
  { name: 'pydantic-settings', version: '2.10.1', role: 'Settings read from REFAPPS_ environment variables', used_in: 'app/config.py', group: 'Backend' },
  { name: 'LangGraph', version: '1.3.6', role: 'StateGraph for the workflow agent, with a human approval gate', used_in: 'app/agent.py: build_workflow_graph', group: 'Agent' },
  { name: 'FastMCP (mcp)', version: '1.30.0', role: 'Model Context Protocol server with four tools; none creates a ticket or an approval', used_in: 'app/mcp_server.py', group: 'Agent' },
  { name: 'psycopg', version: '3.3.11', role: 'PostgreSQL driver for PostgresStore', used_in: 'app/store.py', group: 'Data' },
  { name: 'PostgreSQL 16 with pgvector', version: 'pgvector/pgvector:pg16 image', role: 'Record store in the compose stack. The pgvector extension is present in the image; no embeddings are stored yet.', used_in: 'docker-compose.yml (postgres)', group: 'Data' },
  { name: 'Docker Compose', version: 'Compose specification (no version key)', role: 'Starts the API and PostgreSQL together', used_in: 'docker-compose.yml', group: 'Runtime' },
  { name: 'Python base image', version: 'python:3.12-slim', role: 'Runtime image for the API, non-root user, healthcheck on /health/live', used_in: 'Dockerfile', group: 'Runtime' },
  { name: 'pytest', version: '8.4.1', role: 'Unit test runner (offline)', used_in: 'tests/unit', group: 'Test' },
  { name: 'httpx', version: '0.29.0', role: 'HTTP client used by the FastAPI TestClient in the API tests', used_in: 'tests/unit/conftest.py', group: 'Test' },
  { name: 'pytest-cov', version: '6.2.1', role: 'Line coverage of app/', used_in: 'pytest command (--cov=app)', group: 'Test' },
  { name: 'React', version: '18.3.1', role: 'UI library for the pages and the animated diagrams', used_in: 'ui/src', group: 'UI' },
  { name: 'React Router', version: '7.18.8', role: 'Client-side routes for the menu items', used_in: 'ui/src/App.tsx', group: 'UI' },
  { name: 'Vite', version: '7.3.8', role: 'Dev server, production build and proxy to the API', used_in: 'ui/vite.config.ts', group: 'UI' },
  { name: 'TypeScript', version: '5.9.3', role: 'Type checking for the UI (npm run typecheck)', used_in: 'ui/tsconfig.json', group: 'UI' },
  { name: 'Vitest', version: '3.2.7', role: 'Offline UI tests with coverage', used_in: 'ui/src/**/*.test.tsx', group: 'UI' },
  { name: 'Testing Library', version: '16.3.3', role: 'Renders and queries components in the UI tests', used_in: 'ui/src/**/*.test.tsx', group: 'UI' },
  { name: 'jsdom', version: '31.3.0', role: 'Browser-like DOM for the UI tests', used_in: 'ui/vite.config.ts (test environment)', group: 'UI' },
  { name: 'Node.js', version: 'node:22-alpine', role: 'Builds the UI image', used_in: 'ui/Dockerfile', group: 'UI' },
];
