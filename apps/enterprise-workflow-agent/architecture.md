# Architecture: enterprise workflow agent

- **Template:** `workflow`. The LangGraph `StateGraph` in `app/agent.py` (`build_workflow_graph`).
- **Nodes:** `lookup` (`tickets.search`) -> `classify` -> either `stage` (approval gate) or `answer` (read-only).
- **Gate:** a staged request is a record with status `pending`. A human decision through
  `POST /v1/workflow/approvals/{id}/decision` executes the write once. The gate is a stored record rather than a
  graph `interrupt()`, so it survives restarts without a checkpointer.
- **Policy:** only `create` and `notify` may be staged. Other verbs (delete, close, update, escalate) are refused.

```mermaid
stateDiagram-v2
  [*] --> lookup
  lookup --> classify
  classify --> stage: create or notify
  classify --> answer: lookup or unsupported verb
  stage --> pending
  pending --> executed: different principal approves
  pending --> rejected: decision reject
  answer --> [*]
  executed --> [*]
  rejected --> [*]
```

AWS target (not built here): EventBridge for approval events, DynamoDB or PostgreSQL for checkpoints, OPA-style policy on each call.
