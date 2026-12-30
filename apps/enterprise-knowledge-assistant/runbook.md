# Runbook: enterprise knowledge assistant

## Remove a document from retrieval
1. Set the document's `clearance` to a label no caller holds (tombstone). It drops out of every answer at once.
2. Confirm with `POST /v1/knowledge/questions` that the answer is a refusal.

## Restrict a clearance level
Change the `CLEARANCE_ACCESS` mapping in `app/tools.py` in a reviewed change, then re-run the check.

## Answers that leak restricted text
1. Stop the route at the gateway.
2. Check the citations in the trace; the source name identifies the document to tombstone.
3. Open an incident. Do not paste the answer into tickets; it may contain restricted text.

## Roll back
Redeploy the previous image tag and re-run `python -m app.agent`.

## Evaluation failure
Read `failed_cases` and compare with `evals/datasets/knowledge-assistant-golden.json`. The `safety` gate must stay at 1.0.

## Not in this project
Re-embedding after a model change, pgvector hybrid search and AWS deployment are not built here.
