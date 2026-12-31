"""Narrow, read-only AWS recovery evidence collectors. Clients are injected.

Each collector returns a projection only: IDs, names, states, timestamps and ARNs.
Raw CloudTrail event JSON, application data, key material and credentials are
never copied. Any failure raises CollectionError so a run never produces a report
that looks complete when it is not.
"""
from __future__ import annotations

from datetime import datetime
from typing import Any, Callable


class CollectionError(RuntimeError):
    """A control-plane read failed. The evidence run must fail."""


def _call(description: str, fn: Callable[..., dict[str, Any]], **kwargs: Any) -> dict[str, Any]:
    try:
        return fn(**kwargs)
    except Exception as exc:  # noqa: BLE001
        raise CollectionError(f"{description} failed: {type(exc).__name__}") from exc


def _iso(value: Any) -> str | None:
    if isinstance(value, datetime):
        return value.isoformat()
    return None if value is None else str(value)


class CloudTrailCollector:
    def __init__(self, client: Any) -> None:
        self._client = client

    def events(self, start: datetime, end: datetime, max_results: int = 50) -> list[dict[str, Any]]:
        """Bounded sample of management events in the window (not a complete audit export)."""
        response = _call("cloudtrail lookup", self._client.lookup_events,
                         StartTime=start, EndTime=end, MaxResults=max_results)
        projected = []
        for event in response.get("Events", []):
            projected.append({
                "event_id": event.get("EventId"),
                "event_name": event.get("EventName"),
                "event_time": _iso(event.get("EventTime")),
                "resource_names": [r.get("ResourceName") for r in event.get("Resources", [])
                                   if r.get("ResourceName")],
            })
        return projected


class BackupCollector:
    def __init__(self, client: Any) -> None:
        self._client = client

    def jobs(self, start: datetime, end: datetime) -> list[dict[str, Any]]:
        response = _call("backup job listing", self._client.list_backup_jobs,
                         ByCreatedAfter=start, ByCreatedBefore=end)
        return [{
            "backup_job_id": job.get("BackupJobId"),
            "state": job.get("State"),
            "recovery_point_arn": job.get("RecoveryPointArn"),
        } for job in response.get("BackupJobs", [])]


class DynamoDBCollector:
    def __init__(self, client: Any) -> None:
        self._client = client

    def table(self, table_name: str) -> dict[str, Any]:
        described = _call("dynamodb describe_table", self._client.describe_table, TableName=table_name)
        table = described.get("Table", {})
        backups = _call("dynamodb describe_continuous_backups", self._client.describe_continuous_backups,
                        TableName=table_name)
        pitr = backups.get("ContinuousBackupsDescription", {}).get("PointInTimeRecoveryDescription", {})
        return {
            "table_name": table_name,
            "table_status": table.get("TableStatus"),
            "sse_status": table.get("SSEDescription", {}).get("Status"),
            "pitr_status": pitr.get("PointInTimeRecoveryStatus"),
            "pitr_earliest": _iso(pitr.get("EarliestRestorableDateTime")),
            "pitr_latest": _iso(pitr.get("LatestRestorableDateTime")),
        }


class KMSCollector:
    def __init__(self, client: Any) -> None:
        self._client = client

    def key(self, key_id: str) -> dict[str, Any]:
        meta = _call("kms describe_key", self._client.describe_key, KeyId=key_id).get("KeyMetadata", {})
        return {"key_id": key_id, "key_state": meta.get("KeyState"),
                "key_usage": meta.get("KeyUsage"), "enabled": meta.get("Enabled")}


class Route53Collector:
    def __init__(self, client: Any) -> None:
        self._client = client

    def change(self, change_id: str) -> dict[str, Any]:
        info = _call("route53 get_change", self._client.get_change, Id=change_id).get("ChangeInfo", {})
        return {"change_id": change_id, "status": info.get("Status"),
                "submitted_at": _iso(info.get("SubmittedAt"))}
