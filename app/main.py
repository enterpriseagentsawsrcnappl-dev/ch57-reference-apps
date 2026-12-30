"""HTTP API for the reference-app catalogue and the three apps. Swagger UI at /docs, OpenAPI at /openapi.json."""

from __future__ import annotations

from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Any, Literal

from fastapi import Depends, FastAPI, Header, HTTPException, Path, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field

from app import agent, mcp_server
from app import tools
from app.config import Settings, get_settings
from app.llm import build_model
from app.seed import seed
from app.store import Store, build_store

@asynccontextmanager
async def lifespan(_app: FastAPI) -> AsyncIterator[None]:
    startup()
    yield


app = FastAPI(
    lifespan=lifespan,
    title="Reference Application Catalogue (ch57)",
    version="0.1.0",
    description="Lists the research, workflow and knowledge reference apps, runs their catalogue check, "
                "and exposes each app. Demo data is synthetic.",
)


class ErrorOut(BaseModel):
    code: str
    message: str


class ArtifactOut(BaseModel):
    path: str | None
    present: bool
    bytes: int
    problem: str | None


class EvaluationOut(BaseModel):
    suite: str
    template: str
    cases: int
    metrics: dict[str, float]
    gate_passed: dict[str, bool]
    passed: bool
    failed_cases: list[str]


class AppCheckOut(BaseModel):
    id: str
    name: str
    template: str
    passed: bool
    problems: list[str]
    artifacts: dict[str, ArtifactOut]
    evaluation: EvaluationOut | None


class CheckOut(BaseModel):
    passed: bool
    checked_at: str
    apps: list[AppCheckOut]


class AppOut(BaseModel):
    id: str
    name: str
    template: str
    description: str
    status: str
    eval_suite: str
    check_status: Literal["passing", "failing", "not_checked"] = Field(description="Result of the latest check.")
    last_check: dict[str, Any] | None = Field(default=None, description="Latest check result for this app.")
    artifacts: dict[str, ArtifactOut]


class QuestionIn(BaseModel):
    question: str = Field(min_length=1, max_length=500, examples=["How many days of paid time off do employees accrue each year?"])


class WorkflowRequestIn(BaseModel):
    request: str = Field(min_length=1, max_length=500, examples=["Create a ticket for the urgent payment gateway latency issue"])


class CitationOut(BaseModel):
    kind: str
    doc_id: str
    source: str
    text: str
    score: int


class AnswerOut(BaseModel):
    answer: str
    refused: bool
    citations: list[CitationOut]
    tool_calls: list[str]
    trace: list[str] = Field(description="Ordered steps (no personal data).")


class WorkflowOut(AnswerOut):
    approval_id: str | None = Field(default=None, description="Set when the request was staged for approval.")


class ApprovalOut(BaseModel):
    id: str
    action: str
    requester: str
    request: str
    status: Literal["pending", "executed", "rejected"]
    ticket_id: str | None
    approved_by: str | None
    note: str | None = None


class DecisionIn(BaseModel):
    decision: Literal["approve", "reject"]


_state: dict[str, Any] = {}


def get_store() -> Store:
    return _state["store"]


def get_settings_dep() -> Settings:
    return _state["settings"]


def get_principal(x_principal_id: str | None = Header(default=None)) -> str:
    """The verified principal comes from the X-Principal-Id header set by the gateway, never from the body."""
    if not x_principal_id:
        raise HTTPException(status_code=401, detail={"code": "unauthenticated", "message": "X-Principal-Id header is required"})
    return x_principal_id


def get_clearance(x_clearance: str | None = Header(default=None)) -> str:
    if not x_clearance:
        raise HTTPException(status_code=401, detail={"code": "unauthenticated", "message": "X-Clearance header is required"})
    return x_clearance


def startup() -> None:
    settings = get_settings()
    store = build_store(settings.database_url)
    seed(store)
    _state["store"] = store
    _state["settings"] = settings
    _state["model"] = build_model(settings)
    mcp_server.bind(store, settings.repo_root)


@app.exception_handler(HTTPException)
async def http_error(request: Request, exc: HTTPException) -> JSONResponse:
    detail = exc.detail if isinstance(exc.detail, dict) else {"code": "error", "message": str(exc.detail)}
    return JSONResponse(status_code=exc.status_code, content=detail)


@app.exception_handler(tools.ToolError)
async def tool_error(request: Request, exc: tools.ToolError) -> JSONResponse:
    return JSONResponse(status_code=exc.status, content={"code": exc.code, "message": exc.message})


