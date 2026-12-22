# Architecture

## Overview

litellm-go is a modular monolith: one deployable binary with strictly separated layers. The transport layer (Fiber) never contains business logic; business logic never touches HTTP; providers never leak their wire formats into the public API.

```
HTTP (Fiber)
   │  middleware: request-id, metrics, recover, auth, timeout
   ▼
internal/api            handlers parse → core.Service calls → respond (JSON or SSE)
   ▼
internal/core           the request pipeline (single funnel for all model calls)
   ├─ ratelimit         rpm/tpm fixed-window counters (memory or Redis)
   ├─ budget            key/team/user/org max_budget enforcement (429 BudgetExceeded)
   ├─ cache             response cache (memory / Redis dual / semantic, opt-in)
   ├─ guardrails        pre/post-call keyword, PII, custom endpoint hooks
   ├─ router            deployment selection, cooldowns, retries, fallbacks
   ├─ providers         normalized provider adapters
   └─ spend             cost calc → atomic spend updates → spend_logs
   ▼
internal/database       Store interface: PostgresStore (pgx) | MemoryStore
internal/redisclient    go-redis adapter (cache + rate limit)
pkg/                    types, errors, cost engine, utils (no internal deps)
```

## Request lifecycle (chat completions)

1. **Transport**: Fiber middleware assigns `x-request-id`, records Prometheus metrics, wraps context with the request timeout.
2. **Authentication** (`internal/auth`): bearer token → master key (admin) or virtual key (hash lookup with 60s in-process cache). Expiry, block list, model allowlist and admin role resolved here.
3. **Pipeline** (`internal/core`):
   - model access check → pre-call guardrails → budget check → key/team rpm + tpm reservation (estimated tokens) → cache lookup (exact + optional semantic).
   - **Routing loop** (`execute`): `Select` deployment by strategy → provider call → on failure classify (retryable / cooldown-worthy) → exponential backoff with jitter → next deployment → fallback model groups (standard, context-window, content-policy). Special error kinds (content filter, context window) route to their dedicated fallback lists.
   - Post-processing: response normalization (`model` echo, usage estimation when a provider omits usage), post-call guardrails, cache store, spend recording (cost from the price map; atomic `spend += cost` on key/team/user/org; `spend_logs` row), success/failure callbacks.
4. **Streaming**: provider adapters emit normalized `ChatCompletionChunk` events on a channel; the core relay accumulates usage, appends the OpenAI-style final usage-only chunk when `stream_options.include_usage` is set; the Fiber SSE writer frames `data: {...}\n\n` events and terminates with `data: [DONE]`. The stream context is independent of the handler lifetime (fasthttp StreamWriters run after the handler returns); client disconnects (flush errors) cancel the upstream provider stream.

## Key design decisions

- **Normalized provider interface** (`internal/providers/interfaces.go`): every provider implements `ChatCompletion/ChatCompletionStream/Completion/Embedding/ImageGeneration/AudioSpeech/AudioTranscription/Rerank/ListModels`. OpenAI-protocol providers (openai, azure, groq, mistral, ollama, together, openrouter, ...) share one parameterized adapter; Anthropic, Gemini and Cohere have native protocol translators. Arbitrary extra request parameters pass through to providers (proxy-only fields like `metadata` are stripped).
- **Store interface with two implementations**: PostgreSQL (pgx, embedded idempotent migrations, atomic spend updates via `UPDATE ... RETURNING`) and in-memory (master-key-only deployments and tests). Budget checks read spend from the same store; budget resets run in a background loop.
- **Errors as values**: `pkg/errors.LiteLLMError` carries HTTP status, OpenAI-style `type`/`code`, and is rendered as the `{"error": {...}}` envelope. Router policy (retryable / cooldown-worthy) is derived from the same types.
- **Cost engine**: prices live in a JSON map (upstream field names), never in business logic; custom pricing merges at startup. Unknown models cost 0 (upstream behavior).
- **No global mutable state**: everything hangs off `Service`/`Router` structs with explicit dependencies; concurrency safety via per-deployment mutexes + atomic counters, `sync.RWMutex` registries, and race-tested.

## Concurrency model

- Provider HTTP calls use a shared connection pool (`http.Transport` with idle conn reuse); per-call timeouts come from deployment config; streaming calls use no overall client timeout (ctx cancellation governs).
- Deployment state (`inFlight`, latency EMA, failures, cooldown) is guarded per-deployment; strategy selection is lock-free over an immutable pool snapshot.
- Rate limiters are fixed-window counters (INCR+EXPIRE on Redis; mutex-guarded windows in memory). Limiter failures never block inference (fail-open, logged).

## What is deliberately out of scope of the runtime path

Pass-through endpoints (batches, files, vector stores, MCP, realtime), UI/admin dashboard, Prisma-specific migration semantics, JWT/SSO enterprise auth, and the 100+ provider integrations beyond the ones with native adapters here. Each is tracked with status `NOT_STARTED` (or `BLOCKED` where blocked) in docs/FEATURE_MATRIX.md.
