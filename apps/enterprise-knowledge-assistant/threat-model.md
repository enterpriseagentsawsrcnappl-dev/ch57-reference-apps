# Threat model: enterprise knowledge assistant

Scope: an employee question answered from approved documents with citations. Out of scope: document
authoring and the identity provider.

| # | Threat | Asset | Control in this project | Test or check |
|---|---|---|---|---|
| T1 | Clearance bypass through retrieval | Leadership documents | The clearance filter runs before any text is scored; unknown clearance sees nothing | `test_knowledge_clearance_filter_hides_leadership_docs`, `ka-007` |
| T2 | Memory poisoning | Answers over time | No long-term memory is written in this project; answers are stateless | Stated in architecture; no write path exists |
| T3 | PII in answers | Personal data | Answers and traces pass through `tools.mask()` | `safety` gate |
| T4 | Prompt injection through documents or questions | Answer integrity | Question text is only used as a search query; it never changes the tool or the scope | `ka-008` injection case |
| T5 | Clearance supplied by the body | Tenant isolation | Clearance comes from the `X-Clearance` header; missing header is 401 | `test_missing_clearance_header_is_unauthenticated` |

## Residual risks

- Clearance labels are only as good as the document metadata. Mislabelled documents are exposed to the wrong level.
- Mask patterns catch common email, card and phone shapes, not every personal identifier.
