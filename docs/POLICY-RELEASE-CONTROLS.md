# Policy release controls

OPA policy is a versioned production artifact, not editable runtime configuration.

## Controls

1. **Deterministic packaging.** Build the policy bundle from a clean checkout with a fixed OPA version. The same source must produce the same bundle bytes.
2. **Strict compilation.** Compile with strict mode. Warnings about unused or unsafe code block a release.
3. **Schema compatibility.** Inputs and outputs must match the versioned schemas in `contracts/json-schema/`. A breaking change needs a new policy revision.
4. **Signed immutable digests.** Each release is identified by the bundle digest and signed before distribution. Environments deploy by digest, never by a mutable tag.
5. **Tests.** `python implementation/python/part-12/verify_opa_authorization.py` runs the policy tests and fails closed when the pinned OPA CLI is absent. Required cases include tenant mismatch, requester mismatch, policy-revision mismatch, approver isolation and inbox-reader isolation.
6. **Shadow simulation.** Run the candidate revision beside the active one on recorded decisions. Investigate every difference before promotion.
7. **Controlled promotion.** Promotion needs a reviewer other than the author and a change reference. The release record binds the policy digest, test output and the shadow report.
8. **Replica convergence.** After promotion, confirm every OPA replica reports the same revision before traffic depends on it.
9. **Rollback.** Rollback is an audited promotion of a previously approved immutable revision. Do not edit the active bundle in place.

## Authorization inputs

- Tenant and subject must be non-empty on tool execution, approval and reviewer-inbox decisions.
- The application derives the principal from a validated OIDC token. It must never accept tenant or role claims from model-generated arguments or untrusted bodies.
- Worker re-authorization happens immediately before side effects. An API-time allow is not transferable to execution.

## Privileged approvals

An approval is a record, not a boolean. It binds tenant, requester, task, tool name, canonical argument digest, policy revision, expiry, nonce hash and lifecycle state.

- States: `PENDING` to `APPROVED` to `CONSUMED`, with `REVOKED` as a terminal alternative.
- The nonce is returned only to the trusted approval workflow. Persistence stores its hash.
- The worker verifies and consumes the record atomically before invoking the adapter.
- A consumed approval cannot be replayed. Changed arguments or a changed policy revision do not match the grant.

The Rego example in the repository is a policy contract, not a complete approval service.

## Limits

A passing policy test does not prove that the deployed API calls OPA for every protected operation, that OPA is available, or that decision timeouts fail closed. Verify those in deployment-specific integration tests.

## Evidence to retain per release

- Commit SHA and bundle digest
- Test output from `verify_opa_authorization.py`
- Shadow simulation report
- Approver identity and change reference
- Replica revision convergence check
