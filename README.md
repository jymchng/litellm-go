<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="assets/logo-light.svg">
  <img alt="litellm-go logo" src="assets/logo-light.svg" width="460">
</picture>

# litellm-go

**A LiteLLM-compatible LLM proxy written in Go**

Built on Fiber v2, targeting drop-in compatibility with the [LiteLLM proxy](https://github.com/BerriAI/litellm) for the implemented contract.<br>
An independent project, not affiliated with or endorsed by BerriAI.

[![CI](https://github.com/jymchng/litellm-go/actions/workflows/ci.yml/badge.svg)](https://github.com/jymchng/litellm-go/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/jymchng/litellm-go?style=flat-square)](https://github.com/jymchng/litellm-go/releases)
[![Docker](https://github.com/jymchng/litellm-go/actions/workflows/docker.yml/badge.svg)](https://github.com/jymchng/litellm-go/actions/workflows/docker.yml)
[![License](https://img.shields.io/github/license/jymchng/litellm-go?style=flat-square&color=007FA3)](LICENSE)
[![Go version](https://img.shields.io/github/go-mod/go-version/jymchng/litellm-go?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Top language](https://img.shields.io/github/languages/top/jymchng/litellm-go?style=flat-square&color=007FA3)](https://github.com/jymchng/litellm-go)
[![Last commit](https://img.shields.io/github/last-commit/jymchng/litellm-go?style=flat-square)](https://github.com/jymchng/litellm-go/commits/main)
[![Repo size](https://img.shields.io/github/repo-size/jymchng/litellm-go?style=flat-square)](https://github.com/jymchng/litellm-go)
[![Stars](https://img.shields.io/github/stars/jymchng/litellm-go?style=flat-square&logo=github)](https://github.com/jymchng/litellm-go/stargazers)
[![Forks](https://img.shields.io/github/forks/jymchng/litellm-go?style=flat-square&logo=github)](https://github.com/jymchng/litellm-go/forks)
[![Issues](https://img.shields.io/github/issues/jymchng/litellm-go?style=flat-square)](https://github.com/jymchng/litellm-go/issues)
[![Pull requests](https://img.shields.io/github/issues-pr/jymchng/litellm-go?style=flat-square)](https://github.com/jymchng/litellm-go/pulls)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-2EA44F?style=flat-square)](https://github.com/jymchng/litellm-go/pulls)

[![API: OpenAI compatible](https://img.shields.io/badge/API-OpenAI_compatible-0F1F2E?style=flat-square)](#implemented-endpoints)
[![config: LiteLLM YAML](https://img.shields.io/badge/config-LiteLLM_YAML-0F1F2E?style=flat-square)](#configuration)
[![streaming: SSE](https://img.shields.io/badge/streaming-SSE-007FA3?style=flat-square)](#quickstart)
[![compat fixtures: 18](https://img.shields.io/badge/compat_fixtures-18-007FA3?style=flat-square)](tests/fixtures/compat)
[![routing strategies: 8](https://img.shields.io/badge/routing_strategies-8-007FA3?style=flat-square)](#configuration)

[![providers: OpenAI](https://img.shields.io/badge/providers-OpenAI-412991?style=flat-square)](internal/providers)
[![providers: Azure](https://img.shields.io/badge/providers-Azure-0078D4?style=flat-square)](internal/providers)
[![providers: Anthropic](https://img.shields.io/badge/providers-Anthropic-D97757?style=flat-square&logo=anthropic&logoColor=white)](internal/providers)
[![providers: Gemini](https://img.shields.io/badge/providers-Gemini-4285F4?style=flat-square&logo=googlegemini&logoColor=white)](internal/providers)
[![providers: Cohere](https://img.shields.io/badge/providers-Cohere-39594D?style=flat-square)](internal/providers)
[![providers: Mistral](https://img.shields.io/badge/providers-Mistral-FA520F?style=flat-square&logo=mistralai&logoColor=white)](internal/providers)
[![providers: Groq](https://img.shields.io/badge/providers-Groq-F55036?style=flat-square)](internal/providers)
[![providers: Ollama](https://img.shields.io/badge/providers-Ollama-333333?style=flat-square&logo=ollama&logoColor=white)](internal/providers)

[![HTTP: Fiber v2](https://img.shields.io/badge/HTTP-Fiber_v2-00ADD8?style=flat-square&logo=go&logoColor=white)](https://gofiber.io)
[![store: PostgreSQL](https://img.shields.io/badge/store-PostgreSQL-4169E1?style=flat-square&logo=postgresql&logoColor=white)](internal/database)
[![cache: Redis](https://img.shields.io/badge/cache-Redis-D82C20?style=flat-square&logo=redis&logoColor=white)](internal/cache)
[![metrics: Prometheus](https://img.shields.io/badge/metrics-Prometheus-E6522C?style=flat-square&logo=prometheus&logoColor=white)](internal/observability)
[![manifests: Kubernetes](https://img.shields.io/badge/manifests-Kubernetes-326CE5?style=flat-square&logo=kubernetes&logoColor=white)](deployments/k8s.yaml)

[Quickstart](#quickstart) · [Configuration](#configuration) · [Endpoints](#implemented-endpoints) · [Testing](#testing) · [Architecture](docs/ARCHITECTURE.md) · [Known limitations](docs/KNOWN_LIMITATIONS.md)

</div>

> **Honesty statement.** Upstream LiteLLM is a very large project (audit snapshot: **989 unique proxy routes, 164 provider integration directories, 4,949 test files / 63,283 test functions**). This repository implements the **core proxy contract** (OpenAI-compatible model APIs, streaming, routing, virtual keys, teams, users, organizations, budgets, spend tracking, caching, rate limiting, guardrails, health/metrics) and documents everything else with explicit per-feature statuses in [`docs/FEATURE_MATRIX.md`](docs/FEATURE_MATRIX.md). No feature is claimed as complete without a corresponding passing test.

## Install

Each version tag publishes binaries for Linux, macOS and Windows (amd64 and arm64) on the
[releases page](https://github.com/jymchng/litellm-go/releases), with SHA-256 checksums. Or install with Go:

Requires Go 1.26+. This installs `litellm-go` into `$(go env GOPATH)/bin`:

```bash
go install github.com/jymchng/litellm-go/cmd/litellm-go@latest
```

Run it with your own config file: `litellm-go --config config.yaml` (see [Configuration](#configuration)).

## Quickstart

```bash
# build & run (no DB/Redis needed — master-key mode with in-memory store)
make build
LITELLM_MASTER_KEY=sk-master-123 PORT=4000 ./bin/litellm-go --config configs/config.example.yaml

# chat completion
curl http://localhost:4000/v1/chat/completions \
  -H "Authorization: Bearer sk-master-123" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}'

# streaming
curl -N http://localhost:4000/v1/chat/completions \
  -H "Authorization: Bearer sk-master-123" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}],"stream":true,"stream_options":{"include_usage":true}}'
```

With PostgreSQL + Redis:

```bash
make docker-up      # starts postgres, redis and the proxy
make migrate        # (migrations also auto-apply on boot)
```

## Configuration

LiteLLM-compatible YAML (`configs/config.example.yaml`), with `os.environ/VAR` expansion and env overrides:

```yaml
model_list:
  - model_name: gpt-4o
    litellm_params:
      model: openai/gpt-4o
      api_key: os.environ/OPENAI_API_KEY
      rpm: 60
  - model_name: claude-3-5-sonnet
    litellm_params:
      model: anthropic/claude-3-5-sonnet-latest
      api_key: os.environ/ANTHROPIC_API_KEY
  - model_name: gpt-4o            # second deployment of the same group
    litellm_params:
      model: azure/gpt-4o
      api_key: os.environ/AZURE_API_KEY
      api_base: https://my-resource.openai.azure.com
      api_version: "2024-10-21"

router_settings:
  routing_strategy: least-busy    # simple-shuffle | least-busy | usage-based-routing |
                                  # latency-based-routing | cost-based-routing | weighted |
                                  # random | round-robin
  num_retries: 2
  cooldown_time: 5
  allowed_fails: 3
  fallbacks:
    - gpt-4o: ["claude-3-5-sonnet"]

general_settings:
  master_key: os.environ/LITELLM_MASTER_KEY
  database_url: os.environ/DATABASE_URL
  redis_url: os.environ/REDIS_URL

litellm_settings:
  cache: true
  cache_params: { type: local, ttl: 60 }
  drop_params: false
  request_timeout: 600
  success_callback: ["prometheus", "logging"]
  custom_model_pricing: ./configs/custom_prices.json   # optional price overrides

guardrails:
  - guardrail_name: block-secrets
    mode: ["pre_call", "post_call"]
    type: keyword
    deny_keywords: ["super-secret-token"]
  - guardrail_name: pii-mask
    mode: ["pre_call"]
    type: pii
    pii_action: MASK
    pii_entities: ["EMAIL_ADDRESS", "PHONE_NUMBER", "SSN", "CREDIT_CARD"]
```

Environment variables: `CONFIG_FILE_PATH`, `LITELLM_MASTER_KEY`, `DATABASE_URL`, `REDIS_URL`, `PORT`, `LOG_LEVEL`, `LOG_FORMAT`, `CUSTOM_WEBHOOK_URL`, `OTEL_EXPORTER_OTLP_ENDPOINT`.

## Implemented endpoints

Model APIs (both `/v1/...` and bare aliases):
- `POST /chat/completions` (streaming SSE + `stream_options.include_usage`)
- `POST /completions` (text completions; OpenAI-style native, chat-conversion for other providers)
- `POST /embeddings`
- `POST /images/generations`, `POST /images/edits` (edits → documented 400 unsupported)
- `POST /audio/speech`, `POST /audio/transcriptions`, `POST /audio/translations`
- `POST /rerank` (Cohere-compatible)
- `GET /models`, `GET /models/{model}`, `GET /model/info`

Management (admin): `POST /key/generate|update|delete|block|unblock`, `GET /key/info`, team CRUD (`/team/new|update|delete|info|list`), user CRUD (`/user/new|update|delete|info`), org CRUD (`/organization/new|update|delete|info`), budgets (`/budget/new|update|delete|info`), spend (`/spend/logs`, `/spend/calc`, `/global/spend/logs|keys|models|provider`).

Ops: `GET /health` (per-deployment checks), `/health/readiness`, `/health/liveliness`, `/metrics` (Prometheus), `GET /`.

See [`docs/API_COMPATIBILITY.md`](docs/API_COMPATIBILITY.md) for request/response shapes and deviations.

## Testing

```bash
make test                # unit + integration + compat harness
make test-race           # with -race
make test-compatibility  # fixture harness only (writes reports/compatibility-report.json)
make bench               # benchmarks (router, auth, cache, cost, SSE)
```

The compatibility harness replays `tests/fixtures/compat/*.json` — every fixture maps to its upstream LiteLLM test files and preserves the upstream assertions. Optional differential mode against a real LiteLLM proxy: `LITELLM_UPSTREAM_URL=... LITELLM_UPSTREAM_KEY=... make test-compatibility`.

## Layout

```
cmd/litellm-go/        entrypoint (wiring, graceful shutdown)
internal/
  api/                 Fiber transport: routes, handlers, SSE writer, middleware
  core/                request pipeline (rate limits, budgets, guardrails, cache, routing, spend)
  providers/           provider adapters (openai/azure/groq/mistral/ollama style, anthropic, gemini, cohere)
  router/              strategies, cooldowns, fallbacks, health
  auth/                master/virtual keys, model access, admin resolution
  database/            Store interface: Postgres (pgx) + memory; embedded migrations
  cache/ ratelimit/    memory / Redis / dual implementations
  spend/ budget/       cost recording + budget enforcement/reset
  guardrails/ callbacks/ observability/
pkg/                   types (OpenAI wire schema), errors, cost engine, utils
tests/                 unit | integration | compat | fixtures
configs/ docs/ reports/ scripts/ deployments/
```

## Security notes

- Virtual keys are stored **hashed** (SHA-256); plaintext keys are returned exactly once at creation.
- `api_key` values are never returned by `/model/info` or key endpoints.
- Authorization headers are redacted in logs.
- No secrets or provider credentials are hardcoded; everything comes from config/env.

## Contributing

Rules for people and coding agents are in [AGENTS.md](AGENTS.md). Changes are listed in
[CHANGELOG.md](CHANGELOG.md).

## Attribution & license

Behavior and configuration schema follow [BerriAI/litellm](https://github.com/BerriAI/litellm) (MIT licensed). This repository is an independent Go implementation — upstream source code and tests were **not copied**; the upstream test suite was used as a behavioral specification (see `docs/TESTING_STRATEGY.md`). MIT license applies to this code (see `LICENSE`).
