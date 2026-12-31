#!/usr/bin/env python3
"""Collect a bounded AWS recovery evidence snapshot for an incident window.

Writes a JSON report. With --s3-bucket it also writes the report with S3 Object
Lock COMPLIANCE retention (the bucket must already have Object Lock enabled).
Any collection failure exits non-zero and writes no report.
Example:
  python implementation/python/part-12/collect_aws_recovery_evidence.py \
    --region us-east-1 --start 2026-01-01T00:00:00Z --end 2026-01-01T06:00:00Z \
    --table eaip-tasks --kms-key-id alias/eaip-context --change-id C0123456789ABCDEF \
    --output recovery-evidence.json
"""
from __future__ import annotations

import argparse
import json
import sys
from datetime import datetime, timedelta, timezone
from typing import Any, Mapping

from aws_recovery_collectors import (
    BackupCollector,
    CloudTrailCollector,
    CollectionError,
    DynamoDBCollector,
    KMSCollector,
    Route53Collector,
)

SCHEMA = "eaip.recovery-evidence.v1"
MAX_WINDOW = timedelta(days=7)


def parse_utc(value: str) -> datetime:
    parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if parsed.tzinfo is None:
        raise argparse.ArgumentTypeError("timestamps must include a timezone (use Z)")
    return parsed.astimezone(timezone.utc)


def build_report(clients: Mapping[str, Any], start: datetime, end: datetime,
                 tables: list[str], key_ids: list[str], change_ids: list[str],
                 generated_at: datetime | None = None) -> dict[str, Any]:
    """Build the evidence snapshot from injected clients. Raises CollectionError on any failure."""
    if end <= start:
        raise ValueError("end must be after start")
    if end - start > MAX_WINDOW:
        raise ValueError("window must not exceed 7 days")
    return {
        "schema": SCHEMA,
        "generated_at": (generated_at or datetime.now(timezone.utc)).isoformat(),
        "window": {"start": start.isoformat(), "end": end.isoformat()},
        "cloudtrail_events": CloudTrailCollector(clients["cloudtrail"]).events(start, end),
        "backup_jobs": BackupCollector(clients["backup"]).jobs(start, end),
        "tables": [DynamoDBCollector(clients["dynamodb"]).table(t) for t in tables],
        "kms_keys": [KMSCollector(clients["kms"]).key(k) for k in key_ids],
        "route53_changes": [Route53Collector(clients["route53"]).change(c) for c in change_ids],
        "note": "Evidence snapshot, not a compliance attestation.",
    }


def write_to_s3(s3_client: Any, bucket: str, key: str, body: bytes, retain_until: datetime) -> None:
    s3_client.put_object(Bucket=bucket, Key=key, Body=body, ObjectLockMode="COMPLIANCE",
                         ObjectLockRetainUntilDate=retain_until)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Collect AWS recovery evidence for an incident window.")
    parser.add_argument("--region", required=True)
    parser.add_argument("--start", type=parse_utc, required=True, help="ISO 8601 UTC, e.g. 2026-01-01T00:00:00Z")
    parser.add_argument("--end", type=parse_utc, required=True)
    parser.add_argument("--table", action="append", default=[], help="DynamoDB table name (repeatable)")
    parser.add_argument("--kms-key-id", action="append", default=[], help="KMS key ID or alias (repeatable)")
    parser.add_argument("--change-id", action="append", default=[], help="Route 53 change ID (repeatable)")
    parser.add_argument("--output", required=True, help="local JSON report path")
    parser.add_argument("--s3-bucket", help="existing Object Lock bucket for an anchored copy")
    parser.add_argument("--s3-key", help="object key for the anchored copy")
    parser.add_argument("--retain-until", type=parse_utc, help="COMPLIANCE retention end (required with --s3-bucket)")
    args = parser.parse_args(argv)
    if args.s3_bucket and (not args.s3_key or not args.retain_until):
        parser.error("--s3-bucket requires --s3-key and --retain-until")

    import boto3
    clients = {
        "cloudtrail": boto3.client("cloudtrail", region_name=args.region),
        "backup": boto3.client("backup", region_name=args.region),
        "dynamodb": boto3.client("dynamodb", region_name=args.region),
        "kms": boto3.client("kms", region_name=args.region),
        # Route 53 is a global service queried through us-east-1.
        "route53": boto3.client("route53", region_name="us-east-1"),
    }
    try:
        report = build_report(clients, args.start, args.end, args.table, args.kms_key_id, args.change_id)
    except (CollectionError, ValueError) as exc:
        print(json.dumps({"status": "failed", "reason": str(exc)}), file=sys.stderr)
        return 1
    body = json.dumps(report, indent=2, sort_keys=True).encode("utf-8")
    with open(args.output, "wb") as handle:
        handle.write(body)
    if args.s3_bucket:
        write_to_s3(boto3.client("s3", region_name=args.region), args.s3_bucket, args.s3_key, body,
                    args.retain_until)
    print(json.dumps({"status": "ok", "output": args.output}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
