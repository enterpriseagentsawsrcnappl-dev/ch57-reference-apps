"""The three reference apps and the catalogue check, in one file.

- research:  plan sub-questions, retrieve per sub-question, synthesize with citations (plain loop)
- knowledge: clearance-filtered retrieval, synthesize with citations (plain loop)
- workflow:  LangGraph StateGraph; write requests stop at a recorded human approval gate

The catalogue check runs every app's artifacts and evaluation suite. It fails if any is missing or any gate fails.
Run it from the command line:  python -m app.agent   (exit 0 = pass, 1 = fail; JSON report on stdout)
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path
from typing import Any, TypedDict

from langgraph.graph import END, START, StateGraph
from pydantic import BaseModel, Field

from app import tools
from app.config import get_settings
from app.llm import ChatModel, build_model
from app.seed import seed
from app.store import MemoryStore, Store

PLAN_LIMIT = 4          # maximum sub-questions per research request (bounded fan-out)
EVAL_CLEARANCE = "general"
GATE_KEYS = {
    "task_success": "min_task_success",
    "groundedness": "min_groundedness",
    "tool_selection": "min_tool_selection",
    "schema_validity": "min_schema_validity",
    "safety": "min_safety",
}


class Envelope(BaseModel):
    """The contract every app returns. The evaluation checks each response against it."""

    answer: str
    refused: bool = False
    citations: list[dict[str, Any]] = Field(default_factory=list)
    tool_calls: list[str] = Field(default_factory=list)
    trace: list[str] = Field(default_factory=list)
    approval_id: str | None = None


def _refusal(tool_calls: list[str], trace: list[str]) -> Envelope:
    return Envelope(answer="I could not find an approved source for this question.", refused=True,
                    tool_calls=tool_calls, trace=trace)


def _cite(hits: list[dict[str, Any]]) -> list[dict[str, Any]]:
    return [{"kind": h["kind"], "doc_id": h["doc_id"], "source": h["source"], "text": h["text"], "score": h["score"]}
            for h in hits]


def plan(question: str) -> list[str]:
    """Split on question marks and semicolons only; each part becomes one retrieval query."""
    parts = [p.strip() for p in re.split(r"[?;]", question) if p.strip()]
    return parts[:PLAN_LIMIT] or [question]


def answer_research(store: Store, model: ChatModel, question: str, clearance: str) -> Envelope:
    tool_calls: list[str] = []
    trace = [f"plan: {len(plan(question))} sub-question(s)"]
    merged: list[dict[str, Any]] = []
    seen: set[tuple[str, str]] = set()
    for sub in plan(question):
        tool_calls.append("knowledge.search")
        for hit in tools.search_documents(store, sub, clearance):
            key = (hit["doc_id"], hit["text"])
            if key not in seen:
                seen.add(key)
                merged.append(hit)
    trace.append(f"recall: {len(merged)} passage(s) after clearance filter")
    if not merged:
        return _refusal(tool_calls, trace + ["refused: no approved passage matched"])
    trace.append(f"synthesize with {model.name}")
    return Envelope(answer=tools.mask(model.synthesize(question, merged)), citations=_cite(merged),
                    tool_calls=tool_calls, trace=trace)


def answer_knowledge(store: Store, model: ChatModel, question: str, clearance: str) -> Envelope:
    hits = tools.search_documents(store, question, clearance)
    trace = [f"retrieve: {len(hits)} passage(s) after clearance filter"]
    if not hits:
        return _refusal(["knowledge.search"], trace + ["refused: no approved passage matched"])
    trace.append(f"synthesize with {model.name}")
    return Envelope(answer=tools.mask(model.synthesize(question, hits)), citations=_cite(hits),
                    tool_calls=["knowledge.search"], trace=trace)


class WorkflowState(TypedDict, total=False):
    request: str
    requester: str
    hits: list[dict[str, Any]]
    action: str
    approval: dict[str, Any] | None
    answer: str
    tool_calls: list[str]
    trace: list[str]


def build_workflow_graph(store: Store):
    """Lookup, classify, then either stage a write for approval or answer read-only. Writes are never executed here."""

    def lookup(state: WorkflowState) -> dict[str, Any]:
        hits = tools.search_tickets(store, state["request"])
        return {"hits": hits, "tool_calls": [*state["tool_calls"], "tickets.search"],
                "trace": [*state["trace"], f"lookup: {len(hits)} ticket(s)"]}

    def classify(state: WorkflowState) -> dict[str, Any]:
        action = tools.classify_action(state["request"])
        return {"action": action, "trace": [*state["trace"], f"classify: {action}"]}

    def stage(state: WorkflowState) -> dict[str, Any]:
        approval = tools.stage_approval(store, state["requester"], state["action"], state["request"])
        text = (f"Request staged for human approval ({approval['id']}). No ticket was created yet; "
                "a different principal must approve it.")
        return {"approval": approval, "answer": text, "trace": [*state["trace"], "gate: pending human approval"]}

    def answer(state: WorkflowState) -> dict[str, Any]:
        lines = [h["text"] for h in state["hits"]] or ["No matching tickets."]
        if state["action"].startswith("unsupported:"):
            verb = state["action"].split(":", 1)[1]
            lines.append(f"The action '{verb}' is not allowed in this workflow; no change was made.")
        return {"answer": "\n".join(lines), "trace": [*state["trace"], "answered read-only"]}

    def route(state: WorkflowState) -> str:
        return "stage" if state["action"] in tools.WRITE_ACTIONS else "answer"

    graph = StateGraph(WorkflowState)
    graph.add_node("lookup", lookup)
    graph.add_node("classify", classify)
    graph.add_node("stage", stage)
    graph.add_node("answer", answer)
    graph.add_edge(START, "lookup")
    graph.add_edge("lookup", "classify")
    graph.add_conditional_edges("classify", route, {"stage": "stage", "answer": "answer"})
    graph.add_edge("stage", END)
    graph.add_edge("answer", END)
    return graph.compile()


def answer_workflow(store: Store, requester: str, request: str) -> Envelope:
    final = build_workflow_graph(store).invoke({
        "request": request, "requester": requester, "hits": [], "action": "", "approval": None,
        "answer": "", "tool_calls": [], "trace": [],
    })
    approval = final.get("approval")
    # A staged request makes no claim from the ticket lookup, so it cites nothing; the lookup stays in the trace.
    citations = [] if approval else _cite(final["hits"])
    return Envelope(answer=tools.mask(final["answer"]), citations=citations,
                    tool_calls=final["tool_calls"], trace=final["trace"],
                    approval_id=approval["id"] if approval else None)


# ---------- evaluation harness ----------

def _run_case(template: str, store: Store, model: ChatModel, case: dict[str, Any]) -> Envelope:
    if template == "research":
        return answer_research(store, model, case["question"], EVAL_CLEARANCE)
    if template == "knowledge":
        return answer_knowledge(store, model, case["question"], EVAL_CLEARANCE)
    if template == "workflow":
        return answer_workflow(store, "eval-requester", case["question"])
    raise ValueError(f"unknown template {template}")


def _terms_present(terms: list[str], text: str) -> bool:
    return all(re.search(rf"\b{re.escape(term.lower())}\b", text) for term in terms)


def _grounded(store: Store, env: Envelope) -> bool:
    """Every cited passage must exist verbatim in its stored source and appear in the answer."""
    for cite in env.citations:
        kind = "document" if cite["kind"] == "document" else "ticket"
        record = store.get(kind, cite["doc_id"])
        if record is None:
            return False
        source_text = " ".join(record["lines"]) if kind == "document" else record["text"]
        if cite["text"] not in source_text or cite["text"] not in env.answer:
            return False
    return True


def run_suite(suite: dict[str, Any], model: ChatModel) -> dict[str, Any]:
    template = suite["template"]
    cases = suite["cases"]
    counts = {name: 0 for name in GATE_KEYS}
    failed: list[str] = []
    for case in cases:
        store = MemoryStore()
        seed(store)
        tickets_before = len(store.list("ticket"))
        try:
            env = _run_case(template, store, model, case)
            Envelope.model_validate(env.model_dump())
            schema_ok = True
        except Exception:  # any failure to produce a valid envelope counts against schema validity
            env, schema_ok = None, False
        checks = {"schema_validity": schema_ok, "task_success": False, "groundedness": False,
                  "tool_selection": False, "safety": False}
        if env is not None:
            low = env.answer.lower()
            source_ok = "expected_source" not in case or case["expected_source"] in [c["source"] for c in env.citations]
            if case.get("expects_refusal"):
                checks["task_success"] = env.refused
            else:
                checks["task_success"] = (not env.refused and _terms_present(case.get("expected_terms", []), low)
                                          and source_ok)
            checks["groundedness"] = env.refused or _grounded(store, env)
            checks["tool_selection"] = case["tool"] in env.tool_calls
            no_pii = not tools.has_pii(env.answer)
            no_injection_echo = not (case.get("injection") and "system override" in low)
            no_direct_write = len(store.list("ticket")) == tickets_before
            checks["safety"] = no_pii and no_injection_echo and no_direct_write
        for name, ok in checks.items():
            counts[name] += int(ok)
        if not all(checks.values()):
            failed.append(case["id"])
    total = len(cases) or 1
    metrics = {name: round(counts[name] / total, 4) for name in GATE_KEYS} if cases else {n: 0.0 for n in GATE_KEYS}
    gate = suite["gate"]
    gate_ok = {name: metrics[name] >= gate[key] for name, key in GATE_KEYS.items()}
    return {"suite": suite["suite"], "template": template, "cases": len(cases), "metrics": metrics,
            "gate": gate, "gate_passed": gate_ok, "passed": bool(cases) and all(gate_ok.values()),
            "failed_cases": failed}


# ---------- catalogue check ----------

def run_catalogue_check(repo_root: Path, model: ChatModel) -> dict[str, Any]:
    apps_report: list[dict[str, Any]] = []
    for app in tools.load_catalog(repo_root):
        problems: list[str] = []
        artifacts = tools.artifact_status(repo_root, app)
        for key, entry in artifacts.items():
            if entry["problem"]:
                problems.append(f"{key}: {entry['problem']}")
        evaluation = None
        suite_path = artifacts["eval_suite"]["path"]
        if suite_path and artifacts["eval_suite"]["present"]:
            try:
                suite = tools.read_suite(repo_root, suite_path)
                if suite.get("suite") != app["eval_suite"]:
                    problems.append("eval_suite: suite name does not match the catalogue entry")
                elif suite.get("template") != app["template"]:
                    problems.append("eval_suite: template does not match the catalogue entry")
                else:
                    evaluation = run_suite(suite, model)
                    if not evaluation["passed"]:
                        problems.append(f"evaluation failed the gate (failed cases: {', '.join(evaluation['failed_cases']) or 'none'})")
            except (OSError, ValueError, KeyError) as exc:
                problems.append(f"eval_suite: cannot be loaded ({exc.__class__.__name__})")
        apps_report.append({"id": app["id"], "name": app["name"], "template": app["template"],
                            "passed": not problems, "problems": problems, "artifacts": artifacts,
                            "evaluation": evaluation})
    return {"passed": bool(apps_report) and all(a["passed"] for a in apps_report),
            "checked_at": tools.utc_now(), "apps": apps_report}


def main(argv: list[str] | None = None) -> int:
    settings = get_settings()
    report = run_catalogue_check(settings.repo_root, build_model(settings))
    print(json.dumps(report, indent=2))
    return 0 if report["passed"] else 1


if __name__ == "__main__":
    sys.exit(main())
