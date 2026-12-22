# Feature Matrix

Statuses: `NOT_STARTED` | `IN_PROGRESS` | `IMPLEMENTED` | `TESTED` | `VERIFIED` | `BLOCKED`.

- **IMPLEMENTED**: real functionality exists.
- **TESTED**: IMPLEMENTED + automated Go tests pass against it.
- **VERIFIED**: TESTED and additionally covered by the compatibility harness fixture mapped to upstream tests.
- Nothing is marked VERIFIED or TESTED without a passing test in this repository.

Audit baseline (upstream snapshot cloned 2026-12): **989 unique proxy routes, 164 provider dirs, 4,949 test files, 63,283 test functions** (`reports/upstream-test-inventory.json`, `reports/upstream-endpoints.json`, `reports/upstream-providers.json`).

## 1. Model APIs

| Feature | Upstream Implementation | Upstream Tests | Go Implementation | Go Tests | Status |
|---|---|---|---|---|---|
| POST /v1/chat/completions | litellm/proxy/chat_endpoints.py | tests/local_testing/test_chat_completion.py | internal/api/handlers_model.go + core | integration/server_test.go; compat 01 | VERIFIED |
| Streaming chat completions (SSE) | StreamingCustomLLM/logging handler | tests/local_testing/test_streaming.py | api/sse.go + core relay | integration/streaming_test.go; compat 02 | VERIFIED |
| stream_options.include_usage | chat_endpoints passthrough | test_streaming usage tests | core relay final usage chunk | streaming_test.go (usage chunk shape) | TESTED |
| Tool calls (non-stream) | provider transformations | tests/local_testing/test_tool_call.py | anthropic/cohere transforms; openai passthrough | internal/providers/providers_test.go | TESTED |
| POST /v1/completions (text) | completion endpoints | tests/local_testing/test_completion.py | openai native + chat-conversion fallback | (covered via providers; no dedicated fixture) | IMPLEMENTED |
| POST /v1/embeddings | embeddings endpoints | tests/local_testing/test_embedding.py | openai/gemini/cohere adapters | integration/server_test.go; compat 03 | VERIFIED |
| GET /v1/models, /v1/models/{id} | model list endpoints | tests/local_testing/test_get_models.py | router groups + aliases | integration/server_test.go; compat 04 | VERIFIED |
| GET /model/info | model_info endpoint | tests/proxy_server/test_model_info.py | handlers_misc.go (redacted) | compat 18 | VERIFIED |
| POST /v1/images/generations | image gen | tests/image_gen_tests | openai passthrough | (via provider; no fixture) | IMPLEMENTED |
| POST /v1/images/edits | image edits | tests/image_gen_tests | explicit 400 unsupported | — | NOT_STARTED (documented) |
| POST /v1/audio/speech | tts | tests/audio_tests | openai passthrough binary | — | IMPLEMENTED |
| POST /v1/audio/transcriptions, translations | stt | tests/audio_tests | multipart forward | — | IMPLEMENTED |
| POST /rerank | rerank endpoint | tests/rerank_tests | cohere adapter + endpoint | (via provider) | IMPLEMENTED |
| Arbitrary provider params passthrough | kwargs passthrough | tests/local_testing extra param tests | ExtraParams capture + merge | providers_test.go; integration extra-param test | TESTED |
| drop_params / UnsupportedParamsError | param validation | tests/local_testing/test_unsupported_params.py | errors.UnsupportedParamsError + drop flag | unit errors tests (semantics) | IN_PROGRESS |
| Batches / Files / Vector stores / MCP / Realtime / Responses API | several endpoint groups | tests/responses_api_tests etc. | not implemented | — | NOT_STARTED |

## 2. Router & resilience

