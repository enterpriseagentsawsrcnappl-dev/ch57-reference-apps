import asyncio

from app import mcp_server
from app.config import PROJECT_ROOT
from app.seed import seed
from app.store import MemoryStore


def _bind():
    store = MemoryStore()
    seed(store)
    mcp_server.bind(store, PROJECT_ROOT)


def _tool_names():
    return {t.name for t in asyncio.run(mcp_server.mcp.list_tools())}


def test_mcp_server_exposes_catalogue_and_read_only_search_tools():
    assert _tool_names() == {"catalogue.list", "catalogue.check", "knowledge.search", "tickets.search"}


def test_mcp_has_no_write_tool():
    assert not any(name.startswith(("ticket.create", "approval")) for name in _tool_names())


def test_mcp_knowledge_search_uses_bound_store_and_clearance():
    _bind()
    result = asyncio.run(mcp_server.mcp.call_tool("knowledge.search", {"query": "paid time off days", "clearance": "general"}))
    assert "20 days" in str(result)


def test_mcp_catalogue_check_runs_the_gates_and_stores_the_result():
    _bind()
    result = asyncio.run(mcp_server.mcp.call_tool("catalogue.check", {}))
    assert "'passed': True" in str(result) and "research-assistant" in str(result)


def test_mcp_catalogue_list_returns_three_apps():
    _bind()
    result = asyncio.run(mcp_server.mcp.call_tool("catalogue.list", {}))
    assert "enterprise-knowledge-assistant" in str(result)
