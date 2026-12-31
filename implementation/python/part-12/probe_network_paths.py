#!/usr/bin/env python3
"""Bounded active network-path probes, standard library only.

Run inside the workload network namespace (ECS Exec or an approved diagnostic task).
For each allowlisted destination: DNS resolution, TCP connect, and (unless
--tcp-only) a certificate-verified TLS handshake. Explicit deny destinations
must refuse or time out at TCP. Destinations come from --config (default:
network-path-probes.json beside this script) plus any --allow/--deny flags.
The probe never sends credentials, headers or customer data.
Writes a JSON evidence file and exits 1 when any probe fails.
"""
from __future__ import annotations

import argparse
import json
import os
import socket
import ssl
import sys
from datetime import datetime, timezone
from typing import Any

HERE = os.path.dirname(os.path.abspath(__file__))
DEFAULT_CONFIG = os.path.join(HERE, "network-path-probes.json")


def parse_target(value: str) -> tuple[str, int]:
    host, sep, port = value.rpartition(":")
    if not sep or not host or not port.isdigit() or not 1 <= int(port) <= 65535:
        raise argparse.ArgumentTypeError(f"target must be host:port, got {value!r}")
    return host, int(port)


def load_config(path: str) -> dict[str, Any]:
    if not os.path.exists(path):
        return {"allow": [], "deny": [], "tcp_only": False, "timeout": 3.0}
    with open(path, encoding="utf-8") as handle:
        data = json.load(handle)
    if not isinstance(data, dict):
        raise ValueError("config must be a JSON object")
    return data


def probe_allow(host: str, port: int, timeout: float, tcp_only: bool) -> dict[str, Any]:
    result: dict[str, Any] = {"target": f"{host}:{port}", "kind": "allow", "dns": False, "tcp": False, "tls": None}
    try:
        socket.getaddrinfo(host, port)
        result["dns"] = True
    except OSError as exc:
        result["error"] = f"dns: {type(exc).__name__}"
        result["status"] = "FAIL"
        return result
    try:
        raw = socket.create_connection((host, port), timeout=timeout)
    except OSError as exc:
        result["error"] = f"tcp: {type(exc).__name__}"
        result["status"] = "FAIL"
        return result
    result["tcp"] = True
    if tcp_only:
        raw.close()
        result["status"] = "PASS"
        return result
    try:
        context = ssl.create_default_context()
        with context.wrap_socket(raw, server_hostname=host) as tls:
            result["tls"] = tls.version()
        result["status"] = "PASS"
    except (ssl.SSLError, OSError) as exc:
        raw.close()
        result["error"] = f"tls: {type(exc).__name__}"
        result["status"] = "FAIL"
    return result


def probe_deny(host: str, port: int, timeout: float) -> dict[str, Any]:
    result: dict[str, Any] = {"target": f"{host}:{port}", "kind": "deny"}
    try:
        conn = socket.create_connection((host, port), timeout=timeout)
    except OSError as exc:
        result.update(status="PASS", detail=f"connection refused or timed out ({type(exc).__name__})")
        return result
    conn.close()
    result.update(status="FAIL", detail="connection was established but must be denied")
    return result


def run_probes(allow: list[tuple[str, int]], deny: list[tuple[str, int]], timeout: float,
               tcp_only: bool) -> dict[str, Any]:
    results = [probe_allow(h, p, timeout, tcp_only) for h, p in allow]
    results += [probe_deny(h, p, timeout) for h, p in deny]
    failed = sum(1 for r in results if r["status"] == "FAIL")
    return {"generated_at": datetime.now(timezone.utc).isoformat(), "failed": failed, "results": results}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Bounded network-path probes for the EAIP workload.")
    parser.add_argument("--config", default=DEFAULT_CONFIG, help="JSON with allow, deny, tcp_only, timeout")
    parser.add_argument("--allow", action="append", type=parse_target, default=[], metavar="HOST:PORT")
    parser.add_argument("--deny", action="append", type=parse_target, default=[], metavar="HOST:PORT")
    parser.add_argument("--tcp-only", action="store_true", help="skip TLS handshakes")
    parser.add_argument("--timeout", type=float, default=None, help="seconds per connection attempt")
    parser.add_argument("--output", default="network-path-probes.json")
    args = parser.parse_args(argv)

    config = load_config(args.config)
    allow = [parse_target(v) for v in config.get("allow", [])] + args.allow
    deny = [parse_target(v) for v in config.get("deny", [])] + args.deny
    timeout = args.timeout if args.timeout is not None else float(config.get("timeout", 3.0))
    if not 0.5 <= timeout <= 30:
        parser.error("--timeout must be between 0.5 and 30 seconds")
    if not allow and not deny:
        parser.error("no targets: supply --allow/--deny or a --config file")
    tcp_only = args.tcp_only or bool(config.get("tcp_only", False))

    report = run_probes(allow, deny, timeout, tcp_only)
    with open(args.output, "w", encoding="utf-8") as handle:
        json.dump(report, handle, indent=2, sort_keys=True)
    print(json.dumps({"failed": report["failed"], "output": args.output}))
    return 1 if report["failed"] else 0


if __name__ == "__main__":
    sys.exit(main())
