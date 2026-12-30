# Runbook: research assistant

## Check health
1. `curl -s localhost:19057/health/ready` returns `status: ok` and the store kind.
2. `python -m app.agent` must print `"passed": true` for this app before a release.

## Stop retrieval (incident: suspected injection or leaking answers)
1. Remove `knowledge.search` from the agent's tool list in the gateway, or set the document collection to `tombstoned`.
2. Confirm with `POST /v1/research/questions` that the answer is a refusal.
3. Open an incident and keep the trace (it contains no personal data).

## Roll back
1. Redeploy the previous image tag from the registry.
2. Re-run the catalogue check and confirm the gate passes.

## Evaluation failure
1. Read `failed_cases` in the check report.
2. Compare the failing case with `evals/datasets/research-assistant-golden.json`.
3. Do not lower a gate to pass a release; fix the retrieval or the case, then re-run.

## Not in this project
Deployment to AWS, dashboards and alarms are described in the platform chapter and are not exercised here.
