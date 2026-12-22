# Known Limitations

This is an honest list of behavior gaps versus upstream LiteLLM. Nothing on this page is implemented-but-undocumented; anything not listed here as a limitation is covered in docs/FEATURE_MATRIX.md with its status.

## API surface

- Upstream serves ~989 unique routes. This implementation covers the core model APIs and the management/auth/spend surface (~60 routes). Everything else (batches, files, vector stores, MCP, realtime, Responses API, pass-throughs, `/config/*`, UI session, a2a) returns 404 with the standard error envelope. Full inventory: reports/upstream-endpoints.json.
- `/images/edits` returns a documented 400 UnsupportedError rather than forwarding.
- Team-scoped admin permissions (`team_member_permissions`) are accepted on team creation but not yet enforced on management endpoints.

## Providers

- Native adapters exist for the OpenAI-protocol family, Anthropic, Gemini and Cohere. Other upstream providers (bedrock, vertex_ai, sagemaker, databricks, huggingface, azure_ai with Entra tokens, and the ~150 others in litellm/llms) are rejected at startup with an explicit `UnsupportedProviderError` naming the provider — configuring them silently is impossible.
- Anthropic streaming tool-call deltas are forwarded but not re-accumulated server-side (client-side accumulation works; server-side aggregation is a NEXT_STEPS item).
- Gemini `systemInstruction` is joined as a single string; multimodal (image parts) content is not translated for Anthropic/Gemini (OpenAI-family providers pass image_url parts through natively).
- Embedding token counts for Gemini/Cohere are estimates when the provider does not return usage.

## Runtime

- Token estimation (fallback when a provider omits usage) is a ~4 chars/token heuristic, not a tokenizer. Provider-reported usage always takes precedence, so costs are exact whenever the provider reports usage.
- tpm limits reserve estimated tokens pre-call and reconcile post-call; a single request may briefly overshoot a tpm limit by the estimate error (same ordering-of-magnitude behavior as upstream's redis limiter).
- The semantic cache is in-process (cosine similarity over stored vectors). Upstream's distributed Redis vector-set semantic cache is not implemented; `redis-semantic` cache type enables the local index and logs a notice.
- Budget resets use fixed duration mappings (1h/1d/7d/30d/1mo → SQL intervals); arbitrary upstream duration strings fall back to 30 days for SQL resets (the memory store parses the same set).
- OpenTelemetry is a span-record OTLP/HTTP hook, not full SDK context propagation (traceparent headers are not yet parsed/injected upstream).
- Rate limiters are fixed-window (INCR+EXPIRE). Upstream offers sliding-window variants in enterprise mode.

## Data

- PostgreSQL migrations are new (snake_case schema), not a port of Prisma's migration history; upgrading an existing upstream LiteLLM database is not supported — this proxy expects a fresh database.
- Audit logs record management mutations (create/update/delete for keys/teams/users/orgs/budgets) but there is no audit-log read endpoint yet.

## Ops

- No admin UI/dashboard.
- No connection to LiteLLM's DB-backed config (config lives in YAML + env); `POST /config/*` is not implemented.
- `load_test` harness, virtual-key migration tooling and the proxy CLI (`litellm --config`) are not part of this repo; the server binary is the equivalent of `litellm --config config.yaml`.
