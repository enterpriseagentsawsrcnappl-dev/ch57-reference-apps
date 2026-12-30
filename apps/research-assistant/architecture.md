# Architecture: research assistant

- **Template:** `research` (plain function-calling loop in `app/agent.py`, `answer_research`).
- **Plan:** split the question on `?` and `;` into at most four sub-questions.
- **Recall:** `knowledge.search` runs once per sub-question through `tools.search_documents`, after the clearance filter.
- **Synthesize:** the model adapter (`app/llm.py`) writes the answer from merged passages; the answer is masked.
- **Verify:** the envelope is validated against `Envelope`; the eval harness checks grounding and tool use.
- **Storage:** documents and tickets live in the record store (`MemoryStore` or `PostgresStore`).

```mermaid
flowchart LR
  Q[Question] --> P[plan: split on ? and ;]
  P --> R[knowledge.search per sub-question]
  R --> F[clearance filter]
  F --> S[synthesize with cited passages]
  S --> M[mask PII]
  M --> E[Envelope answer]
```

AWS target (not built here): Bedrock for synthesis, S3 for document artifacts, Terraform for the stack.
