# EAIP Part XII Terraform module (teaching scaffold)

Infrastructure for the chapter 14 (Part XII) vertical slice of the Enterprise Agentic Intelligence
Platform. It is a sandbox-grade baseline, not a landing zone.

## Usage

```sh
cd infra/terraform
terraform fmt -check -recursive
terraform init -backend=false
terraform validate
```

For a real environment, copy `terraform.tfvars.example`, replace every placeholder with values from
an approved sandbox account, and configure a locked, encrypted remote backend outside this module.
Review `terraform plan` output before any apply. This README does not describe running apply.

Provider and Terraform versions are pinned: Terraform 1.17.3, AWS provider 5.100.0.

## What is provisioned

- **Networking inputs only**: VPC, private subnets and security groups are supplied. Tasks run with
  `assign_public_ip = false`. No VPC, route table or endpoint is created.
- **Queues**: encrypted task queue with redrive to a task DLQ (`maxReceiveCount`), and a DLQ redrive
  allow policy naming only the task queue. Approval notification queue and DLQ, plus a relay failure
  queue. All encrypted with a customer-managed KMS key.
- **DynamoDB** (on-demand, SSE with the customer key, PITR, deletion protection by default):
  tasks `(tenant_id, task_id)`, idempotency `(tenant_id, idempotency_key)`, outbox
  `(tenant_id, event_id)` with GSI `publish_status-index`, approvals `(tenant_id, approval_id)` with TTL
  on `expires_at_epoch`, approval-events `(tenant_id, event_id)` with NEW_IMAGE stream, approval
  directory `(tenant_id, subject_id)`, reviewer inbox `(tenant_id, notification_id)` with GSI
  `recipient-created-at-index`, and context replay `jti` with TTL.
- **KMS**: one data key for SQS, DynamoDB and AWS Backup; two `HMAC_256` context keys (v1, v2) for a
  rotation overlap. Grants: publisher `GenerateMac`, worker `VerifyMac`.
- **IAM**: policy documents (exported as outputs) for the externally managed worker, publisher and
  approval-service roles. The module does not create or trust those roles. It creates execution roles
  only for the two approval Lambdas.
- **ECS**: cluster with Container Insights, worker and outbox-publisher Fargate services, log groups,
  deployment circuit breakers, worker CPU target tracking and queue-backlog step scaling. Strict signed
  context is on for the worker (`EAIP_REQUIRE_SIGNED_CONTEXT=true`).
- **Approval notifications**: relay Lambda (DynamoDB stream to SQS pointer, partial batch responses,
  bisection, on-failure destination, INSERT filter), consumer Lambda (SQS event source mapping, partial
  batch responses), scoped IAM, and SES `SendEmail` limited to the `ses_sender_identity` identity and
  `From` address.
- **Alarms**: worker and publisher CPU high, running task count low, task queue age, task DLQ depth,
  notification DLQ depth, consumer Lambda errors, and a backlog alarm that drives scale-out.
- **Backup**: AWS Backup vault and plan for resources tagged `Application=EAIP`, daily for 35 days and
  weekly for 90 days.

## What is NOT provisioned

- The VPC, subnets, route tables, NAT or VPC endpoints, and endpoint policies.
- The externally managed worker, publisher and approval-service roles, their trust policies,
  permissions boundaries and the ECS execution role. Their policies must be attached separately.
- The live deployment. This module has not been applied in any account.
- The reviewer directory population workflow, the notification provider, email templates, delivery
  receipts beyond the inbox table, the reviewer portal and the approval-service API.
- A separately reviewed stream consumer stack. The approval-events stream ARN is output for that stack.
- Container images, Lambda deployment packages (referenced from S3 by key), and the ECR repositories.
- Remote state, CI role federation, OPA deployment, Bedrock model access, and KMS key policies beyond
  account root administration.
- Multi-region failover, the authority table for regional fencing, and the break-glass operator role.
- Rotation automation for the HMAC keys. Rotation is a staged change to `context_active_key_slot`.
  The current application configuration takes one key ID, so the keyring must be wired separately.

## Known limitations

- Variable validation checks input shape (ARNs, digests, Fargate sizes, distinct roles and subnets).
  It cannot prove that resources exist, that subnets are private or span AZs, or that a model is enabled.
- The `ECS/ContainerInsights` alarms need Container Insights to be enabled in the account, which this
  module does on the cluster.
- The idempotency table key (`idempotency_key`) and the directory and replay key names are design
  choices. Confirm them against the Go SDK bridge before integration.
- The outbox publisher's task-table read is granted for the requester check described in the chapter.
  The chapter's exclusions table lists task payload reads, so review that grant when attaching it.
- The Lambda trust policies use `aws:SourceArn` for the function's own ARN, as the chapter describes.
  Verify that Lambda assumes the role under these conditions in a sandbox before relying on it.