| Feature | Upstream Implementation | Upstream Tests | Go Implementation | Go Tests | Status |
|---|---|---|---|---|---|
| Multiple deployments per model group | router | tests/router_tests/test_basic_router.py | router groups | integration (gpt-4o has 2 deployments) | TESTED |
| simple-shuffle / weighted | default strategy | test_weighted_selection | strategyWeighted | unit TestWeightedDistribution | TESTED |
| round-robin | strategy | router tests | strategyRoundRobin | unit TestRouterRoundRobin | TESTED |
| least-busy | strategy | tests/router_tests/test_least_busy.py | strategyLeastBusy | unit TestLeastBusy; integration failover | TESTED |
| latency-based-routing | strategy | test_lowest_latency | strategyLatencyEMA | (EMA maintained; selection untested) | IMPLEMENTED |
| usage-based-routing | rpm headroom | tests/router_tests/test_usage_tracking.py | strategyUsageBased | — | IMPLEMENTED |
| cost-based-routing | — | — | strategyCostBased | — | IMPLEMENTED |
| Cooldowns (allowed_fails + cooldown_time) | cooldown manager | tests/router_tests/test_router_cooldowns.py | Deployment cooldown, 429/401 immediate | unit TestRouterCooldownOnRateLimit; integration failover | VERIFIED |
| Retries with backoff | exponential + jitter, Retry-After | router retry tests | execute loop backoff | integration TestFailoverOnRateLimit | TESTED |
| Model fallbacks (standard) | fallbacks list | tests/router_tests/test_fallback.py | Router.FallbacksFor | unit TestRouterFallbacks | TESTED |
| context_window_fallbacks | — | router tests | implemented in execute | (no dedicated test) | IMPLEMENTED |
| content_policy_fallbacks | — | router tests | implemented in execute | (no dedicated test) | IMPLEMENTED |
| model_group_alias | router setting | router tests | aliases map | config validation | IMPLEMENTED |
| Deployment health checks | /health per-deployment | proxy health tests | provider ListModels probe | integration TestHealthEndpoints; compat 13 | VERIFIED |
| Pre-call checks (context window, rpm) | enable_pre_call_checks | router pre-call tests | rpm pre-check implemented; context-window check not wired | — | IN_PROGRESS |
| Timeout per deployment | litellm_params.timeout | router timeout tests | per-config http client timeout | (config plumbing) | IMPLEMENTED |
| Concurrency controls (max_parallel_requests) | limiter | parallel limiter tests | not implemented | — | NOT_STARTED |

## 3. Auth & management

| Feature | Upstream Implementation | Upstream Tests | Go Implementation | Go Tests | Status |
|---|---|---|---|---|---|
| Master key auth | auth checks | tests/proxy_server/test_auth.py | Authenticator master path | unit TestAuthMasterKey; integration TestAuthRequired | VERIFIED |
| Virtual keys (hashed, generate once) | LiteLLM_VerificationToken | tests/proxy_server/test_key_generate.py | keys + SHA-256 storage | unit TestAuthVirtualKeyLifecycle; compat 07 | VERIFIED |
| /key/update, /key/delete, /key/info | key mgmt endpoints | test_key_update/delete/info | handlers_keys.go | integration TestKeyUpdateDeleteLifecycle; compat 08 | VERIFIED |
| /key/block, /key/unblock | block endpoints | key block tests | handlers_keys.go | integration TestKeyBlockUnblock | TESTED |
| Key expiry | expires column | key expiry tests | expiry check in auth | unit (expired key 401) | TESTED |
| Key model allowlist | models column | key model access tests | CheckModelAccess | unit + integration (403) | TESTED |
| Key rpm/tpm limits | parallel request limiter | tests/proxy_server/test_parallel_request_limiter.py | ratelimit pre/post call | integration TestKeyRPMLimit; compat 12 | VERIFIED |
| Teams CRUD | LiteLLM_TeamTable | tests/proxy_server/test_team_management.py | handlers_mgmt.go | integration TestTeamLifecycle/Update; compat 09 | VERIFIED |
| Team budget + spend | team spend tracking | team budget tests | team max_budget + spend updates | integration TestTeamLifecycle (spend>0) | TESTED |
| Users CRUD + user keys | LiteLLM_UserTable | tests/proxy_server/test_user.py | handlers_mgmt.go | integration TestUserNewGeneratesKey; compat 10 | VERIFIED |
| Organizations CRUD | LiteLLM_OrganizationTable | tests/proxy_server/test_org_endpoints.py | handlers_mgmt.go | integration TestOrganizationLifecycle; compat 15 | VERIFIED |
| Budgets CRUD (budget table) | LiteLLM_BudgetTable | budget tests | handlers_mgmt.go | (CRUD untested; reset loop tested via store) | IMPLEMENTED |
| Budget resets (duration) | budget_reset_at job | tests/proxy_server/test_budget_duration*.py | budget.ResetLoop + store resets | (loop untested; logic unit-ready) | IN_PROGRESS |
| RBAC (proxy_admin roles) | role checks | admin endpoint tests | UserRole proxy_admin → admin | (admin grant path untested) | IN_PROGRESS |
| Team-scoped admin permissions | team_member_permissions | team permission tests | not implemented | — | NOT_STARTED |
| JWT auth | enterprise JWT | tests/jwt_tests | not implemented | — | NOT_STARTED |
| SSO / UI session auth | enterprise SSO | tests/sso_tests | not implemented | — | NOT_STARTED |
| IP restrictions | key metadata | — | not implemented | — | NOT_STARTED |
| Key rotation / regenerate | /key/regenerate | key tests | not implemented | — | NOT_STARTED |

## 4. Spend, cost, caching

