# Agentic flow

Only the workflow app is a graph. Research and knowledge are plain loops with fixed steps.

```mermaid
stateDiagram-v2
  state "lookup tickets (read only)" as Lookup
  state "classify action" as Classify
  state "stage for approval" as Stage
  state "answer read only" as Answer
  [*] --> Lookup
  Lookup --> Classify
  Classify --> Stage: create or notify
  Classify --> Answer: lookup or unsupported verb
  Stage --> [*]: approval_id returned
  Answer --> [*]: answer returned
```

Research: plan (at most four sub-questions) -> recall per sub-question -> synthesize -> validate envelope.
Knowledge: clearance filter -> retrieve -> synthesize -> mask -> validate envelope.
