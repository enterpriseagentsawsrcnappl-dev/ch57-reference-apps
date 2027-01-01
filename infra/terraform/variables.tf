# All values below are placeholders or validated shapes. Real account IDs, subnet IDs,
# role ARNs and image digests are supplied by the environment, never committed here.

variable "region" {
  description = "AWS region, for example us-east-1."
  type        = string
  default     = "us-east-1"

  validation {
    condition     = can(regex("^[a-z]{2}(-gov)?-[a-z]+-[0-9]+$", var.region))
    error_message = "region must look like an AWS region code, for example us-east-1."
  }
}

variable "environment" {
  description = "Deployment environment name."
  type        = string
  default     = "dev"

  validation {
    condition     = contains(["dev", "test", "staging", "prod"], var.environment)
    error_message = "environment must be one of dev, test, staging, prod."
  }
}

variable "name_prefix" {
  description = "Prefix for resource names. Lowercase letters, digits and hyphens."
  type        = string
  default     = "eaip"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,20}$", var.name_prefix))
    error_message = "name_prefix must be 2-21 lowercase letters, digits or hyphens, starting with a letter."
  }
}

variable "tags" {
  description = "Additional tags merged into provider default_tags."
  type        = map(string)
  default     = {}
}

variable "deletion_protection" {
  description = "Enable DynamoDB deletion protection. Disable only for a disposable lab teardown."
  type        = bool
  default     = true
}

variable "log_retention_days" {
  description = "CloudWatch Logs retention for service and Lambda log groups."
  type        = number
  default     = 90

  validation {
    condition     = contains([1, 3, 5, 7, 14, 30, 60, 90, 120, 150, 180, 365, 400, 545, 731, 1096, 1827, 2192, 2557, 2922, 3288, 3653], var.log_retention_days)
    error_message = "log_retention_days must be a retention value supported by CloudWatch Logs."
  }
}

# ---------------------------------------------------------------------------
# Network inputs (supplied; this module does not create a VPC)
# ---------------------------------------------------------------------------

variable "vpc_id" {
  description = "Existing VPC ID. Used for tagging and documentation only."
  type        = string

  validation {
    condition     = can(regex("^vpc-[0-9a-f]{8,17}$", var.vpc_id))
    error_message = "vpc_id must be a VPC identifier such as vpc-11111111."
  }
}

variable "private_subnet_ids" {
  description = "At least two distinct private subnet IDs. Operators must confirm they span distinct AZs."
  type        = list(string)

  validation {
    condition     = length(var.private_subnet_ids) >= 2 && length(distinct(var.private_subnet_ids)) == length(var.private_subnet_ids)
    error_message = "private_subnet_ids must contain at least two distinct subnet IDs."
  }

  validation {
    condition     = alltrue([for s in var.private_subnet_ids : can(regex("^subnet-[0-9a-f]{8,17}$", s))])
    error_message = "Each private subnet ID must look like subnet-11111111."
  }
}

variable "security_group_ids" {
  description = "Security groups for the ECS tasks, supplied by the environment."
  type        = list(string)

  validation {
    condition     = length(var.security_group_ids) >= 1 && length(distinct(var.security_group_ids)) == length(var.security_group_ids)
    error_message = "security_group_ids must contain at least one distinct security group ID."
  }

  validation {
    condition     = alltrue([for s in var.security_group_ids : can(regex("^sg-[0-9a-f]{8,17}$", s))])
    error_message = "Each security group ID must look like sg-11111111."
  }
}

# ---------------------------------------------------------------------------
# Externally managed IAM roles (pre-created; this module attaches nothing to them)
# ---------------------------------------------------------------------------

variable "ecs_execution_role_arn" {
  description = "Pre-created ECS task execution role (image pull and log delivery only)."
  type        = string

  validation {
    condition     = can(regex("^arn:aws[a-zA-Z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$", var.ecs_execution_role_arn))
    error_message = "ecs_execution_role_arn must be a valid IAM role ARN."
  }
}

variable "worker_task_role_arn" {
  description = "Pre-created worker task role. Attach output worker_task_role_policy_json."
  type        = string

  validation {
    condition     = can(regex("^arn:aws[a-zA-Z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$", var.worker_task_role_arn))
    error_message = "worker_task_role_arn must be a valid IAM role ARN."
  }

  validation {
    condition     = var.worker_task_role_arn != var.ecs_execution_role_arn
    error_message = "worker_task_role_arn must differ from ecs_execution_role_arn."
  }
}

variable "publisher_task_role_arn" {
  description = "Pre-created outbox publisher task role. Attach output publisher_task_role_policy_json."
  type        = string

  validation {
    condition     = can(regex("^arn:aws[a-zA-Z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$", var.publisher_task_role_arn))
    error_message = "publisher_task_role_arn must be a valid IAM role ARN."
  }

  validation {
    condition     = var.publisher_task_role_arn != var.worker_task_role_arn && var.publisher_task_role_arn != var.ecs_execution_role_arn
    error_message = "publisher_task_role_arn must differ from the worker and execution roles."
  }
}

