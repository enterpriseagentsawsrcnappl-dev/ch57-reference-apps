# MCP tools and agent invocations

The FastMCP server (`app/mcp_server.py`) exposes four tools. Each calls the same function as a REST route.

```mermaid
sequenceDiagram
  participant M as "MCP client"
  participant T as "mcp_server tool"
  participant F as "app/tools.py or app/agent.py"
  participant S as "Record store"
  M->>T: knowledge.search(query, clearance)
  T->>F: search_documents (clearance filter first)
  F->>S: list documents
  F-->>T: passages, masked
  T-->>M: passages
  M->>T: catalogue.check()
  T->>F: run_catalogue_check
  T->>S: store latest report
  T-->>M: report
```

| Tool | Writes | Notes |
|---|---|---|
| `catalogue.list` | no | the three apps |
| `catalogue.check` | stores the report | runs the gates |
| `knowledge.search` | no | `clearance` is set by the host |
| `tickets.search` | no | lookup only |

No MCP tool creates tickets or decides approvals. Those stay behind the REST approval gate.
