"""MCP server exposing the catalogue and read-only search tools (Model Context Protocol, FastMCP).

Run over stdio for an MCP client:  python -m app.mcp_server
Clearance is a tool argument supplied by the host (the gateway), and the tools only read.
Writes are not exposed over MCP: they go through the approval API only.
"""

from __future__ import annotations

from pathlib import Path
from typing import Any

from mcp.server.fastmcp import FastMCP

from app import agent
from app import tools as ref_tools
from app.config import get_settings
from app.llm import build_model
from app.seed import seed
from app.store import Store, build_store

mcp = FastMCP("reference-apps")
_ctx: dict[str, Any] = {}


def bind(store: Store, repo_root: Path) -> None:
    _ctx["store"] = store
    _ctx["repo_root"] = repo_root


def _s() -> Store:
    if "store" not in _ctx:
        store = build_store(get_settings().database_url)
        seed(store)
        bind(store, get_settings().repo_root)
    return _ctx["store"]


@mcp.tool(name="catalogue.list")
def catalogue_list() -> list[dict[str, Any]]:
    """The three reference applications with their template and status."""
    return [{"id": a["id"], "name": a["name"], "template": a["template"], "status": a["status"]}
            for a in ref_tools.load_catalog(_ctx.get("repo_root") or get_settings().repo_root)]


@mcp.tool(name="catalogue.check")
def catalogue_check() -> dict[str, Any]:
    """Run the catalogue check: artifacts present and every evaluation suite passing its gate."""
    root = _ctx.get("repo_root") or get_settings().repo_root
    report = agent.run_catalogue_check(root, build_model(get_settings()))
    ref_tools.record_check(_s(), report)
    return report


@mcp.tool(name="knowledge.search")
def knowledge_search(query: str, clearance: str) -> list[dict[str, Any]]:
    """Approved passages that match the query, filtered by the caller's clearance (general or leadership)."""
    hits = ref_tools.search_documents(_s(), query, clearance)
    return [{"source": h["source"], "text": ref_tools.mask(h["text"]), "score": h["score"]} for h in hits]


@mcp.tool(name="tickets.search")
def tickets_search(query: str) -> list[dict[str, Any]]:
    """Read-only ticket lookup by words or ticket id."""
    return [{"source": h["source"], "text": h["text"], "score": h["score"]} for h in ref_tools.search_tickets(_s(), query)]


if __name__ == "__main__":
    mcp.run()