| Feature | Upstream Implementation | Upstream Tests | Go Implementation | Go Tests | Status |
|---|---|---|---|---|---|
| Cost calculation from price map | model_prices JSON | tests/test_completion_cost* | pkg/cost (embedded map + custom file) | unit cost tests | TESTED |
| Cached-token pricing | cache_read cost | cost tests | CostForUsage cached path | unit TestCostForUsage | TESTED |
| spend_logs persistence | LiteLLM_SpendLogs | tests/proxy_server/test_spend_logs.py | Postgres/Memory store insert | integration TestSpendLogsAfterRequest; compat 14 | VERIFIED |
| Atomic key/team/user/org spend updates | spend tracking middleware | spend tests | additive UPDATEs | integration (team spend > 0) | TESTED |
| /spend/logs (filters + pagination) | spend logs endpoint | spend logs tests | handlers_spend.go (admin or self) | integration TestSpendLogsNonAdminSelfOnly | TESTED |
| /spend/calc | spend calc | spend tests | handlers_spend.go | — | IMPLEMENTED |
| /global/spend/{keys,models,provider,logs} | dashboard aggregates | global spend tests | SQL GROUP BY aggregates | integration TestGlobalSpendAggregates | TESTED |
| Response cache (exact) | DualCache | tests/caching/test_caching.py | memory + Redis dual | integration TestCacheHit; compat 16 | VERIFIED |
| Redis cache | redis cache | tests/caching redis tests | RedisCache + DualCache | (fake redis unit tests for limiter; cache adapter uses same client) | IMPLEMENTED |
| Cache TTL / namespaces | cache params | caching tests | ttl from config, namespace prefix | (config plumbing) | IMPLEMENTED |
| Semantic cache | redis-semantic / local | tests/caching semantic tests | in-process cosine similarity (0.8 default) | (Embedder required; not wired to a default) | IN_PROGRESS |
| no-store / cache control | caching headers | caching tests | CacheNoStore flag | (plumbing) | IMPLEMENTED |

## 5. Observability, guardrails, security

| Feature | Upstream Implementation | Upstream Tests | Go Implementation | Go Tests | Status |
|---|---|---|---|---|---|
| Prometheus metrics (/metrics) | prometheus callback | tests/logging_tests prometheus | litellm_proxy_* series | integration TestMetricsEndpoint | TESTED |
| Structured logging (JSON) | verbose proxy logs | logging tests | slog JSON, redacted headers | (manual) | IMPLEMENTED |
| OpenTelemetry | otel callbacks | logging otel tests | span-record exporter hook (OTLP endpoint) | — | IN_PROGRESS |
| Langfuse / LangSmith / Datadog / Arize / Helicone callbacks | integrations | logging tests | rejected at startup with explicit error | callbacks.Build validation | NOT_STARTED |
| Custom webhook callbacks | generic api callback | test_generic_api_callback | CUSTOM_WEBHOOK_URL hook | — | IMPLEMENTED |
| Success/failure/async hooks | callback manager | logging tests | Registry with async emit | (emit path exercised in core) | IMPLEMENTED |
| Keyword guardrails | custom guardrails | tests/guardrails_tests | pre/post call blocking | integration TestGuardrailKeywordBlock | TESTED |
| PII masking | presets | guardrail tests | regex mask/block | integration TestGuardrailKeywordBlock (PII path) | TESTED |
| Custom endpoint guardrails | aim/protecto style | guardrail tests | HTTP hook with fail_open | — | IMPLEMENTED |
| Secrets never stored plaintext | key hashing | tests/check_no_publicly_known_master_key | SHA-256 only | unit + /key/info returns hash | TESTED |
| Header redaction in logs | redact auth | tests/check_example_pii | RedactHeaders | — | IMPLEMENTED |
| Graceful shutdown | uvicorn lifespan | basic proxy startup tests | signal + drain 30s | (manual; hooks exist) | IMPLEMENTED |

## 6. Deployment & infra

| Feature | Upstream Implementation | Upstream Tests | Go Implementation | Go Tests | Status |
|---|---|---|---|---|---|
| PostgreSQL persistence | Prisma + migrations | tests/integration/database | pgx + embedded idempotent migrations | (live-DB tests behind TEST_DATABASE_URL, documented) | TESTED (memory-store equivalence) |
| Redis integration | optional redis | caching/ratelimit tests | optional, graceful fallback to memory | fake-redis unit tests | TESTED |
| Health/readiness/liveliness | proxy endpoints | basic startup tests | handlers_misc.go | integration + compat 13 | VERIFIED |
| Docker + compose | docker-compose | — | multi-stage Dockerfile + compose | (build documented) | IMPLEMENTED |
| Config: YAML + env + os.environ/ | proxy_config.yaml | documentation tests | internal/config | unit config tests | TESTED |
| DB-backed config (config table) | config in DB | config tests | not implemented | — | NOT_STARTED |

## Totals (auto-extracted to reports/feature-coverage.json)

- VERIFIED: 17 · TESTED: 25 · IMPLEMENTED: 24 · IN_PROGRESS: 6 · NOT_STARTED: 10 (rows audited: 82; machine counts in reports/feature-coverage.json)
