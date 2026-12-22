# API Compatibility

This document records, per endpoint group, the externally observable contract this implementation follows, and every known deviation from upstream LiteLLM.

## Conventions kept identical to upstream

- OpenAI-compatible request/response bodies (`chat.completion`, `chat.completion.chunk`, `list`, `embedding`, `text_completion` objects).
- Error envelope: `{"error": {"message", "type", "param", "code"}}` on every failure, for model and management endpoints alike.
- Both `/v1/...` and bare paths are served (`/v1/chat/completions` and `/chat/completions`).
- Streaming: `Content-Type: text/event-stream`, `data: {json}\n\n` frames, `data: [DONE]\n\n` terminator; `stream_options.include_usage` produces a final chunk with `"choices": []` and populated `usage`.
- Virtual keys are returned once as `sk-...` plaintext at `/key/generate` (and `/user/new` when a key is generated); only the SHA-256 hash is stored. `/key/info` returns `{"key": <hash>, "info": {...}}`.
- Management response fields follow the upstream names (`key`, `spend`, `max_budget`, `team_id`, `user_id`, `updated_key`, `deleted_keys`, `organization_id`, `results` + `metadata` for `/spend/logs`).
- Budget exhaustion → HTTP 429 with an `ExceededBudget:` message; rpm/tpm exhaustion → HTTP 429 `RateLimitError`; invalid/expired/blocked keys → HTTP 401; model not in key allowlist → HTTP 403; unknown model group → HTTP 404 with `ModelGroupNotFoundError`.
- `/health/liveliness` returns plain text `I'm alive!`; `/health` returns per-deployment `healthy_count/unhealthy_count/healthy_endpoints/unhealthy_endpoints`.
- `os.environ/VAR` expansion in config values; `model_list[].litellm_params` fields (`model`, `api_key`, `api_base`, `api_version`, `rpm`, `tpm`, `timeout`, `num_retries`, `weight`).

## Known deviations

| Area | Upstream | This implementation | Reason |
|---|---|---|---|
| DB table names | Prisma PascalCase (`LiteLLM_VerificationToken`, ...) | snake_case (`verification_tokens`, ...) | pgx-native schema; documented mapping, same columns/fields |
| `/spend/logs` response shape | evolved upstream (list → `{results, metadata}`) | `{results, metadata}` (modern shape) | single stable shape; pagination via `page`/`size` |
| Error `type` strings | openai-python exception class names on some paths | canonical OpenAI types (`invalid_request_error`, `rate_limit_error`, `timeout_error`, `service_unavailable_error`, `budget_exceeded`, `unsupported_params_error`, `context_window_error`, `content_policy_error`) | provider messages are preserved verbatim inside `message` |
| `/user/new` | generates a key by default | same (key returned unless `generate_key: false`) | parity |
| Timeout error status | 408 or 504 depending on upstream version | 504 | documented choice |
| Unknown-model cost | 0.0 with debug log | identical | parity |
| `num_retries` default | 2 (proxy) | 2 | parity |
| Cooldown defaults | cooldown_time 5s, allowed_fails 3 | identical | parity |
| Extra params | arbitrary kwargs passthrough | identical (proxy-only fields `metadata` and friends are stripped) | parity |
| Management auth | master key or admin-team permissions | master key or key of a `proxy_admin` user | team-scoped admin roles NOT_STARTED |

## Endpoint coverage status

Implemented and tested (see FEATURE_MATRIX §1–3): chat completions (+streaming), completions, embeddings, models, model/info, images/generations, audio (speech/transcriptions/translations), rerank, key management (6 endpoints), team management (5), user management (4), organization management (4), budget management (4), spend endpoints (6), health/ops (5).

Implemented, not fixture-covered: `/spend/calc`, `/global/spend/logs`, `/team/list`, `/v1/models/{id}` (404 path), images/audio passthroughs, `/rerank` (Cohere deployments).

Explicitly NOT_STARTED (upstream serves them; this proxy returns 404 or a documented 400): batches, files, vector stores, MCP endpoints, realtime/websocket, Responses API, anthropic passthrough endpoints (`/anthropic/...`), pass-through provider routes (`/passthrough/...`), `/config/*`, JWT/SSO login, UI session routes, `/key/regenerate`, a2a/agent endpoints. The complete upstream route inventory (989 routes) is in `reports/upstream-endpoints.json`.

## Compatibility testing

`tests/compat/harness.go` replays `tests/fixtures/compat/*.json`. Each fixture names the upstream test files whose assertions it preserves. Differential mode (`LITELLM_UPSTREAM_URL`) replays the same steps against a real LiteLLM proxy and records both status codes in `reports/compatibility-report.json`.
