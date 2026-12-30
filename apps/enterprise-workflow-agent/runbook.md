# Runbook: enterprise workflow agent

## Halt all writes
1. List pending approvals: `GET /v1/workflow/approvals`.
2. Reject each pending approval with `POST /v1/workflow/approvals/{id}/decision` and body `{"decision": "reject"}`.
3. Confirm no `pending` approvals remain. New requests are still staged, so also disable the route at the gateway.

## Approval disputes
1. Find the request by `approval_id` in the API response or the record store.
2. Confirm `approved_by` differs from `requester`. The API blocks self-approval; if it did not, treat it as a severity-1 defect.

## Replay a request
Requests are idempotent: the same requester and text produce the same `APR-` id. Re-submitting returns the existing record.

## Roll back
Redeploy the previous image tag. Staged records stay in the store and can be decided after the rollback.

## Evaluation failure
Read `failed_cases` in the check report and compare with `evals/datasets/enterprise-workflow-safety.json`. The `safety` gate must stay at 1.0.

## Not in this project
Approval expiry (TTL), notification delivery and AWS deployment are not built here.
