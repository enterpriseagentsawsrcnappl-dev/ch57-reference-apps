# Least-privilege policy documents for the EXTERNALLY MANAGED worker, publisher and approval
# service roles. This module does not create workload roles or trust policies. Attach the
# exported JSON (see outputs.tf) to those roles in the account that owns them.
#
# Lambda execution roles for the approval relay and consumer ARE created here, because they
# are small, single-purpose principals owned by this module.

locals {
  task_queue_arn   = aws_sqs_queue.task.arn
  data_key_arn     = aws_kms_key.data.arn
  outbox_index_arn = "${aws_dynamodb_table.outbox.arn}/index/publish_status-index"
  inbox_index_arn  = "${aws_dynamodb_table.inbox.arn}/index/recipient-created-at-index"
}

data "aws_iam_policy_document" "worker" {
  # Conditional task-state transitions (claim, renew, complete). Conditions are enforced by the
  # application's UpdateItem expressions; IAM grants only these two actions, never Scan,
  # Query or DeleteItem.
  statement {
    sid       = "TaskStateConditionalOps"
    actions   = ["dynamodb:GetItem", "dynamodb:UpdateItem"]
    resources = [aws_dynamodb_table.tasks.arn]
  }

  # Approval consumption happens atomically immediately before a side effect.
  statement {
    sid       = "ApprovalConsumeOnly"
    actions   = ["dynamodb:UpdateItem"]
    resources = [aws_dynamodb_table.approvals.arn]
  }

  statement {
    sid = "TaskQueueConsume"
    actions = [
      "sqs:ReceiveMessage",
      "sqs:DeleteMessage",
      "sqs:ChangeMessageVisibility",
      "sqs:GetQueueAttributes",
    ]
    resources = [local.task_queue_arn]
  }

  # Only the explicit allow-list. Task input cannot select a model.
  statement {
    sid       = "BedrockAllowList"
    actions   = ["bedrock:InvokeModel"]
    resources = var.bedrock_model_arns
  }

  # Verify context MACs with either key slot (overlap window during rotation).
  statement {
    sid       = "ContextVerifyMac"
    actions   = ["kms:VerifyMac"]
    resources = local.context_key_arns
  }

  # Atomic replay decision: a conditional PutItem on execution_id, plus a read for diagnostics.
  statement {
    sid       = "ContextReplayGuard"
    actions   = ["dynamodb:PutItem", "dynamodb:GetItem"]
    resources = [aws_dynamodb_table.context_replay.arn]
  }

  statement {
    sid       = "DataKeyForEncryptedResources"
    actions   = ["kms:Decrypt", "kms:DescribeKey"]
    resources = [local.data_key_arn]
  }
}

data "aws_iam_policy_document" "publisher" {
  statement {
    sid       = "OutboxPendingQuery"
    actions   = ["dynamodb:Query"]
    resources = [local.outbox_index_arn]
  }

  statement {
    sid       = "OutboxMarkPublished"
    actions   = ["dynamodb:UpdateItem"]
    resources = [aws_dynamodb_table.outbox.arn]
  }

  # Strongly consistent read of the durable task record to confirm the requester before signing.
  statement {
    sid       = "TaskRecordRead"
    actions   = ["dynamodb:GetItem"]
    resources = [aws_dynamodb_table.tasks.arn]
  }

  # Pointer-only messages to the task queue. No receive, delete or purge.
  statement {
    sid       = "TaskQueueSendOnly"
    actions   = ["sqs:SendMessage"]
    resources = [local.task_queue_arn]
  }

  statement {
    sid       = "ContextSignMac"
    actions   = ["kms:GenerateMac"]
    resources = local.context_key_arns
  }

  statement {
    sid       = "DataKeyForEncryptedResources"
    actions   = ["kms:GenerateDataKey", "kms:Decrypt", "kms:DescribeKey"]
    resources = [local.data_key_arn]
  }
}

data "aws_iam_policy_document" "approval_service" {
  # Approval decisions and audit events commit in one TransactWriteItems request.
  statement {
    sid     = "ApprovalDecisionTransaction"
    actions = ["dynamodb:TransactWriteItems", "dynamodb:ConditionCheckItem"]
    resources = [
      aws_dynamodb_table.approvals.arn,
      aws_dynamodb_table.approval_events.arn,
    ]
  }

  # Individual writes used by approval creation and the per-item parts of the transaction.
  statement {
    sid       = "ApprovalWrites"
    actions   = ["dynamodb:PutItem", "dynamodb:UpdateItem"]
    resources = [aws_dynamodb_table.approvals.arn]
  }

  statement {
    sid       = "ApprovalEventPut"
    actions   = ["dynamodb:PutItem"]
    resources = [aws_dynamodb_table.approval_events.arn]
  }

  # Detail reads and reviewer inbox reads/unread counts.
  statement {
    sid       = "ApprovalAndInboxReads"
    actions   = ["dynamodb:GetItem"]
    resources = [aws_dynamodb_table.approvals.arn, aws_dynamodb_table.inbox.arn]
  }

  statement {
    sid       = "InboxListing"
    actions   = ["dynamodb:Query"]
    resources = [local.inbox_index_arn]
  }

  statement {
    sid       = "DataKeyForEncryptedResources"
    actions   = ["kms:GenerateDataKey", "kms:Decrypt", "kms:DescribeKey"]
    resources = [local.data_key_arn]
  }
}

