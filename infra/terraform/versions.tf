terraform {
  required_version = "1.17.3"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "5.100.0"
    }
  }

  # Remote state is intentionally not configured here. Production must use a
  # locked, encrypted remote backend supplied by the environment (see README).
}

provider "aws" {
  region = var.region

  default_tags {
    tags = merge(var.tags, {
      Application = "EAIP"
      Environment = var.environment
      ManagedBy   = "terraform"
    })
  }
}
