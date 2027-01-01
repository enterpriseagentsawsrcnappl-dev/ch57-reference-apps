# Approval notification path:
#   approval-events (NEW_IMAGE stream) -> relay Lambda -> approval-notify queue
#   approval-notify queue -> consumer Lambda -> inbox and counters (transactional), then SES.
# The relay forwards only a pointer (tenant_id, event_id). The consumer resolves records itself.
# The notification provider, reviewer portal and directory sync are NOT provisioned here.

resource "aws_cloudwatch_log_group" "relay" {
  name              = "/aws/lambda/${local.relay_function_name}"
  retention_in_days = var.log_retention_days
}

resource "aws_cloudwatch_log_group" "consumer" {
  name              = "/aws/lambda/${local.consumer_function_name}"
  retention_in_days = var.log_retention_days
}

resource "aws_lambda_function" "relay" {
  function_name = local.relay_function_name
  role          = aws_iam_role.relay.arn
  runtime       = "python3.12"
  handler       = var.lambda_handler
  timeout       = 30
  memory_size   = 256
  s3_bucket     = var.relay_lambda_s3_bucket
  s3_key        = var.relay_lambda_s3_key

  environment {
    variables = {
      EAIP_NOTIFICATION_QUEUE_URL = aws_sqs_queue.approval_notify.url
      EAIP_NOTIFICATION_SCHEMA    = "eaip.approval-notification.v1"
    }
  }

  depends_on = [aws_cloudwatch_log_group.relay, aws_iam_role_policy.relay]
}

# Partial batch responses, bounded retries, bisection and an on-failure destination.
# INSERT records only.
resource "aws_lambda_event_source_mapping" "relay_stream" {
  event_source_arn               = aws_dynamodb_table.approval_events.stream_arn
  function_name                  = aws_lambda_function.relay.arn
  starting_position              = "TRIM_HORIZON"
  batch_size                     = 100
  maximum_retry_attempts         = 3
  maximum_record_age_in_seconds  = 3600
  bisect_batch_on_function_error = true
  function_response_types        = ["ReportBatchItemFailures"]

  filter_criteria {
    filter {
      pattern = jsonencode({ eventName = ["INSERT"] })
    }
  }

  destination_config {
    on_failure {
      destination_arn = aws_sqs_queue.approval_relay_failures.arn
    }
  }
}

resource "aws_lambda_function" "consumer" {
  function_name = local.consumer_function_name
  role          = aws_iam_role.consumer.arn
  runtime       = "python3.12"
  handler       = var.lambda_handler
  timeout       = 60
  memory_size   = 512
  s3_bucket     = var.consumer_lambda_s3_bucket
  s3_key        = var.consumer_lambda_s3_key

  environment {
    variables = {
      EAIP_APPROVAL_TABLE       = aws_dynamodb_table.approvals.name
      EAIP_APPROVAL_EVENT_TABLE = aws_dynamodb_table.approval_events.name
      EAIP_DIRECTORY_TABLE      = aws_dynamodb_table.directory.name
      EAIP_INBOX_TABLE          = aws_dynamodb_table.inbox.name
      EAIP_SES_SENDER           = var.ses_sender_identity
      EAIP_PORTAL_BASE_URL      = var.portal_base_url
      EAIP_EMAIL_LEASE_SECONDS  = "90"
    }
  }

  depends_on = [aws_cloudwatch_log_group.consumer, aws_iam_role_policy.consumer]
}

resource "aws_lambda_event_source_mapping" "consumer_queue" {
  event_source_arn                   = aws_sqs_queue.approval_notify.arn
  function_name                      = aws_lambda_function.consumer.arn
  batch_size                         = 10
  maximum_batching_window_in_seconds = 5
  function_response_types            = ["ReportBatchItemFailures"]
}