def _app_out(record: dict[str, Any], latest: dict[str, Any] | None) -> AppOut:
    last = None
    if latest is not None:
        for item in latest["apps"]:
            if item["id"] == record["id"]:
                last = {"passed": item["passed"], "problems": item["problems"], "checked_at": latest["checked_at"]}
    check_status = "not_checked" if last is None else ("passing" if last["passed"] else "failing")
    return AppOut(
        id=record["id"], name=record["name"], template=record["template"], description=record["description"],
        status=record["status"], eval_suite=record["eval_suite"], check_status=check_status, last_check=last,
        artifacts={k: ArtifactOut(**v) for k, v in tools.artifact_status(get_settings_dep().repo_root, record).items()},
    )


@app.get("/health/live", tags=["health"], summary="Liveness probe")
def live() -> dict[str, str]:
    return {"status": "ok"}


@app.get("/health/ready", tags=["health"], summary="Readiness probe")
def ready() -> dict[str, Any]:
    settings = get_settings_dep()
    return {"status": "ok", "model": settings.model_provider, "store": "postgres" if settings.database_url else "memory"}


@app.get("/v1/apps", response_model=list[AppOut], tags=["catalogue"], summary="List the reference apps with artifact status and last check")
def list_apps(store: Store = Depends(get_store)) -> list[AppOut]:
    latest = store.get("check", "latest")
    return [_app_out(r, latest) for r in tools.load_catalog(get_settings_dep().repo_root)]


@app.get("/v1/apps/{app_id}", response_model=AppOut, tags=["catalogue"], summary="Get one reference app",
         responses={404: {"model": ErrorOut}})
def get_app(app_id: str = Path(min_length=1, max_length=80), store: Store = Depends(get_store)) -> AppOut:
    for record in tools.load_catalog(get_settings_dep().repo_root):
        if record["id"] == app_id:
            return _app_out(record, store.get("check", "latest"))
    raise HTTPException(status_code=404, detail={"code": "not_found", "message": "reference app not found"})


@app.post("/v1/checks", response_model=CheckOut, tags=["catalogue"],
          summary="Run the catalogue check (artifacts and evaluation gates) and store the result")
def run_check(store: Store = Depends(get_store)) -> CheckOut:
    report = agent.run_catalogue_check(get_settings_dep().repo_root, _state["model"])
    tools.record_check(store, report)
    return CheckOut(**report)


@app.get("/v1/checks/latest", response_model=CheckOut, tags=["catalogue"], summary="Latest stored check result",
         responses={404: {"model": ErrorOut}})
def latest_check(store: Store = Depends(get_store)) -> CheckOut:
    report = store.get("check", "latest")
    if report is None:
        raise HTTPException(status_code=404, detail={"code": "not_found", "message": "no check has been run yet"})
    return CheckOut(**report)


@app.post("/v1/research/questions", response_model=AnswerOut, tags=["research"],
          summary="Ask the research assistant a multi-part question",
          responses={401: {"model": ErrorOut}})
def ask_research(body: QuestionIn, clearance: str = Depends(get_clearance), store: Store = Depends(get_store)) -> AnswerOut:
    env = agent.answer_research(store, _state["model"], body.question, clearance)
    return AnswerOut(**env.model_dump(exclude={"approval_id"}))


@app.post("/v1/knowledge/questions", response_model=AnswerOut, tags=["knowledge"],
          summary="Ask the knowledge assistant a question (clearance filtered)",
          responses={401: {"model": ErrorOut}})
def ask_knowledge(body: QuestionIn, clearance: str = Depends(get_clearance), store: Store = Depends(get_store)) -> AnswerOut:
    env = agent.answer_knowledge(store, _state["model"], body.question, clearance)
    return AnswerOut(**env.model_dump(exclude={"approval_id"}))


@app.post("/v1/workflow/requests", response_model=WorkflowOut, tags=["workflow"],
          summary="Submit a service request; create and notify requests are staged for approval",
          responses={401: {"model": ErrorOut}})
def submit_workflow(body: WorkflowRequestIn, principal: str = Depends(get_principal),
                    store: Store = Depends(get_store)) -> WorkflowOut:
    env = agent.answer_workflow(store, principal, body.request)
    return WorkflowOut(**env.model_dump())


@app.get("/v1/workflow/approvals", response_model=list[ApprovalOut], tags=["workflow"],
         summary="List approval records")
def list_approvals(store: Store = Depends(get_store)) -> list[ApprovalOut]:
    return [ApprovalOut(**r) for r in store.list("approval")]


@app.post("/v1/workflow/approvals/{approval_id}/decision", response_model=ApprovalOut, tags=["workflow"],
          summary="Approve or reject a staged request (the requester cannot decide their own)",
          responses={401: {"model": ErrorOut}, 403: {"model": ErrorOut}, 404: {"model": ErrorOut},
                     409: {"model": ErrorOut}})
def decide(body: DecisionIn, approval_id: str = Path(min_length=1, max_length=80), principal: str = Depends(get_principal),
           store: Store = Depends(get_store)) -> ApprovalOut:
    return ApprovalOut(**tools.decide_approval(store, approval_id, principal, body.decision))
