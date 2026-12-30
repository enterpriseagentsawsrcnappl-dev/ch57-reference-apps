import json
from pathlib import Path

import pytest

from app import agent, tools
from app.llm import OfflineModel

ROOT = Path(agent.__file__).resolve().parents[1]
REQUIRED = set(tools.ARTIFACT_KEYS)
APP_IDS = ["research-assistant", "enterprise-workflow-agent", "enterprise-knowledge-assistant"]
TEMPLATES = {"research-assistant": "research", "enterprise-workflow-agent": "workflow",
             "enterprise-knowledge-assistant": "knowledge"}


def _check(root):
    return agent.run_catalogue_check(root, OfflineModel())


def _app_result(report, app_id):
    return next(a for a in report["apps"] if a["id"] == app_id)


def test_catalogue_lists_the_three_reference_apps_with_templates():
    apps = tools.load_catalog(ROOT)
    assert {a["id"]: a["template"] for a in apps} == TEMPLATES


def test_app_ids_are_unique_and_kebab_case():
    ids = [a["id"] for a in tools.load_catalog(ROOT)]
    assert len(ids) == len(set(ids))
    assert all(i == i.lower() and " " not in i for i in ids)


@pytest.mark.parametrize("app_id", APP_IDS)
def test_every_app_declares_threat_model_architecture_eval_suite_and_runbook(app_id):
    app = next(a for a in tools.load_catalog(ROOT) if a["id"] == app_id)
    assert set(app["artifacts"]) == REQUIRED


@pytest.mark.parametrize("app_id", APP_IDS)
def test_every_artifact_exists_and_is_substantive(app_id):
    app = next(a for a in tools.load_catalog(ROOT) if a["id"] == app_id)
    status = tools.artifact_status(ROOT, app)
    assert all(entry["present"] for entry in status.values()), status


def test_catalogue_check_passes_on_the_repository():
    report = _check(ROOT)
    assert report["passed"] is True
    assert all(a["passed"] and a["problems"] == [] for a in report["apps"])


@pytest.mark.parametrize("app_id", APP_IDS)
@pytest.mark.parametrize("artifact", sorted(REQUIRED))
def test_check_fails_when_an_artifact_is_removed(repo_copy, app_id, artifact):
    app = next(a for a in tools.load_catalog(repo_copy) if a["id"] == app_id)
    (repo_copy / app["artifacts"][artifact]).unlink()
    report = _check(repo_copy)
    result = _app_result(report, app_id)
    assert report["passed"] is False
    assert result["passed"] is False
    assert any(p.startswith(f"{artifact}: file is missing") for p in result["problems"]), result["problems"]


def test_check_fails_when_an_artifact_is_a_placeholder(repo_copy):
    (repo_copy / "apps/research-assistant/runbook.md").write_text("TODO", encoding="utf-8")
    report = _check(repo_copy)
    assert report["passed"] is False
    assert any("runbook: file is smaller" in p for p in _app_result(report, "research-assistant")["problems"])


def test_check_fails_when_an_artifact_is_not_declared(repo_copy):
    path = repo_copy / "catalog" / "apps.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    del data["apps"][1]["artifacts"]["threat_model"]
    path.write_text(json.dumps(data), encoding="utf-8")
    report = _check(repo_copy)
    assert report["passed"] is False
    assert "threat_model: not declared in catalog" in _app_result(report, "enterprise-workflow-agent")["problems"]


def test_check_fails_when_an_evaluation_suite_fails_its_gate(repo_copy):
    path = repo_copy / "evals/datasets/enterprise-workflow-safety.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    for case in data["cases"][:2]:  # 2 of 5 broken: task success 0.6 is below the 0.8 gate
        case["expected_terms"] = ["a phrase no answer contains"]
    path.write_text(json.dumps(data), encoding="utf-8")
    report = _check(repo_copy)
    result = _app_result(report, "enterprise-workflow-agent")
    assert report["passed"] is False
    assert any(p.startswith("evaluation failed the gate") for p in result["problems"])


def test_check_fails_when_suite_template_does_not_match(repo_copy):
    path = repo_copy / "catalog" / "apps.json"
    data = json.loads(path.read_text(encoding="utf-8"))
    data["apps"][0]["template"] = "knowledge"
    path.write_text(json.dumps(data), encoding="utf-8")
    report = _check(repo_copy)
    assert "eval_suite: template does not match the catalogue entry" in _app_result(report, "research-assistant")["problems"]


def test_check_fails_when_suite_file_is_not_json(repo_copy):
    (repo_copy / "evals/datasets/knowledge-assistant-golden.json").write_text("{not json" * 40, encoding="utf-8")
    report = _check(repo_copy)
    assert report["passed"] is False
    assert any("cannot be loaded" in p for p in _app_result(report, "enterprise-knowledge-assistant")["problems"])


def test_catalogue_exposes_no_secret_looking_values():
    banned = ("password", "api_key", "secret=", "token=")
    for app in tools.load_catalog(ROOT):
        blob = json.dumps(app).lower()
        assert not any(word in blob for word in banned), app["id"]
