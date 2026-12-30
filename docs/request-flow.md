# Request flow

Two flows: a workflow request that needs approval, and the catalogue check.

## Workflow request with approval

```mermaid
sequenceDiagram
  participant C as "Client via gateway"
  participant A as "FastAPI /v1/workflow/requests"
  participant G as "LangGraph workflow"
  participant S as "Record store"
  participant D as "Approver via gateway"
  C->>A: POST request with X-Principal-Id
  A->>G: invoke with requester and text
  G->>S: lookup tickets (read only)
  G->>G: classify action
  alt create or notify
    G->>S: put approval status pending (masked text)
    G-->>A: answer staged, approval_id
  else lookup or unsupported verb
    G-->>A: read-only answer
  end
  A-->>C: WorkflowOut
  D->>A: POST decision approve with another principal
  A->>S: check requester differs, status pending
  A->>S: create ticket once, status executed
  A-->>D: ApprovalOut with ticket_id
```

## Catalogue check

```mermaid
sequenceDiagram
  participant C as "Caller: POST /v1/checks, python -m app.agent, or MCP catalogue.check"
  participant K as "run_catalogue_check"
  participant F as "Repository files"
  participant H as "run_suite"
  participant S as "Record store"
  C->>K: run
  loop each app in catalog/apps.json
    K->>F: artifacts exist and are at least 200 bytes
    K->>F: read eval suite JSON
    K->>H: run every case on a fresh seeded store
    H-->>K: metrics and gate result
  end
  K-->>C: report, passed only if every app passes
  C->>S: store latest report (POST /v1/checks)
```
