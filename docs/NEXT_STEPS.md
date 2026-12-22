# Next Steps

Ordered by value; each item lists the upstream reference to port behavior from and the test that should be written with it.

1. **Postgres-backed integration suite** — run the existing Store-contract tests against a real Postgres when `TEST_DATABASE_URL` is set (upstream ref: tests/integration/database). Add CI service container.
2. **Differential compat run** — execute the harness in differential mode against a live LiteLLM proxy; reconcile any status/field mismatches (docs/TESTING_STRATEGY.md §Execution).
3. **Streaming tool-call accumulation** — server-side aggregation of Anthropic/Gemini tool_use deltas into a final tool_calls block (upstream ref: litellm streaming handler; tests: tests/local_testing/test_tool_call.py streaming cases).
4. **Context-window pre-call checks** — wire cost.MaxContext into `enable_pre_call_checks` to reject prompts exceeding max_input_tokens and route context_window_fallbacks (upstream ref: router pre-call checks).
5. **Key rotation** — `POST /key/regenerate` preserving metadata (upstream ref: management_endpoints/key_management_endpoints.py).
6. **Team-scoped permissions** — enforce team_member_permissions on /team/* and /key/* for team admins (upstream ref: auth checks in proxy_server).
7. **JWT auth** — enterprise JWT validation with audience/issuer config (upstream ref: proxy/auth/jwt_auth.py; tests/jwt_tests).
8. **Redis semantic cache** — vector-set-backed distributed semantic cache (upstream ref: caching/semantic_cache.py).
9. **OpenTelemetry SDK integration** — real spans with trace propagation on provider calls (upstream ref: litellm/integrations/opentelemetry.py).
10. **Port more provider adapters** — bedrock (sigv4), vertex_ai (OAuth), azure_ai; each behind the same Provider interface with fixture-based transform tests.
11. **Callbacks: Langfuse + Datadog** — highest-demand integrations; implement behind the existing Hook interface and move them out of the unsupported list (upstream ref: litellm/integrations/{langfuse,datadog}).
12. **Responses API + Batches** — newer OpenAI surface areas; large scope, start with request/response schema fixtures from upstream tests.
13. **Sliding-window rate limiter** — optional per-key sliding window (upstream enterprise parity).
14. **Audit log read endpoint** — `GET /audit/logs` for the existing audit table.
15. **Benchmark hardening** — CacheKeyBuild (18µs) could drop ~10x with a hand-rolled canonicalizer; do after correctness work.

## Resume checklist

When resuming work: read docs/IMPLEMENTATION_STATUS.md, run `make test && make test-race`, pick the first unchecked item above, implement with its upstream reference, add the test, update FEATURE_MATRIX.md status, regenerate reports (`make reports`).
