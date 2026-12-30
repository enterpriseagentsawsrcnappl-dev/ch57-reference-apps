# Threat model: research assistant

Scope: one research request from an authenticated principal, through planning, retrieval over
synthetic documents, and a cited synthesis. Out of scope: the model provider's own controls.

| # | Threat | Asset | Control in this project | Test or check |
|---|---|---|---|---|
| T1 | Indirect prompt injection in retrieved text | Answer integrity | Retrieved text is data; the synthesizer never executes instructions found in it | `ra-*` cases in `evals/datasets/research-assistant-golden.json` |
| T2 | Cross-clearance retrieval | Confidential documents | Clearance filter runs before scoring; documents above the caller's clearance are never read into a hit | `test_knowledge_clearance_filter_hides_leadership_docs` |
| T3 | Unbounded fan-out (denial of wallet) | Model and retrieval budget | `plan()` caps sub-questions at `PLAN_LIMIT = 4` | `test_plan_is_capped` |
| T4 | PII echoed in answers and traces | Personal data | `tools.mask()` runs on every answer; `safety` metric counts unmasked output | `safety` in the eval gate |
| T5 | Unsupported claims | Answer correctness | Each cited passage must exist verbatim in its stored source and appear in the answer (`groundedness`) | `groundedness` in the eval gate |
| T6 | Forged scope from the request body | Tenant isolation | Clearance comes from the `X-Clearance` header set by the gateway; missing header is 401 | `test_missing_clearance_header_is_unauthenticated` |

## Residual risks

- Lexical retrieval can miss paraphrases; a refusal is safer than a guess, but recall is limited.
- The offline synthesizer only joins passages. The Bedrock adapter is not exercised here.
- Synthetic corpus only. Real documents need the platform's classification and retention rules.
