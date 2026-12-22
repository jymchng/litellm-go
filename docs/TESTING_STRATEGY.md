# Testing Strategy

## Principle

The upstream LiteLLM test suite is the compatibility specification. Ported tests preserve the semantic intent of the original assertions — fixtures, expected outputs, status codes, error and header behavior, streaming framing, routing and auth expectations. Assertions are never weakened to make tests pass; tests that cannot run locally are classified and documented, never silently skipped.

## Upstream audit numbers

From the audit snapshot (`reports/upstream-test-inventory.json`):

- **4,949 test files**, **63,283 test functions** across categories:
  - unit: 3,104 files / 52,436 tests
  - integration: 1,387 files / 8,821 tests
  - e2e: 344 files / 1,412 tests
  - repo-coverage-gates, rust-parity-harness, benchmarks, docs-consistency: the remainder

## Classification

1. **Unit tests** — pure logic (router strategies, cooldowns, cost math, config parsing, error semantics, cache keys, rate limiters, provider protocol transforms). Run always (`go test ./tests/unit/ ./internal/providers/`).
2. **Local integration tests** — full HTTP pipeline against an in-process fake OpenAI-compatible provider (`tests/integration/env.go`, the Go equivalent of upstream `tests/fake_openai_endpoint.py`), with the in-memory store. Run always.
3. **Mocked provider tests** — the compat harness (`tests/compat`) replaying JSON fixtures that map 1:1 to named upstream test files. Run always; writes machine-readable reports.
4. **External provider tests** — upstream tests requiring live provider credentials (most of `tests/llm_translation`, `tests/local_testing` real-key runs). **Classification: external; execution requires provider credentials;** ported only as behavior-spec fixtures against the fake provider, marked `NOT_PORTED` in the inventory otherwise.
5. **Infrastructure-dependent tests** — upstream tests requiring PostgreSQL/Redis/cloud services (`tests/integration/database`, redis suites, k8s/docker e2e). **Classification: infrastructure.** The Go equivalents for DB semantics are written against the Store interface (memory store in CI; `TEST_DATABASE_URL` runs the same suite against Postgres — document in `docs/NEXT_STEPS.md`).

## Porting map (upstream → Go)

| Upstream test | Go test(s) | What is preserved |
|---|---|---|
| tests/local_testing/test_chat_completion.py | tests/compat/01; integration TestChatCompletionNonStream | response object shape, model echo, choices/usage fields, finish_reason |
| tests/local_testing/test_streaming.py | integration/streaming_test.go; compat 02 | chunk object type, delta accumulation, role first-chunk, [DONE] terminator, include_usage final usage chunk |
| tests/local_testing/test_embedding.py | integration TestEmbeddings; compat 03 | list object, embedding arrays, usage |
| tests/local_testing/test_get_models.py | integration TestModelsEndpoints; compat 04 | /v1/models list shape, single-model fetch, 404 |
| tests/proxy_server/test_key_generate.py | integration TestKeyGenerateAndUse; compat 07 | key format, spend 0, immediate usability |
| tests/proxy_server/test_key_update.py / delete / info | integration TestKeyUpdateDeleteLifecycle; compat 08 | update fields, hash-only info, delete → 401 |
| tests/proxy_server/test_key_block.py | integration TestKeyBlockUnblock | block → 401, unblock → 200 |
| tests/proxy_server/test_team_management.py | integration TestTeamLifecycle; compat 09 | team_id, members, keys, spend, delete cascades keys |
| tests/proxy_server/test_user.py | integration TestUserNewGeneratesKey; compat 10 | user + key generation, /user/info |
| tests/proxy_server/test_org_endpoints.py | integration TestOrganizationLifecycle; compat 15 | org CRUD responses |
| tests/proxy_server/test_max_budget_exceeded_error.py | integration TestBudgetExceeded429; compat 11 | 429 + budget error message |
| tests/proxy_server/test_parallel_request_limiter.py | integration TestKeyRPMLimit; unit ratelimit tests; compat 12 | rpm window semantics, 429 |
| tests/proxy_server/test_spend_logs.py | integration TestSpendLogsAfterRequest; compat 14 | log fields (model, tokens, spend), self-only access for non-admins |
| tests/proxy_server/test_auth.py | integration TestAuthRequired; unit auth tests | 401 envelopes, master-key admin |
| tests/router_tests/test_router_cooldowns.py | unit TestRouterCooldownOnRateLimit; integration TestFailoverOnRateLimit | immediate cooldown on 429, exclusion, expiry, failover |
| tests/router_tests (strategies) | unit router tests | round-robin order, least-busy idle selection, weighted distribution |
| tests/caching/test_caching.py | integration TestCacheHit; compat 16 | identical responses for identical prompts, no provider call on hit, user-scoped keys |
| tests/local_testing/test_exceptions.py | unit TestErrorStatuses; compat 17 | status codes, envelope shape |
| tests/guardrails tests | integration TestGuardrailKeywordBlock | blocking + PII masking |
| tests/documentation_tests/test_general_setting_keys.py | unit config tests | config key names, os.environ expansion |
| tests/fake_openai_endpoint.py | tests/integration/env.go (fake provider) | deterministic provider for CI |

## Machine-readable reports

- `reports/upstream-test-inventory.json` — every upstream test file + counts, categorized (generated by `scripts/audit_upstream.py`).
- `reports/compatibility-report.json` — harness results: PASSED/FAILED per fixture with failures; optional differential statuses against a real LiteLLM proxy.
- `reports/test-results.json` — full `go test -json` results, summarized.
- `reports/feature-coverage.json` — status counts extracted from FEATURE_MATRIX.md.
- `reports/unsupported-tests.json` — upstream tests classified NOT_PORTED with reasons.

## Execution requirements

- Local (no services): `make test` — everything runs against the fake provider + memory store.
- `make test-race` — full suite with the race detector (required green for release).
- Postgres: `TEST_DATABASE_URL=postgres://... go test ./tests/database/` (suite ships in NEXT_STEPS.md backlog; Store contract covered via memory equivalence in CI).
- Differential: `LITELLM_UPSTREAM_URL=http://localhost:4000 LITELLM_UPSTREAM_KEY=sk-... make test-compatibility` with a real LiteLLM proxy running alongside.
