#!/usr/bin/env python3
"""Independent outbox publisher: bounded cycles, paginated, graceful shutdown.

The publisher reads task-outbox records and sends pointer-only SQS messages.
It cannot read task state or invoke a model (separate IAM role).
"""
from __future__ import annotations

import argparse
import os
import signal
import sys
import threading
from typing import Callable, Mapping

from trace_context import TraceContext


def run_cycles(publish: Callable[[], int], cycles: int, interval: float, stop: threading.Event) -> int:
    """Run at most `cycles` publish passes. The pause between passes ends early when `stop` is set."""
    total = 0
    for index in range(cycles):
        if stop.is_set():
            break
        total += publish()
        if index < cycles - 1:
            stop.wait(interval)
    return total


def main(argv: list[str] | None = None, environ: Mapping[str, str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="EAIP outbox publisher (bounded cycles).")
    parser.add_argument("--outbox-table", required=True)
    parser.add_argument("--index-name", required=True, help="GSI keyed by publish_status")
    parser.add_argument("--queue-url", required=True)
    parser.add_argument("--region", default=os.environ.get("AWS_REGION", "us-east-1"))
    parser.add_argument("--max-cycles", type=int, default=1)
    parser.add_argument("--interval", type=float, default=5.0)
    parser.add_argument("--traceparent", default=None, help="publisher-local fallback trace context")
    parser.add_argument("--task-table", default=None,
                        help="durable task table, read consistently to get the requester when signing")
    args = parser.parse_args(argv)
    if args.max_cycles < 1:
        parser.error("--max-cycles must be at least 1")
    env = dict(os.environ if environ is None else environ)

    import boto3
    from aws_adapters import OutboxPublisher
    from signed_execution_context import ConfigError, signer_from_env

    try:
        signer = signer_from_env(env, boto3.client("kms", region_name=args.region))
    except ConfigError as exc:
        print(f"refusing to start: {exc}", file=sys.stderr)
        return 2
    if signer is not None and not args.task_table:
        print("refusing to start: signed publishing requires --task-table", file=sys.stderr)
        return 2

    publisher = OutboxPublisher(
        boto3.client("dynamodb", region_name=args.region),
        boto3.client("sqs", region_name=args.region),
        args.outbox_table, args.index_name, args.queue_url,
        local_trace=TraceContext.from_fields(args.traceparent) if args.traceparent else None,
        context_signer=signer, task_table=args.task_table,
        policy_revision=env.get("EAIP_POLICY_REVISION"),
    )
    stop = threading.Event()
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda *_: stop.set())
    published = run_cycles(publisher.publish_pending, args.max_cycles, args.interval, stop)
    print(f"published={published}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
