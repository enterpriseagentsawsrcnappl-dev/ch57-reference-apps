"""Record store: MemoryStore for tests and the local demo, PostgresStore for the compose stack.

Records are (kind, record_id) -> JSON body. Writes are upserts, so retries are idempotent.
"""

from __future__ import annotations

import copy
from typing import Any, Protocol


class Store(Protocol):
    def put(self, kind: str, record_id: str, body: dict[str, Any]) -> None: ...
    def get(self, kind: str, record_id: str) -> dict[str, Any] | None: ...
    def list(self, kind: str) -> list[dict[str, Any]]: ...


class MemoryStore:
    def __init__(self) -> None:
        self._data: dict[tuple[str, str], dict[str, Any]] = {}

    def put(self, kind: str, record_id: str, body: dict[str, Any]) -> None:
        self._data[(kind, record_id)] = copy.deepcopy(body)

    def get(self, kind: str, record_id: str) -> dict[str, Any] | None:
        record = self._data.get((kind, record_id))
        return copy.deepcopy(record) if record is not None else None

    def list(self, kind: str) -> list[dict[str, Any]]:
        return [copy.deepcopy(v) for (k, _), v in self._data.items() if k == kind]


class PostgresStore:  # pragma: no cover - exercised by the compose check, not by unit tests
    def __init__(self, url: str) -> None:
        import psycopg

        self._url = url
        with psycopg.connect(url, autocommit=True) as conn:
            conn.execute(
                "CREATE TABLE IF NOT EXISTS records ("
                " kind text NOT NULL, record_id text NOT NULL, body jsonb NOT NULL,"
                " seq bigserial, PRIMARY KEY (kind, record_id))"
            )

    def put(self, kind: str, record_id: str, body: dict[str, Any]) -> None:
        import psycopg
        from psycopg.types.json import Jsonb

        with psycopg.connect(self._url, autocommit=True) as conn:
            conn.execute(
                "INSERT INTO records (kind, record_id, body) VALUES (%s, %s, %s)"
                " ON CONFLICT (kind, record_id) DO UPDATE SET body = EXCLUDED.body",
                (kind, record_id, Jsonb(body)),
            )

    def get(self, kind: str, record_id: str) -> dict[str, Any] | None:
        import psycopg

        with psycopg.connect(self._url, autocommit=True) as conn:
            row = conn.execute("SELECT body FROM records WHERE kind = %s AND record_id = %s", (kind, record_id)).fetchone()
        return row[0] if row else None

    def list(self, kind: str) -> list[dict[str, Any]]:
        import psycopg

        with psycopg.connect(self._url, autocommit=True) as conn:
            rows = conn.execute("SELECT body FROM records WHERE kind = %s ORDER BY seq", (kind,)).fetchall()
        return [row[0] for row in rows]


def build_store(database_url: str | None) -> Store:
    if database_url:
        return PostgresStore(database_url)  # pragma: no cover
    return MemoryStore()
