# Disaster recovery runbook

Scope: regional failover of the EAIP task platform. Protected state: task state, approvals, idempotency records, outbox events, execution-context trust configuration and knowledge assets.

A backup configuration is not evidence of recoverability. Restore into an isolated environment and measure RTO and RPO before claiming either.

## Backup posture

- DynamoDB point-in-time recovery for continuous recovery within the supported window.
- AWS Backup daily recovery points retained 35 days and weekly points retained 90 days, for resources tagged `Application=EAIP`. These are starting defaults. Reconcile them with regulatory, cost and recovery requirements.
- KMS HMAC keys are regional. A recovery region needs its own keys and an explicit trusted-key migration.
- Database, object, vector, graph and search stores need service-specific replication or rebuild procedures.

## Sequence

Run with `implementation/python/part-12/dr_recovery_orchestrator.py`. The order is fixed and the run stops at the first missing or failed evidence.

1. **Isolate source.** Prove the former primary cannot execute: workers stopped or fenced, and the authority record cannot be advanced by it. Record the evidence reference.
2. **Select recovery points and restore data.** Record the recovery point ARN and time. Restore into the target region. Record the backup job ID and restore completion.
3. **Validate target.** Run tenant-isolation checks and KMS canary checks. Confirm replay safety.
4. **Promote authority.** Use the DynamoDB compare-and-swap on the authority record. The new epoch must equal the expected epoch plus one. A failed condition is a conflict: refresh the record and reassess.
5. **Enable execution.** Only after the higher epoch is returned.
6. **Shift traffic.** Route 53 change, recorded with its change ID. Only after target readiness is evidenced.

If any step stops, do not roll back automatically. A partial failover may already have changed authority or external infrastructure. Inspect the actual authority record and regional state, then run a separately approved compensating transition.

## Queue and replay rules

- SQS redelivers messages. Workers keep idempotency and fencing controls.
- A DLQ replay must pass current signature verification and current OPA authorization. Do not rely on decisions made before the incident.
- Do not replay a task in `NEEDS_RECONCILIATION` until its upstream outcome is established.

## Evidence

Record every step in the hash-chained evidence journal (`recovery_evidence.py`). Store references only: CloudTrail event IDs, AWS Backup job and recovery-point ARNs, resource identifiers, operator and change references, and trace IDs. Never record tokens, credentials, keys, prompts or customer payloads.

Collect the control-plane snapshot with `collect_aws_recovery_evidence.py` or the `recovery-evidence-collection.yml` workflow. The snapshot is not a compliance attestation.

Checklist:

- [ ] Source isolation evidence reference
- [ ] Selected recovery point ARN and timestamp, with the RPO calculated from them (unknown stays unknown)
- [ ] Backup job ID and restore completion
- [ ] Tenant-isolation validation result and trace IDs
- [ ] KMS canary result
- [ ] Authority epoch before and after promotion
- [ ] Target execution enablement evidence
- [ ] Traffic shift change ID
- [ ] RTO from declaration to validated completion, with clock source noted
- [ ] Corrective actions

## Gate

No multi-region availability claim until recovery-region bootstrap, old-region isolation, data recovery and failback have each been exercised in a disposable or approved environment.
