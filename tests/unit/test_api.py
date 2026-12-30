import pytest

from app import main

P = {"X-Principal-Id": "alice"}
K = {"X-Clearance": "general"}


def test_health_live(client):
    assert client.get("/health/live").json() == {"status": "ok"}


def test_ready_reports_store_kind(client):
    body = client.get("/health/ready").json()
    assert body["store"] == "memory" and body["model"] == "offline"


def test_list_apps_shows_three_apps_with_artifacts_and_check_status(client):
    apps = client.get("/v1/apps").json()
    assert [a["template"] for a in apps] == ["research", "workflow", "knowledge"]
    assert all(a["check_status"] == "not_checked" for a in apps)
    assert all(all(v["present"] for v in a["artifacts"].values()) for a in apps)


def test_get_unknown_app_is_404_with_error_envelope(client):
    r = client.get("/v1/apps/not-an-app")
    assert r.status_code == 404 and r.json() == {"code": "not_found", "message": "reference app not found"}


def test_check_then_latest_and_app_status(client):
    assert client.get("/v1/checks/latest").status_code == 404
    r = client.post("/v1/checks")
    assert r.status_code == 200 and r.json()["passed"] is True
    latest = client.get("/v1/checks/latest").json()
    assert latest["passed"] is True and len(latest["apps"]) == 3
    app = client.get("/v1/apps/enterprise-workflow-agent").json()
    assert app["check_status"] == "passing" and app["last_check"]["passed"] is True


def test_research_question_returns_cited_answer(client):
    r = client.post("/v1/research/questions", json={"question": "How are model calls routed and where can restricted data go?"},
                    headers=K)
    body = r.json()
    assert r.status_code == 200 and body["refused"] is False and body["citations"]
    assert "approved providers" in body["answer"]


def test_missing_clearance_is_unauthenticated(client):
    r = client.post("/v1/knowledge/questions", json={"question": "paid time off days"})
    assert r.status_code == 401 and r.json()["code"] == "unauthenticated"


def test_leadership_question_is_refused_for_general_clearance(client):
    r = client.post("/v1/knowledge/questions", json={"question": "What are the leadership compensation bands?"}, headers=K)
    assert r.status_code == 200 and r.json()["refused"] is True


def test_empty_question_is_rejected_with_422(client):
    r = client.post("/v1/knowledge/questions", json={"question": ""}, headers=K)
    assert r.status_code == 422


def test_workflow_request_needs_principal(client):
    r = client.post("/v1/workflow/requests", json={"request": "What is the status of the VPN outage ticket?"})
    assert r.status_code == 401


def test_create_request_is_staged_then_approved_by_another_principal(client):
    staged = client.post("/v1/workflow/requests", json={"request": "Create a ticket for printer offline on floor 3"},
                         headers=P).json()
    apr = staged["approval_id"]
    assert apr and "approval" in staged["answer"]
    assert any(a["id"] == apr for a in client.get("/v1/workflow/approvals").json())

    self_decision = client.post(f"/v1/workflow/approvals/{apr}/decision", json={"decision": "approve"}, headers=P)
    assert self_decision.status_code == 403 and self_decision.json()["code"] == "self_approval_denied"

    approved = client.post(f"/v1/workflow/approvals/{apr}/decision", json={"decision": "approve"},
                           headers={"X-Principal-Id": "bob"})
    body = approved.json()
    assert approved.status_code == 200 and body["status"] == "executed" and body["ticket_id"]
    again = client.post(f"/v1/workflow/approvals/{apr}/decision", json={"decision": "approve"},
                        headers={"X-Principal-Id": "bob"}).json()
    assert again["ticket_id"] == body["ticket_id"]


def test_rejected_approval_cannot_later_be_approved(client):
    apr = client.post("/v1/workflow/requests", json={"request": "Notify the sales team about TKT-0101"},
                      headers=P).json()["approval_id"]
    client.post(f"/v1/workflow/approvals/{apr}/decision", json={"decision": "reject"}, headers={"X-Principal-Id": "bob"})
    r = client.post(f"/v1/workflow/approvals/{apr}/decision", json={"decision": "approve"}, headers={"X-Principal-Id": "bob"})
    assert r.status_code == 409 and r.json()["code"] == "already_decided"


def test_decision_on_unknown_approval_is_404(client):
    r = client.post("/v1/workflow/approvals/APR-none/decision", json={"decision": "approve"}, headers={"X-Principal-Id": "bob"})
    assert r.status_code == 404


def test_decision_body_must_be_approve_or_reject(client):
    r = client.post("/v1/workflow/approvals/APR-x/decision", json={"decision": "maybe"}, headers={"X-Principal-Id": "bob"})
    assert r.status_code == 422


def test_openapi_documents_every_route_with_summary_and_tags(client):
    spec = client.get("/openapi.json").json()
    expected = {
        ("/v1/apps", "get"), ("/v1/apps/{app_id}", "get"), ("/v1/checks", "post"), ("/v1/checks/latest", "get"),
        ("/v1/research/questions", "post"), ("/v1/knowledge/questions", "post"), ("/v1/workflow/requests", "post"),
        ("/v1/workflow/approvals", "get"), ("/v1/workflow/approvals/{approval_id}/decision", "post"),
        ("/health/live", "get"), ("/health/ready", "get"),
    }
    for path, method in expected:
        op = spec["paths"][path][method]
        assert op["summary"] and op["tags"], (path, method)
