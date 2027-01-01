data "aws_caller_identity" "current" {}

data "aws_partition" "current" {}

locals {
  name       = "${var.name_prefix}-${var.environment}"
  account_id = data.aws_caller_identity.current.account_id
  partition  = data.aws_partition.current.partition

  # Fargate CPU units mapped to the memory sizes (MiB) AWS accepts for them.
  # Used by variable validation for worker_* and publisher_* sizing.
  fargate_memory_options = {
    "256"   = [512, 1024, 2048]
    "512"   = [for m in range(1024, 4097, 1024) : m]
    "1024"  = [for m in range(2048, 8193, 1024) : m]
    "2048"  = [for m in range(4096, 16385, 1024) : m]
    "4096"  = [for m in range(8192, 30721, 1024) : m]
    "8192"  = [for m in range(16384, 61441, 4096) : m]
    "16384" = [for m in range(32768, 122881, 8192) : m]
  }

  # Two HMAC key slots for controlled rotation overlap.
  context_key_slots = toset(["v1", "v2"])

  active_context_key_arn = aws_kms_key.context_hmac[var.context_active_key_slot].arn
  context_key_arns       = [for k in aws_kms_key.context_hmac : k.arn]

  # Resource names are computed from the name prefix so IAM policies can reference them
  # without creating a dependency cycle with the Lambda functions they grant.
  relay_function_name    = "${local.name}-approval-relay"
  consumer_function_name = "${local.name}-approval-consumer"

  relay_function_arn    = "arn:${local.partition}:lambda:${var.region}:${local.account_id}:function:${local.relay_function_name}"
  consumer_function_arn = "arn:${local.partition}:lambda:${var.region}:${local.account_id}:function:${local.consumer_function_name}"

  worker_env = {
    EAIP_TASK_TABLE             = aws_dynamodb_table.tasks.name
    EAIP_IDEMPOTENCY_TABLE      = aws_dynamodb_table.idempotency.name
    EAIP_APPROVAL_TABLE         = aws_dynamodb_table.approvals.name
    EAIP_TASK_QUEUE_URL         = aws_sqs_queue.task.url
    EAIP_BEDROCK_MODEL_ID       = var.bedrock_model_id
    EAIP_OPA_URL                = var.opa_endpoint
    EAIP_POLICY_REVISION        = var.policy_revision
    EAIP_REQUIRE_SIGNED_CONTEXT = "true"
    EAIP_CONTEXT_KMS_KEY_ID     = local.active_context_key_arn
    EAIP_CONTEXT_REPLAY_TABLE   = aws_dynamodb_table.context_replay.name
    EAIP_CONTEXT_ISSUER         = var.context_issuer
    EAIP_CONTEXT_AUDIENCE       = var.context_audience
  }

  publisher_env = {
    EAIP_TASK_TABLE         = aws_dynamodb_table.tasks.name
    EAIP_OUTBOX_TABLE       = aws_dynamodb_table.outbox.name
    EAIP_OUTBOX_INDEX_NAME  = "publish_status-index"
    EAIP_TASK_QUEUE_URL     = aws_sqs_queue.task.url
    EAIP_CONTEXT_KMS_KEY_ID = local.active_context_key_arn
    EAIP_CONTEXT_ISSUER     = var.context_issuer
    EAIP_CONTEXT_AUDIENCE   = var.context_audience
    EAIP_POLICY_REVISION    = var.policy_revision
  }
}
