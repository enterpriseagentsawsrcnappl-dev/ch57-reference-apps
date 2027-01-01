# Customer-managed key for encrypted SQS queues and DynamoDB tables.
resource "aws_kms_key" "data" {
  description             = "${local.name} data-at-rest key for SQS and DynamoDB"
  enable_key_rotation     = true
  deletion_window_in_days = 30

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "AccountAdministration"
      Effect    = "Allow"
      Principal = { AWS = "arn:${local.partition}:iam::${local.account_id}:root" }
      Action    = "kms:*"
      Resource  = "*"
    }]
  })
}

# Two HMAC_256 keys (v1, v2) so the signing key can be rotated with an overlap window.
# Access is granted per key ARN through IAM policies and KMS grants, not key-policy principals.
resource "aws_kms_key" "context_hmac" {
  for_each = local.context_key_slots

  description              = "${local.name} signed execution context HMAC key ${each.key}"
  customer_master_key_spec = "HMAC_256"
  key_usage                = "GENERATE_VERIFY_MAC"
  deletion_window_in_days  = 30

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "AccountAdministration"
      Effect    = "Allow"
      Principal = { AWS = "arn:${local.partition}:iam::${local.account_id}:root" }
      Action    = "kms:*"
      Resource  = "*"
    }]
  })
}

# Publisher may only generate MACs (sign) with each context key.
resource "aws_kms_grant" "publisher_generate_mac" {
  for_each = aws_kms_key.context_hmac

  name              = "${local.name}-publisher-mac-${each.key}"
  key_id            = each.value.key_id
  grantee_principal = var.publisher_task_role_arn
  operations        = ["GenerateMac"]
}

# Worker may only verify MACs with each context key.
resource "aws_kms_grant" "worker_verify_mac" {
  for_each = aws_kms_key.context_hmac

  name              = "${local.name}-worker-verify-${each.key}"
  key_id            = each.value.key_id
  grantee_principal = var.worker_task_role_arn
  operations        = ["VerifyMac"]
}