variable "approval_service_role_arn" {
  description = "Optional pre-created approval API role. Attach output approval_service_role_policy_json when set."
  type        = string
  default     = null

  validation {
    condition = var.approval_service_role_arn == null || (
      can(regex("^arn:aws[a-zA-Z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$", coalesce(var.approval_service_role_arn, "x"))) &&
      var.approval_service_role_arn != var.worker_task_role_arn &&
      var.approval_service_role_arn != var.publisher_task_role_arn &&
      var.approval_service_role_arn != var.ecs_execution_role_arn
    )
    error_message = "approval_service_role_arn must be null or a valid IAM role ARN distinct from the other roles."
  }
}

# ---------------------------------------------------------------------------
# Compute
# ---------------------------------------------------------------------------

variable "worker_image" {
  description = "Worker image reference pinned by SHA-256 digest, for example 111122223333.dkr.ecr.us-east-1.amazonaws.com/eaip-worker@sha256:<64 hex>."
  type        = string

  validation {
    condition     = can(regex("^[^[:space:]]+@sha256:[a-f0-9]{64}$", var.worker_image))
    error_message = "worker_image must be pinned by a sha256 digest, not a mutable tag."
  }
}

variable "publisher_image" {
  description = "Outbox publisher image reference pinned by SHA-256 digest."
  type        = string

  validation {
    condition     = can(regex("^[^[:space:]]+@sha256:[a-f0-9]{64}$", var.publisher_image))
    error_message = "publisher_image must be pinned by a sha256 digest, not a mutable tag."
  }
}

variable "worker_cpu" {
  description = "Fargate CPU units for the worker task."
  type        = number
  default     = 512

  validation {
    condition     = contains(keys(local.fargate_memory_options), tostring(var.worker_cpu))
    error_message = "worker_cpu must be a supported Fargate CPU value: 256, 512, 1024, 2048, 4096, 8192 or 16384."
  }
}

variable "worker_memory_mib" {
  description = "Memory in MiB for the worker task. Must be valid for worker_cpu."
  type        = number
  default     = 1024

  validation {
    condition     = contains(lookup(local.fargate_memory_options, tostring(var.worker_cpu), []), var.worker_memory_mib)
    error_message = "worker_memory_mib is not a supported Fargate memory size for worker_cpu."
  }
}

variable "publisher_cpu" {
  description = "Fargate CPU units for the outbox publisher task."
  type        = number
  default     = 256

  validation {
    condition     = contains(keys(local.fargate_memory_options), tostring(var.publisher_cpu))
    error_message = "publisher_cpu must be a supported Fargate CPU value."
  }
}

variable "publisher_memory_mib" {
  description = "Memory in MiB for the outbox publisher task."
  type        = number
  default     = 512

  validation {
    condition     = contains(lookup(local.fargate_memory_options, tostring(var.publisher_cpu), []), var.publisher_memory_mib)
    error_message = "publisher_memory_mib is not a supported Fargate memory size for publisher_cpu."
  }
}

variable "worker_min_count" {
  description = "Minimum worker task count (whole number, at least 1)."
  type        = number
  default     = 1

  validation {
    condition     = floor(var.worker_min_count) == var.worker_min_count && var.worker_min_count >= 1
    error_message = "worker_min_count must be a whole number of at least 1."
  }
}

variable "worker_desired_count" {
  description = "Initial desired worker task count; must lie within the min and max bounds."
  type        = number
  default     = 1

  validation {
    condition = floor(var.worker_desired_count) == var.worker_desired_count && (
      var.worker_desired_count >= var.worker_min_count && var.worker_desired_count <= var.worker_max_count
    )
    error_message = "worker_desired_count must be a whole number between worker_min_count and worker_max_count."
  }
}

variable "worker_max_count" {
  description = "Maximum worker task count (whole number)."
  type        = number
  default     = 4

  validation {
    condition     = floor(var.worker_max_count) == var.worker_max_count && var.worker_max_count >= var.worker_min_count && var.worker_max_count <= 100
    error_message = "worker_max_count must be a whole number between worker_min_count and 100."
  }
}

variable "publisher_desired_count" {
  description = "Outbox publisher task count (whole number, at least 1)."
  type        = number
  default     = 1

  validation {
    condition     = floor(var.publisher_desired_count) == var.publisher_desired_count && var.publisher_desired_count >= 1 && var.publisher_desired_count <= 10
    error_message = "publisher_desired_count must be a whole number between 1 and 10."
  }
}

variable "backlog_scale_threshold" {
  description = "Visible task-queue messages that trigger one worker scale-out step."
  type        = number
  default     = 100
}

# ---------------------------------------------------------------------------
# Model, policy and signed-context settings
# ---------------------------------------------------------------------------