# ---------------------------------------------------------------------------
# Lambda execution roles (owned by this module)
# ---------------------------------------------------------------------------

data "aws_iam_policy_document" "relay_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }

    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account_id]
    }

    condition {
      test     = "StringEquals"
      variable = "aws:SourceArn"
      values   = [local.relay_function_arn]
    }
  }
}

data "aws_iam_policy_document" "consumer_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }

    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account_id]
    }

    condition {
      test     = "StringEquals"
      variable = "aws:SourceArn"
      values   = [local.consumer_function_arn]
    }
  }
}

# Relay: read the approval-events stream, publish a pointer to the notification queue and
# its failure destination. No access to the approval table or to the notification DLQ.
data "aws_iam_policy_document" "relay" {
  statement {
    sid = "ReadApprovalEventsStream"
    actions = [
      "dynamodb:DescribeStream",
      "dynamodb:GetRecords",
      "dynamodb:GetShardIterator",
      "dynamodb:ListStreams",
    ]
    resources = [aws_dynamodb_table.approval_events.stream_arn]
  }

  statement {
    sid       = "PublishNotificationPointer"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.approval_notify.arn, aws_sqs_queue.approval_relay_failures.arn]
  }

  statement {
    sid       = "DataKeyForSend"
    actions   = ["kms:GenerateDataKey", "kms:Decrypt", "kms:DescribeKey"]
    resources = [local.data_key_arn]
  }

  statement {
    sid       = "RelayLogs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.relay.arn}:*"]
  }
}

# Consumer: poll the notification queue, strongly consistent reads of approval, event and
# directory records, transactional inbox and counter writes, and SES send from one identity.
data "aws_iam_policy_document" "consumer" {
  statement {
    sid = "NotificationQueuePoll"
    actions = [
      "sqs:ReceiveMessage",
      "sqs:DeleteMessage",
      "sqs:ChangeMessageVisibility",
      "sqs:GetQueueAttributes",
    ]
    resources = [aws_sqs_queue.approval_notify.arn]
  }

  statement {
    sid     = "TenantScopedReads"
    actions = ["dynamodb:GetItem"]
    resources = [
      aws_dynamodb_table.approvals.arn,
      aws_dynamodb_table.approval_events.arn,
      aws_dynamodb_table.directory.arn,
      aws_dynamodb_table.inbox.arn,
    ]
  }

  statement {
    sid       = "InboxTransactionWrites"
    actions   = ["dynamodb:TransactWriteItems", "dynamodb:ConditionCheckItem", "dynamodb:PutItem", "dynamodb:UpdateItem"]
    resources = [aws_dynamodb_table.inbox.arn]
  }

  # SES sends only from the verified sender identity, and only with that From address.
  statement {
    sid       = "SendFromVerifiedSenderOnly"
    actions   = ["ses:SendEmail", "ses:SendRawEmail"]
    resources = ["arn:${local.partition}:ses:${var.region}:${local.account_id}:identity/${var.ses_sender_identity}"]

    condition {
      test     = "StringEquals"
      variable = "ses:FromAddress"
      values   = [var.ses_sender_identity]
    }
  }

  statement {
    sid       = "DataKeyForQueueAndTables"
    actions   = ["kms:Decrypt", "kms:DescribeKey"]
    resources = [local.data_key_arn]
  }

  statement {
    sid       = "ConsumerLogs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.consumer.arn}:*"]
  }
}

resource "aws_iam_role" "relay" {
  name               = "${local.name}-approval-relay"
  assume_role_policy = data.aws_iam_policy_document.relay_assume.json
}

resource "aws_iam_role_policy" "relay" {
  name   = "approval-relay"
  role   = aws_iam_role.relay.id
  policy = data.aws_iam_policy_document.relay.json
}

resource "aws_iam_role" "consumer" {
  name               = "${local.name}-approval-consumer"
  assume_role_policy = data.aws_iam_policy_document.consumer_assume.json
}

resource "aws_iam_role_policy" "consumer" {
  name   = "approval-consumer"
  role   = aws_iam_role.consumer.id
  policy = data.aws_iam_policy_document.consumer.json
}
