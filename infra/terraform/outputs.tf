# Outputs contain identifiers and policy documents only. No secrets, keys or credentials.

output "approval_stream_arn" {
  description = "NEW_IMAGE stream ARN of the approval-events table, for a separately reviewed consumer stack."
  value       = aws_dynamodb_table.approval_events.stream_arn
}

output "task_queue_url" {
  value = aws_sqs_queue.task.url
}

output "task_queue_arn" {
  value = aws_sqs_queue.task.arn
}

output "task_dlq_url" {
  value = aws_sqs_queue.task_dlq.url
}

output "approval_notify_queue_url" {
  value = aws_sqs_queue.approval_notify.url
}

output "approval_notify_dlq_url" {
  value = aws_sqs_queue.approval_notify_dlq.url
}

output "table_names" {
  value = {
    tasks           = aws_dynamodb_table.tasks.name
    idempotency     = aws_dynamodb_table.idempotency.name
    outbox          = aws_dynamodb_table.outbox.name
    approvals       = aws_dynamodb_table.approvals.name
    approval_events = aws_dynamodb_table.approval_events.name
    directory       = aws_dynamodb_table.directory.name
    inbox           = aws_dynamodb_table.inbox.name
    context_replay  = aws_dynamodb_table.context_replay.name
  }
}

output "outbox_index_arn" {
  description = "ARN of the publish_status-index GSI used by the outbox publisher."
  value       = local.outbox_index_arn
}

output "inbox_index_arn" {
  description = "ARN of the recipient-created-at-index GSI used by the reviewer inbox API."
  value       = local.inbox_index_arn
}

output "context_key_arns" {
  description = "ARNs of the two HMAC_256 context keys (v1, v2)."
  value       = { for slot, k in aws_kms_key.context_hmac : slot => k.arn }
}

output "active_context_key_arn" {
  value = local.active_context_key_arn
}

output "ecs_cluster_name" {
  value = aws_ecs_cluster.this.name
}

output "ecs_service_names" {
  value = {
    worker    = aws_ecs_service.worker.name
    publisher = aws_ecs_service.publisher.name
  }
}

output "worker_task_role_policy_json" {
  description = "Least-privilege policy to attach to the externally managed worker task role."
  value       = data.aws_iam_policy_document.worker.json
}

output "publisher_task_role_policy_json" {
  description = "Least-privilege policy to attach to the externally managed outbox publisher task role."
  value       = data.aws_iam_policy_document.publisher.json
}

output "approval_service_role_policy_json" {
  description = "Policy for the externally managed approval API role. Attach only when that role exists."
  value       = data.aws_iam_policy_document.approval_service.json
}

output "relay_lambda_arn" {
  value = aws_lambda_function.relay.arn
}

output "consumer_lambda_arn" {
  value = aws_lambda_function.consumer.arn
}

output "backup_vault_name" {
  value = aws_backup_vault.this.name
}
