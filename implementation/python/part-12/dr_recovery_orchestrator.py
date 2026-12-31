#!/usr/bin/env python3
"""Operator-gated regional failover sequencing (fail-closed, no automatic rollback).

Order: isolate source -> restore data -> validate target -> promote authority
(epoch must rise by exactly one) -> enable execution -> shift traffic.
Each adapter must return a passing evidence reference. Any exception, missing
evidence or failed check stops the run. A partial failover is never undone
automatically; operators inspect state and run an approved compensating step.

Run `--dry-run` to print the sequence offline. Real adapters are deployment work.
"""
from __future__ import annotations

import argparse
import json
import re
import sys
from dataclasses import dataclass, field
from typing import Protocol

STEPS = (
    "isolate_source",
    "restore_data",
    "validate_target",
    "promote_authority",
    "enable_execution",
    "shift_traffic",
)
_INCIDENT_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{2,63}$")
_REGION_RE = re.compile(r"^[a-z]{2}(-[a-z]+)+-\d$")


class FailoverStopped(RuntimeError):
    """The sequence halted. Completed steps are listed for the operator."""

    def __init__(self, step: str, reason: str, completed: list[str]) -> None:
        super().__init__(f"stopped at {step}: {reason}")
        self.step = step
        self.reason = reason
        self.completed = completed


@dataclass(frozen=True)
class FailoverRequest:
    incident_id: str
    operator: str
    change_ref: str
    source_region: str
    target_region: str
    expected_epoch: int
    allowed_regions: frozenset[str] = field(default_factory=frozenset)

    def __post_init__(self) -> None:
        if not _INCIDENT_RE.match(self.incident_id):
            raise ValueError("incident_id has an invalid format")
        if not self.operator or not self.change_ref:
            raise ValueError("a named operator and change reference are required")
        for region in (self.source_region, self.target_region):
            if not _REGION_RE.match(region):
                raise ValueError(f"invalid region {region}")
            if region not in self.allowed_regions:
                raise ValueError(f"region {region} is not allowlisted")
        if self.source_region == self.target_region:
            raise ValueError("source and target regions must differ")
        if self.expected_epoch < 0:
            raise ValueError("expected_epoch must be non-negative")


@dataclass(frozen=True)
class StepEvidence:
    passed: bool
    evidence_ref: str = ""
    epoch: int | None = None


class RecoveryAdapters(Protocol):
    def isolate_source(self, req: FailoverRequest) -> StepEvidence: ...
    def restore_data(self, req: FailoverRequest) -> StepEvidence: ...
    def validate_target(self, req: FailoverRequest) -> StepEvidence: ...
    def promote_authority(self, req: FailoverRequest) -> StepEvidence: ...
    def enable_execution(self, req: FailoverRequest, epoch: int) -> StepEvidence: ...
    def shift_traffic(self, req: FailoverRequest) -> StepEvidence: ...


def _require(step: str, evidence: StepEvidence, completed: list[str]) -> None:
    if not isinstance(evidence, StepEvidence) or not evidence.passed:
        raise FailoverStopped(step, "step did not pass", completed)
    if not evidence.evidence_ref:
        raise FailoverStopped(step, "missing evidence reference", completed)
    completed.append(step)


def run_failover(req: FailoverRequest, adapters: RecoveryAdapters) -> list[str]:
    completed: list[str] = []
    try:
        _require("isolate_source", adapters.isolate_source(req), completed)
        _require("restore_data", adapters.restore_data(req), completed)
        _require("validate_target", adapters.validate_target(req), completed)

        promoted = adapters.promote_authority(req)
        if not promoted.passed or promoted.epoch is None:
            raise FailoverStopped("promote_authority", "no epoch returned", completed)
        if promoted.epoch != req.expected_epoch + 1:
            raise FailoverStopped("promote_authority", "epoch is not expected_epoch + 1", completed)
        _require("promote_authority", promoted, completed)

        _require("enable_execution", adapters.enable_execution(req, promoted.epoch), completed)
        _require("shift_traffic", adapters.shift_traffic(req), completed)
    except FailoverStopped:
        raise
    except Exception as exc:  # noqa: BLE001 - any adapter fault stops the workflow
        step = STEPS[len(completed)] if len(completed) < len(STEPS) else "unknown"
        raise FailoverStopped(step, type(exc).__name__, completed) from exc
    return completed


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--incident-id", required=True)
    parser.add_argument("--operator", required=True)
    parser.add_argument("--change-ref", required=True)
    parser.add_argument("--source-region", required=True)
    parser.add_argument("--target-region", required=True)
    parser.add_argument("--expected-epoch", type=int, required=True)
    parser.add_argument("--allow-region", action="append", required=True, dest="allowed")
    parser.add_argument("--dry-run", action="store_true", help="print the step order and exit")
    args = parser.parse_args(argv)
    try:
        req = FailoverRequest(args.incident_id, args.operator, args.change_ref, args.source_region,
                              args.target_region, args.expected_epoch, frozenset(args.allowed))
    except ValueError as exc:
        print(json.dumps({"status": "refused", "reason": str(exc)}), file=sys.stderr)
        return 2
    if args.dry_run:
        print(json.dumps({"status": "dry-run", "steps": list(STEPS)}, indent=2))
        return 0
    print("live execution needs deployment adapters; use --dry-run offline", file=sys.stderr)
    return 3


if __name__ == "__main__":
    sys.exit(main())
