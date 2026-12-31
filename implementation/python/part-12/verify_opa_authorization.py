#!/usr/bin/env python3
"""Run the OPA authorization policy tests. Fails closed when OPA is absent.

Requires the pinned OPA CLI on PATH (or OPA_BIN). Runs `opa test` over the
policy directory and requires every test to pass and at least one test to run.
A passing local policy test does not prove the deployed API calls OPA for every
protected operation; that needs deployment integration tests.
"""
from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
from typing import Any, Sequence

EXIT_FAIL = 1
EXIT_NO_OPA = 2
EXPECTED_OPA_VERSION = "1.23.0"
DEFAULT_POLICY_DIR = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "..", "policy", "opa"))


class OPAUnavailable(RuntimeError):
    """The OPA CLI is missing, so no authorization check can be claimed."""


def find_opa(environ: dict[str, str] | None = None) -> str:
    env = os.environ if environ is None else environ
    candidate = env.get("OPA_BIN") or shutil.which("opa")
    if not candidate or not os.path.exists(candidate):
        raise OPAUnavailable("opa CLI not found; install the pinned version or set OPA_BIN")
    return candidate


def summarize(stdout: str) -> dict[str, int]:
    """Count passed and failed tests from `opa test --format json` (a flat list with a `fail` flag)."""
    tests: list[dict[str, Any]] = json.loads(stdout or "[]")
    failed = sum(1 for t in tests if t.get("fail"))
    return {"total": len(tests), "failed": failed, "passed": len(tests) - failed}


def check_version(opa: str, runner: Any = subprocess.run) -> None:
    proc = runner([opa, "version"], capture_output=True, text=True, check=False)
    if f"Version: {EXPECTED_OPA_VERSION}" not in proc.stdout:
        raise AssertionError(f"pinned OPA {EXPECTED_OPA_VERSION} required")


def run_policy_tests(opa: str, policy_dir: str, runner: Any = subprocess.run) -> dict[str, int]:
    if not os.path.isdir(policy_dir):
        raise FileNotFoundError(f"policy directory not found: {policy_dir}")
    check_version(opa, runner)
    proc = runner([opa, "test", "--format", "json", policy_dir], capture_output=True, text=True, check=False)
    stats = summarize(proc.stdout)
    if stats["failed"] or stats["total"] == 0:
        raise AssertionError(f"policy tests failed or none ran (exit {proc.returncode}, {stats})")
    return stats


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify OPA authorization policies (fails closed without OPA).")
    parser.add_argument("--policy-dir", default=DEFAULT_POLICY_DIR)
    args = parser.parse_args(argv)
    try:
        opa = find_opa()
        stats = run_policy_tests(opa, args.policy_dir)
    except OPAUnavailable as exc:
        print(json.dumps({"status": "refused", "reason": str(exc)}), file=sys.stderr)
        return EXIT_NO_OPA
    except (AssertionError, FileNotFoundError, json.JSONDecodeError) as exc:
        print(json.dumps({"status": "failed", "reason": str(exc)}), file=sys.stderr)
        return EXIT_FAIL
    print(json.dumps({"status": "passed", **stats}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
