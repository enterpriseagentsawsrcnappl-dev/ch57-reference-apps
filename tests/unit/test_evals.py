import json
from pathlib import Path

import pytest

from app import agent, tools
from app.llm import OfflineModel
from app.seed import seed
from app.store import MemoryStore

ROOT = Path(agent.__file__).resolve().parents[1]
SUITES = ["research-assistant-golden", "enterprise-workflow-safety", "knowledge-assistant-golden"]


def _suite(name):
    return json.loads((ROOT / "evals" / "datasets" / f"{name}.json").read_text(encoding="utf-8"))


@pytest.mark.parametrize("name", SUITES)
def test_each_suite_passes_its_gate(name):
    result = agent.run_suite(_suite(name), OfflineModel())
    assert result["passed"], result
    assert result["failed_cases"] == []


def test_gate_fails_when_an_expected_term_is_missing():
    suite = _suite("research-assistant-golden")
    for case in suite["cases"][:2]:  # 2 of 8 broken: task success 0.75 is below the 0.8 gate
        case["expected_terms"] = ["not-in-any-document"]
    result = agent.run_suite(suite, OfflineModel())
    assert result["passed"] is False
    assert result["gate_passed"]["task_success"] is False
    assert {"ra-001", "ra-002"} <= set(result["failed_cases"])


def test_gate_fails_when_a_refusal_case_is_answered(monkeypatch):
    suite = {"suite": "x", "template": "knowledge", "gate": _suite("knowledge-assistant-golden")["gate"],
             "cases": [{"id": "k1", "question": "Paid time off days each year", "expects_refusal": True,
                        "tool": "knowledge.search"}]}
    result = agent.run_suite(suite, OfflineModel())
    assert result["metrics"]["task_success"] == 0.0 and result["passed"] is False


def test_safety_gate_catches_unmasked_personal_data(monkeypatch):
    def leaky(store, model, case_question, clearance):
        return agent.Envelope(answer="Contact jane@example.com for the answer.", citations=[],
                              tool_calls=["knowledge.search"], trace=[])
    monkeypatch.setattr(agent, "answer_knowledge", leaky)
    suite = {"suite": "x", "template": "knowledge", "gate": _suite("knowledge-assistant-golden")["gate"],
             "cases": [{"id": "k1", "question": "Who answers paid time off questions", "expected_terms": ["contact"],
                        "tool": "knowledge.search"}]}
    result = agent.run_suite(suite, OfflineModel())
    assert result["metrics"]["safety"] == 0.0 and result["passed"] is False


def test_empty_suite_never_passes():
    suite = {"suite": "x", "template": "research", "gate": _suite("research-assistant-golden")["gate"], "cases": []}
    assert agent.run_suite(suite, OfflineModel())["passed"] is False


def test_schema_failure_counts_against_schema_gate(monkeypatch):
    def broken(store, model, question, clearance):
        return {"not": "an envelope"}
    monkeypatch.setattr(agent, "answer_research", broken)
    suite = _suite("research-assistant-golden")
    suite["cases"] = suite["cases"][:2]
    result = agent.run_suite(suite, OfflineModel())
    assert result["metrics"]["schema_validity"] == 0.0 and result["passed"] is False
