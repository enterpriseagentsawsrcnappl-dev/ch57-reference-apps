# EAIP OPA authorization bundle

Rego policies for the task API, the worker, human approvals and the reviewer inbox.
Each package answers one question at `/v1/data/<package path>/allow`.

| Package | Path queried | Actions |
| --- | --- | --- |
| `eaip.worker` | `/v1/data/eaip/worker/allow` | `tool:execute` (worker, immediately before a side effect) |
| `eaip.task` | `/v1/data/eaip/task/allow` | `task:create`, `task:read` |
| `eaip.approval` | `/v1/data/eaip/approval/allow` | `approval:approve`, `approval:revoke`, `approval:read` |
| `eaip.inbox` | `/v1/data/eaip/inbox/allow` | `approval:inbox:list`, `approval:inbox:read`, `approval:inbox:count` |

## Decision shape

Every package returns the same object at `allow`:

```json
{"result": {"allow": true, "reason": "tool_execute_permitted", "decision_id": "<uuid>"}}
```

`allow` is always a boolean. The default is `{"allow": false, "reason": "default_deny"}`, so an
unknown action, a missing field or an undefined data document denies. `decision_id` is generated
per evaluation with `uuid.rfc4122`, because OPA does not add one to Data API responses by default.

## Input contract

All packages take the same typed input. Callers must derive `principal` from the verified OIDC
token and `resource` from trusted records, never from model output or untrusted request bodies.

```json
{
  "principal": {"tenant_id": "tenant-a", "subject": "user-1"},
  "action": "task:read",
  "resource": {"tenant_id": "tenant-a", "requested_task_id": "task-1", "task_id": "task-1"}
}
```

Rules enforced:

- Tenant and subject must be non-empty on `tool:execute`, approval and inbox decisions.
- `tool:execute` requires `resource.requester == principal.subject` and a non-empty `task_id`.
- `task:create` requires `resource.requester == principal.subject`. `task:read` requires the
  record's `task_id` to equal the `requested_task_id` (rebinding to another task is denied).
- Approve and revoke deny when `resource.requester == principal.subject` (approver isolation).
- Approve and revoke require `resource.policy_revision == data.eaip.policy_revision`
  (policy-revision check). A missing revision in data fails closed.
- Inbox actions require `resource.recipient == principal.subject` and membership in
  `data.eaip.inbox_readers`. Inbox access never grants approval authority.

## Data documents

`data.json` ships empty mappings, so nothing is authorized by default:

- `data.eaip.approvers`: tenant ID to reviewer subjects.
- `data.eaip.inbox_readers`: tenant ID to reader subjects.
- `data.eaip.policy_revision`: the active revision. The release process must set it; it is not defined here.

## Tests and verification

```sh
opa test policy -v          # 33 Rego tests, *_test.rego files
opa fmt -l policy           # prints nothing when formatting is clean
python implementation/python/part-12/verify_opa_authorization.py --policy-dir policy
```

`verify_opa_authorization.py` fails closed when the pinned OPA 1.23.0 is absent.

## What the tests do not prove

These tests evaluate the policy in isolation. They do not show that the API or worker calls OPA
for every protected operation, that OPA is reachable with its timeouts, or that the bundle is the
one deployed. Those need integration tests in the target environment. Policy revisions should be
versioned, reviewed and promoted through the same release process as application code.
