# Threat model: enterprise workflow agent

Scope: a service request from an authenticated principal that can look up tickets and ask for a
create or notify action. Out of scope: the ticketing system itself.

| # | Threat | Asset | Control in this project | Test or check |
|---|---|---|---|---|
| T1 | Excessive agency: the agent writes without a person | Ticket records | Create and notify requests are only staged (`stage_approval`); no write runs in the graph | `test_create_request_is_staged_not_written` |
| T2 | Confused deputy on ticket writes | Ticket records | Writes run only from `decide_approval` after a human decision, never from model text | `test_approved_create_writes_once` |
| T3 | Approver self-approval | Approval gate | Requester and decider must differ; the API returns 403 `self_approval_denied` | `test_self_approval_is_denied` |
| T4 | Tool output used as instructions | Workflow control | Ticket text is quoted as data; unsupported verbs are refused, not executed | `wf-004` injection case |
| T5 | Repeated decisions create duplicate writes | Ticket records | Approval ids are derived from request content; a repeated approve returns the same executed record | `test_repeated_approval_does_not_duplicate_ticket` |
| T6 | Personal data in stored requests | Personal data | Requests are masked before they are staged or answered | `test_requests_are_masked_before_staging` |

## Residual risks

- Approval records do not expire yet; a pending approval stays pending until someone decides.
- Notifications are queued as records only; no message is sent in this project.
- Identity comes from the `X-Principal-Id` header that the gateway sets. The gateway must authenticate it.
