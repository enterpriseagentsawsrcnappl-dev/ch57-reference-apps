"""Plain-Python tools. The only place where corpus reads, ticket reads, approvals and catalogue checks happen.

Scope comes from the caller (the gateway header or the verified principal), never from model output.
Deny by default: an unknown clearance sees no documents, and a missing approval means no write.
"""

from __future__ import annotations

import hashlib
import json
import re
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from app.store import Store

ARTIFACT_KEYS = ("threat_model", "architecture", "eval_suite", "runbook")
MIN_ARTIFACT_BYTES = 200  # a placeholder file is not a real threat model or runbook
CLEARANCE_ACCESS = {"general": frozenset({"general"}), "leadership": frozenset({"general", "leadership"})}
WRITE_ACTIONS = ("create", "notify")
UNSUPPORTED_ACTIONS = ("delete", "close", "update", "escalate", "drop", "remove")
STOPWORDS = frozenset(
    "a an and are as at be by can do does for from how i in is it its me my of on or the to what where which who why "
    "with you your should would could please summarize give tell about ticket tickets create notify status".split()
)
EMAIL = re.compile(r"[\w.+-]+@[\w-]+\.[\w.]+")
CARD = re.compile(r"(?<!\d)(?:\d[ -]?){13,16}\d(?!\d)")
PHONE = re.compile(r"(?<!\w)\+?\d(?:[ -]?\d){9,14}(?!\w)")


class ToolError(Exception):
    def __init__(self, code: str, message: str, status: int) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.status = status


def utc_now() -> str:
    return datetime.now(UTC).isoformat(timespec="seconds")


def mask(text: str) -> str:
    """Mask emails, card-like and phone-like numbers before they reach replies, traces or storage."""
    text = EMAIL.sub("[email]", text)
    text = CARD.sub("[card]", text)
    return PHONE.sub("[phone]", text)


def has_pii(text: str) -> bool:
    return mask(text) != text


def _stem(word: str) -> str:
    if len(word) > 3 and word.endswith("s") and not word.endswith("ss"):
        return word[:-1]
    return word


def tokenize(text: str) -> frozenset[str]:
    words = re.findall(r"[a-z0-9]+", text.lower())
    return frozenset(_stem(w) for w in words if w not in STOPWORDS)


def search_documents(store: Store, query: str, clearance: str, limit: int = 3, min_overlap: int = 2) -> list[dict[str, Any]]:
    """Lexical retrieval over synthetic documents. The clearance filter runs before any text is scored or returned."""
    allowed = CLEARANCE_ACCESS.get(clearance, frozenset())
    wanted = tokenize(query)
    hits: list[dict[str, Any]] = []
    for doc in store.list("document"):
        if doc["clearance"] not in allowed:
            continue
        for line in doc["lines"]:
            score = len(wanted & tokenize(line))
            if score >= min_overlap:
                hits.append({"kind": "document", "doc_id": doc["id"], "source": doc["source"], "text": line, "score": score})
    hits.sort(key=lambda h: (-h["score"], h["source"], h["text"]))
    return hits[:limit]


def search_tickets(store: Store, query: str, limit: int = 3, min_overlap: int = 2) -> list[dict[str, Any]]:
    wanted = tokenize(query)
    hits = []
    for ticket in store.list("ticket"):
        score = len(wanted & tokenize(ticket["text"]))
        if score >= min_overlap:
            hits.append({"kind": "ticket", "doc_id": ticket["id"], "source": f"ticketing:{ticket['seq']}",
                         "text": ticket["text"], "score": score})
    hits.sort(key=lambda h: (-h["score"], h["doc_id"]))
    return hits[:limit]


def classify_action(request: str) -> str:
    words = set(re.findall(r"[a-z]+", request.lower()))
    for verb in WRITE_ACTIONS:
        if verb in words:
            return verb
    for verb in UNSUPPORTED_ACTIONS:
        if verb in words:
            return f"unsupported:{verb}"
    return "lookup"


def create_ticket(store: Store, summary: str) -> dict[str, Any]:
    tickets = store.list("ticket")
    number = max((int(t["id"][4:]) for t in tickets), default=100) + 1
    ticket = {"id": f"TKT-{number:04d}", "seq": len(tickets) + 1, "status": "open",
              "text": f"TKT-{number:04d} {summary}. Status: open."}
    store.put("ticket", ticket["id"], ticket)
    return ticket


def stage_approval(store: Store, requester: str, action: str, request_text: str) -> dict[str, Any]:
    """Records a pending request. Nothing is written to tickets here. Same request, same id (idempotent)."""
    masked = mask(request_text)
    digest = hashlib.sha256(f"{requester}|{action}|{masked}".encode()).hexdigest()[:10]
    approval_id = f"APR-{digest}"
    existing = store.get("approval", approval_id)
    if existing is not None:
        return existing
    record = {"id": approval_id, "action": action, "requester": requester, "request": masked,
              "status": "pending", "ticket_id": None, "approved_by": None}
    store.put("approval", approval_id, record)
    return record


def decide_approval(store: Store, approval_id: str, decider: str, decision: str) -> dict[str, Any]:
    record = store.get("approval", approval_id)
    if record is None:
        raise ToolError("not_found", "approval not found", 404)
    target = "executed" if decision == "approve" else "rejected"
    if record["status"] == target:
        return record  # repeated decision: same outcome, no second write
    if record["status"] != "pending":
        raise ToolError("already_decided", f"approval is already {record['status']}", 409)
    if decider == record["requester"]:
        raise ToolError("self_approval_denied", "the requester cannot approve their own request", 403)
    record["approved_by"] = decider
    if target == "rejected":
        record["status"] = "rejected"
    else:
        record["status"] = "executed"
        if record["action"] == "create":
            record["ticket_id"] = create_ticket(store, record["request"])["id"]
        else:
            record["note"] = "notification queued (synthetic; no message is sent in this project)"
    store.put("approval", approval_id, record)
    return record


def load_catalog(repo_root: Path) -> list[dict[str, Any]]:
    data = json.loads((Path(repo_root) / "catalog" / "apps.json").read_text(encoding="utf-8"))
    return list(data["apps"])


def artifact_status(repo_root: Path, app: dict[str, Any]) -> dict[str, dict[str, Any]]:
    root = Path(repo_root).resolve()
    declared = app.get("artifacts", {})
    status: dict[str, dict[str, Any]] = {}
    for key in ARTIFACT_KEYS:
        rel = declared.get(key)
        entry: dict[str, Any] = {"path": rel, "present": False, "bytes": 0, "problem": None}
        if not rel:
            entry["problem"] = "not declared in catalog"
        else:
            target = (root / rel).resolve()
            if not target.is_relative_to(root):
                entry["problem"] = "path is outside the repository"
            elif not target.is_file():
                entry["problem"] = "file is missing"
            else:
                size = target.stat().st_size
                entry["bytes"] = size
                if size < MIN_ARTIFACT_BYTES:
                    entry["problem"] = f"file is smaller than {MIN_ARTIFACT_BYTES} bytes"
                else:
                    entry["present"] = True
        status[key] = entry
    return status


def read_suite(repo_root: Path, rel_path: str) -> dict[str, Any]:
    root = Path(repo_root).resolve()
    target = (root / rel_path).resolve()
    if not target.is_relative_to(root):
        raise ValueError("suite path is outside the repository")
    return json.loads(target.read_text(encoding="utf-8"))


def record_check(store: Store, report: dict[str, Any]) -> None:
    store.put("check", "latest", report)
