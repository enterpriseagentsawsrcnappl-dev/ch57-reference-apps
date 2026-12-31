"""Recovery evidence timeline with a SHA-256 hash chain.

Records hold references (ARNs, IDs, trace IDs), never sensitive content.
Sequence numbers are monotonic and each record commits to its predecessor.
The hash chain detects modification but is not a signature. Production should
anchor the event count and head digest in a separately administered S3 Object
Lock bucket.
"""
from __future__ import annotations

import fcntl
import hashlib
import json
import os
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any, Mapping

GENESIS = "0" * 64

# Event vocabulary and the metadata keys each event may carry.
EVENT_SCHEMA: dict[str, frozenset[str]] = {
    "SOURCE_ISOLATION_VERIFIED": frozenset({"evidence_ref", "region"}),
    "RECOVERY_POINT_SELECTED": frozenset({"evidence_ref", "recovery_point_arn", "recovery_point_time"}),
    "RESTORE_COMPLETED": frozenset({"evidence_ref", "backup_job_id", "table_name"}),
    "TENANT_ISOLATION_VALIDATED": frozenset({"evidence_ref", "trace_id"}),
    "KMS_CANARY_PASSED": frozenset({"evidence_ref", "key_id"}),
    "AUTHORITY_EPOCH_PROMOTED": frozenset({"evidence_ref", "epoch"}),
    "TARGET_EXECUTION_ENABLED": frozenset({"evidence_ref", "region"}),
    "TRAFFIC_SHIFTED": frozenset({"evidence_ref", "cloudtrail_event_id"}),
}
_FORBIDDEN_KEY_FRAGMENTS = ("token", "secret", "password", "credential", "prompt", "payload")


class EvidenceRejected(ValueError):
    """A record was refused: unknown event, unapproved field or sensitive-looking key."""


def validate_metadata(event: str, metadata: Mapping[str, Any]) -> dict[str, Any]:
    if event not in EVENT_SCHEMA:
        raise EvidenceRejected(f"unknown event {event}")
    unapproved = set(metadata) - EVENT_SCHEMA[event]
    if unapproved:
        raise EvidenceRejected(f"unapproved fields for {event}: {sorted(unapproved)}")
    for key in metadata:
        if any(fragment in key.lower() for fragment in _FORBIDDEN_KEY_FRAGMENTS):
            raise EvidenceRejected("sensitive-looking field name")
    return dict(metadata)


def _digest(record: Mapping[str, Any]) -> str:
    body = json.dumps(record, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    return hashlib.sha256(body.encode("utf-8")).hexdigest()


@dataclass(frozen=True)
class EvidenceRecord:
    seq: int
    incident_id: str
    event: str
    at: str
    metadata: dict[str, Any]
    prev_hash: str
    hash: str


class EvidenceJournal:
    """Append-only JSON Lines journal protected by an OS file lock and fsync."""

    def __init__(self, path: str) -> None:
        self._path = path

    def append(self, incident_id: str, event: str, metadata: Mapping[str, Any],
               at: datetime | None = None) -> EvidenceRecord:
        if not incident_id:
            raise EvidenceRejected("incident_id is required")
        clean = validate_metadata(event, metadata)
        stamp = (at or datetime.now(timezone.utc)).astimezone(timezone.utc).isoformat()
        with open(self._path, "a+", encoding="utf-8") as handle:
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX)
            try:
                handle.seek(0)
                records = [json.loads(line) for line in handle if line.strip()]
                last_seq = records[-1]["seq"] if records else 0
                prev = records[-1]["hash"] if records else GENESIS
                body = {"seq": last_seq + 1, "incident_id": incident_id, "event": event,
                        "at": stamp, "metadata": clean, "prev_hash": prev}
                body["hash"] = _digest(body)
                handle.seek(0, os.SEEK_END)
                handle.write(json.dumps(body, sort_keys=True) + "\n")
                handle.flush()
                os.fsync(handle.fileno())
            finally:
                fcntl.flock(handle.fileno(), fcntl.LOCK_UN)
        return EvidenceRecord(**body)

    def verify(self) -> bool:
        """True when sequence numbers, links and digests are all consistent."""
        if not os.path.exists(self._path):
            return True
        prev = GENESIS
        with open(self._path, encoding="utf-8") as handle:
            for expected_seq, line in enumerate((l for l in handle if l.strip()), start=1):
                record = json.loads(line)
                if record.get("seq") != expected_seq or record.get("prev_hash") != prev:
                    return False
                body = {k: v for k, v in record.items() if k != "hash"}
                if _digest(body) != record.get("hash"):
                    return False
                prev = record["hash"]
        return True


def compute_rto(declared_at: datetime, validated_at: datetime) -> float:
    """RTO in seconds: incident declaration to validated recovery completion."""
    if validated_at < declared_at:
        raise ValueError("recovery cannot complete before declaration")
    return (validated_at - declared_at).total_seconds()


def compute_rpo(last_replicated_write: datetime | None, recovery_point: datetime | None) -> float | None:
    """RPO in seconds. Missing timestamps return None (unknown), never zero."""
    if last_replicated_write is None or recovery_point is None:
        return None
    return max(0.0, (last_replicated_write - recovery_point).total_seconds())
