# Architecture: enterprise knowledge assistant

- **Template:** `knowledge` (plain loop, `answer_knowledge` in `app/agent.py`).
- **Retrieve:** `tools.search_documents` applies the clearance filter first, then scores lines by token overlap
  (the AWS target is pgvector hybrid retrieval with reciprocal rank fusion; not built here).
- **Synthesize:** the model adapter writes from the passages; the answer is masked before it is returned.
- **Respond:** `Envelope` with citations, tool calls and a trace. No personal data appears in the trace.

```mermaid
flowchart LR
  Q[Question with X-Clearance] --> C[clearance filter]
  C --> R[lexical retrieval, min overlap 2]
  R --> S[synthesize]
  S --> M[mask]
  M --> A[Envelope with citations]
```

AWS target (not built here): Bedrock for synthesis, pgvector on Aurora or RDS for embeddings.