variable "bedrock_model_arns" {
  description = "Allow-list of Bedrock foundation-model or inference-profile ARNs the worker may invoke."
  type        = list(string)

  validation {
    condition     = length(var.bedrock_model_arns) >= 1
    error_message = "bedrock_model_arns must contain at least one explicit model ARN."
  }

  validation {
    condition = alltrue([for a in var.bedrock_model_arns :
      can(regex("^arn:aws[a-zA-Z-]*:bedrock:[a-z0-9-]+:([0-9]{12})?:(foundation-model|inference-profile)/[A-Za-z0-9._:/-]+$", a))
    ])
    error_message = "Each bedrock_model_arns entry must be a Bedrock foundation-model or inference-profile ARN."
  }
}

variable "bedrock_model_id" {
  description = "Deployment-pinned model identifier passed to the worker. Must be one of bedrock_model_arns."
  type        = string

  validation {
    condition     = contains(var.bedrock_model_arns, var.bedrock_model_id)
    error_message = "bedrock_model_id must appear in bedrock_model_arns."
  }
}

variable "opa_endpoint" {
  description = "OPA Data API base URL. HTTPS is required outside loopback development."
  type        = string

  validation {
    condition     = can(regex("^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[^[:space:]]*)?$", var.opa_endpoint)) && !can(regex("^https://(localhost|127\\.0\\.0\\.1)", var.opa_endpoint))
    error_message = "opa_endpoint must be an https URL to a non-loopback host."
  }
}

variable "policy_revision" {
  description = "Policy bundle revision recorded on each signed execution context and decision."
  type        = string

  validation {
    condition     = length(trimspace(var.policy_revision)) > 0
    error_message = "policy_revision must not be empty."
  }
}

variable "context_issuer" {
  description = "Issuer string written into and verified on signed execution contexts."
  type        = string

  validation {
    condition     = length(var.context_issuer) >= 3 && length(var.context_issuer) <= 256
    error_message = "context_issuer must be between 3 and 256 characters."
  }
}

variable "context_audience" {
  description = "Audience for signed execution contexts. The chapter default is eaip-worker."
  type        = string
  default     = "eaip-worker"
}

variable "context_active_key_slot" {
  description = "Which of the two HMAC keys the publisher signs with and the worker prefers: v1 or v2. Rotate by changing this after both keys are deployed."
  type        = string
  default     = "v1"

  validation {
    condition     = contains(["v1", "v2"], var.context_active_key_slot)
    error_message = "context_active_key_slot must be v1 or v2."
  }
}

variable "task_queue_visibility_timeout" {
  description = "Task queue visibility timeout in seconds. Must exceed the worker's maximum processing lease."
  type        = number
  default     = 300

  validation {
    condition     = var.task_queue_visibility_timeout >= 30 && var.task_queue_visibility_timeout <= 43200
    error_message = "task_queue_visibility_timeout must be between 30 and 43200 seconds."
  }
}

variable "task_queue_max_receive_count" {
  description = "Receives before a task message moves to the task DLQ."
  type        = number
  default     = 5

  validation {
    condition     = floor(var.task_queue_max_receive_count) == var.task_queue_max_receive_count && var.task_queue_max_receive_count >= 1 && var.task_queue_max_receive_count <= 1000
    error_message = "task_queue_max_receive_count must be a whole number between 1 and 1000."
  }
}

variable "task_queue_age_alarm_seconds" {
  description = "Age of the oldest task message that triggers an alarm."
  type        = number
  default     = 300
}

# ---------------------------------------------------------------------------
# Approval notification path (relay Lambda, consumer Lambda, SES)
# ---------------------------------------------------------------------------

variable "ses_sender_identity" {
  description = "Verified SES sender email identity. SendEmail is limited to this identity."
  type        = string

  validation {
    condition     = can(regex("^[^@[:space:]]+@[^@[:space:]]+\\.[^@[:space:]]+$", var.ses_sender_identity))
    error_message = "ses_sender_identity must be an email address such as sender@example.com."
  }
}

variable "portal_base_url" {
  description = "HTTPS URL of the reviewer portal used in notification links."
  type        = string

  validation {
    condition     = can(regex("^https://[A-Za-z0-9.-]+(/[^[:space:]]*)?$", var.portal_base_url))
    error_message = "portal_base_url must be an https URL."
  }
}

variable "relay_lambda_s3_bucket" {
  description = "S3 bucket holding the relay Lambda deployment package (built outside this module)."
  type        = string
}

variable "relay_lambda_s3_key" {
  description = "S3 key of the relay Lambda deployment package."
  type        = string
}

variable "consumer_lambda_s3_bucket" {
  description = "S3 bucket holding the notification consumer Lambda deployment package."
  type        = string
}

variable "consumer_lambda_s3_key" {
  description = "S3 key of the notification consumer Lambda deployment package."
  type        = string
}

variable "lambda_handler" {
  description = "Handler for both Lambda functions."
  type        = string
  default     = "handler.lambda_handler"
}

# ---------------------------------------------------------------------------
# Alarms
# ---------------------------------------------------------------------------

variable "alarm_action_arns" {
  description = "SNS topic or other ARNs notified by alarms. Empty means alarms record state only."
  type        = list(string)
  default     = []
}
