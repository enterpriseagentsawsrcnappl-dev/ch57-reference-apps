# All tables: on-demand billing, customer-managed SSE, point-in-time recovery and deletion protection.
# Key names match implementation/python/part-12 (aws_adapters.py and durable_execution.py).

# Task state. Key (tenant_id, task_id), read and conditionally updated by the worker.
resource "aws_dynamodb_table" "tasks" {
  name                        = "${local.name}-tasks"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "task_id"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "task_id"
    type = "S"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Operation idempotency records. Key (tenant_id, idempotency_key).
resource "aws_dynamodb_table" "idempotency" {
  name                        = "${local.name}-idempotency"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "idempotency_key"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "idempotency_key"
    type = "S"
  }

  ttl {
    attribute_name = "expires_at_epoch"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Transactional outbox. Key (tenant_id, event_id). The publisher queries the
# publish_status-index GSI for PENDING rows and marks them PUBLISHED conditionally.
resource "aws_dynamodb_table" "outbox" {
  name                        = "${local.name}-outbox"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "event_id"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "event_id"
    type = "S"
  }

  attribute {
    name = "publish_status"
    type = "S"
  }

  global_secondary_index {
    name            = "publish_status-index"
    hash_key        = "publish_status"
    projection_type = "ALL"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Approval records. Key (tenant_id, approval_id). TTL is asynchronous cleanup only;
# every transition checks expires_at_epoch itself.
resource "aws_dynamodb_table" "approvals" {
  name                        = "${local.name}-approvals"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "approval_id"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "approval_id"
    type = "S"
  }

  ttl {
    attribute_name = "expires_at_epoch"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Privacy-minimized approval audit events and notification outbox. Key (tenant_id, event_id).
# NEW_IMAGE stream feeds the relay Lambda.
resource "aws_dynamodb_table" "approval_events" {
  name                        = "${local.name}-approval-events"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "event_id"
  deletion_protection_enabled = var.deletion_protection
  stream_enabled              = true
  stream_view_type            = "NEW_IMAGE"

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "event_id"
    type = "S"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Tenant-scoped identity directory used by the consumer to resolve requester subjects to recipients.
resource "aws_dynamodb_table" "directory" {
  name                        = "${local.name}-approval-directory"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "subject_id"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "subject_id"
    type = "S"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Reviewer inbox items, email receipts and materialized unread counters.
# Key (tenant_id, notification_id). The recipient GSI partition is tenant_id#subject.
# Counter and receipt rows omit tenant_recipient and created_at so they stay out of the GSI.
resource "aws_dynamodb_table" "inbox" {
  name                        = "${local.name}-approval-inbox"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "tenant_id"
  range_key                   = "notification_id"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "tenant_id"
    type = "S"
  }

  attribute {
    name = "notification_id"
    type = "S"
  }

  attribute {
    name = "tenant_recipient"
    type = "S"
  }

  attribute {
    name = "created_at"
    type = "S"
  }

  global_secondary_index {
    name            = "recipient-created-at-index"
    hash_key        = "tenant_recipient"
    range_key       = "created_at"
    projection_type = "ALL"
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}

# Replay guard for signed execution contexts. Key execution_id (the context jti). Each put is conditional (the security
# decision); TTL only removes expired rows.
resource "aws_dynamodb_table" "context_replay" {
  name                        = "${local.name}-context-replay"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "execution_id"
  deletion_protection_enabled = var.deletion_protection

  attribute {
    name = "execution_id"
    type = "S"
  }

  ttl {
    attribute_name = "ttl"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.data.arn
  }
}
