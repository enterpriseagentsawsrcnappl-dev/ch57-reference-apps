# Task queue carries pointer-only messages (tenant_id and task_id), never task payloads.

resource "aws_sqs_queue" "task_dlq" {
  name                      = "${local.name}-task-dlq"
  kms_master_key_id         = aws_kms_key.data.arn
  message_retention_seconds = 1209600
}

# Only the task queue may redrive into the task DLQ.
resource "aws_sqs_queue_redrive_allow_policy" "task_dlq" {
  queue_url = aws_sqs_queue.task_dlq.id

  redrive_allow_policy = jsonencode({
    redrivePermission = "byQueue"
    sourceQueueArns   = [aws_sqs_queue.task.arn]
  })
}

resource "aws_sqs_queue" "task" {
  name                              = "${local.name}-task"
  kms_master_key_id                 = aws_kms_key.data.arn
  kms_data_key_reuse_period_seconds = 300
  visibility_timeout_seconds        = var.task_queue_visibility_timeout
  message_retention_seconds         = 345600

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.task_dlq.arn
    maxReceiveCount     = var.task_queue_max_receive_count
  })
}

# Approval notification pointers, consumed by the notification consumer Lambda.
# Visibility timeout is 390 s: six times the 60 s consumer timeout plus the 5 s batching window.
resource "aws_sqs_queue" "approval_notify_dlq" {
  name                      = "${local.name}-approval-notify-dlq"
  kms_master_key_id         = aws_kms_key.data.arn
  message_retention_seconds = 1209600
}

resource "aws_sqs_queue_redrive_allow_policy" "approval_notify_dlq" {
  queue_url = aws_sqs_queue.approval_notify_dlq.id

  redrive_allow_policy = jsonencode({
    redrivePermission = "byQueue"
    sourceQueueArns   = [aws_sqs_queue.approval_notify.arn]
  })
}

resource "aws_sqs_queue" "approval_notify" {
  name                              = "${local.name}-approval-notify"
  kms_master_key_id                 = aws_kms_key.data.arn
  kms_data_key_reuse_period_seconds = 300
  visibility_timeout_seconds        = 390

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.approval_notify_dlq.arn
    maxReceiveCount     = 5
  })
}

# On-failure destination for the stream relay. Failed stream batches land here for inspection.
resource "aws_sqs_queue" "approval_relay_failures" {
  name                      = "${local.name}-approval-relay-failures"
  kms_master_key_id         = aws_kms_key.data.arn
  message_retention_seconds = 1209600
}
