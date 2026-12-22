# AGENTS.md

Instructions for any autonomous agent (Claude Code, Codex, or a human in a
hurry) working in this repository.

## What this project is

litellm-go is a LiteLLM-compatible LLM proxy written in Go. It implements the
core proxy contract, not all of LiteLLM, and states the status of every feature
openly. It is an independent project, not affiliated with BerriAI.

Before changing anything, read:

1. `docs/ARCHITECTURE.md`: the layers, request lifecycle and design decisions.
2. `docs/API_COMPATIBILITY.md`: the HTTP surface and its deviations.
3. `docs/TESTING_STRATEGY.md`: how upstream tests become Go tests.
4. `docs/KNOWN_LIMITATIONS.md` and `docs/NEXT_STEPS.md`: what is missing.

## Ground rules

* **Never overstate compatibility.** A feature is `TESTED` or `VERIFIED` in
  `docs/FEATURE_MATRIX.md` only with a passing test in this repository. Gaps go
  in `docs/KNOWN_LIMITATIONS.md`.
* **Upstream is the specification, not the source.** Match LiteLLM's observable
  behaviour. Do not copy its source code or test files.
* **Never weaken an assertion to make a test pass.** Fix the behaviour, or
  document the deviation.
* **Keep the layers apart.** `internal/api` parses and responds, `internal/core`
  holds the logic and never touches HTTP, `internal/providers` never leaks a
  provider's wire format, and `pkg/` imports nothing from `internal/`.
* **Every model call goes through the `internal/core` pipeline.** That is where
  access, guardrails, budgets, rate limits, caching, routing and spend are
  applied. A shortcut around it is a security and billing bug.
* **Unsupported things fail loudly.** An unknown provider or integration is an
  explicit error, never silently ignored.
* **Secrets stay secret.** Virtual keys are stored hashed and shown once.
  Provider keys never appear in responses or logs.
* **Prices are data.** They live in `pkg/cost/model_prices.json` or the custom
  pricing file, never in code.
* **Spend updates are atomic.** Do not read then write a spend counter.
* **Both stores behave the same.** A `Store` change covers PostgreSQL and
  memory. Migrations are append-only and idempotent.
* **Output order is deterministic.** Do not return the result of ranging over a
  map. Models are listed in config order.
* **No hidden global state.** Dependencies are injected through constructors.
  Tests must be able to run two independent servers in one process.
* **Never write a version number in Go code.** Release builds set `main.version`
  from the git tag.
* **No personal information.** This repository is public. Do not commit names,
  emails, local paths, hostnames, keys or real prompts. Summarise instructions
  and questions in the logs below rather than pasting anything private.
* **Keep `REQUIREMENTS.md` and `PROGRESS.md` current.** Log every instruction
  the project owner gives in `REQUIREMENTS.md`, with its status (✅ / 🚧 / ⏳), as
  soon as it is given. Record what was done, its evidence and what is still
  open in `PROGRESS.md` whenever a piece of work is finished or its state
  changes. Both are committed with the work.
* **Record every question and answer in `ANSWERS.md`.** When the project owner
  asks a question, append it with the date, the question and the answer given
  (with the files or evidence it rests on), as soon as it is answered. Commit
  it with the next piece of work.
* **Note every how-to answer in a guide as well.** An answer that tells a user
  how to do something, or how litellm-go behaves, also goes into `README.md` or
  the matching file in `docs/`. `ANSWERS.md` is the dated record; the guide is
  what users read, so update it when a fix changes the answer.

## Conventions

* Go 1.26, standard project layout. `pkg/` is public; everything else is
  `internal/`.
* Errors: wrap with `%w`. Client-facing errors are `pkg/errors.LiteLLMError`,
  which also drives retries and cooldowns. Sentinel errors live beside their
  interface (`database.ErrNotFound`).
* Contexts: accept `context.Context` first; never store it in a struct.
* JSON and config field names match LiteLLM's exactly.
* Tests: table-driven where natural, `t.Parallel()` where safe. No test may
  require network access or a real API key; use the fake provider in
  `tests/integration/env.go`.
* Compatibility tests are JSON fixtures in `tests/fixtures/compat/`, each naming
  the upstream tests it stands for.
* One package per concern; do not grow `pkg/utils`.

## Commands

```sh
make build               # ./bin/litellm-go
make run                 # server on :4000 with the example config
make test                # go test ./...
make test-race           # go test -race ./...
make test-compatibility  # compatibility fixtures only
make lint                # go fmt, go vet, golangci-lint if installed
make bench               # benchmarks
make docker-up           # proxy, PostgreSQL and Redis
```

Running the tests rewrites `reports/compatibility-report.json`. Commit it only
when the results changed, not for a new timestamp.

## Definition of done

A change is done when:

1. `gofmt -l .` prints nothing, and `go build ./...` and `go vet ./...` are clean.
2. `go test -race ./...` passes, and new behaviour has tests. Check the exit
   code: piping the output through another command can hide a failure.
3. A test that fails only sometimes is fixed, not rerun until it passes.
4. Public HTTP changes are reflected in `docs/API_COMPATIBILITY.md`.
5. Feature status changes are reflected in `docs/FEATURE_MATRIX.md` and
   `docs/KNOWN_LIMITATIONS.md`.
6. New settings are in `configs/config.example.yaml` and `README.md`.
7. No new dependency without a strong reason; prefer the standard library.
8. `CHANGELOG.md` has an entry under *Unreleased*.

## Releasing

1. Move the *Unreleased* entries in `CHANGELOG.md` into a `## [X.Y.Z] - date`
   section and commit it to `main`.
2. Wait for CI and Docker to pass on that commit.
3. `git tag vX.Y.Z && git push origin vX.Y.Z`

`.github/workflows/release.yml` tests the tag, builds the binaries and publishes
them as a GitHub release. Never move or reuse a published tag: the Go module
proxy keeps the first version it saw.

## Where things live

| Concern | File(s) |
| --- | --- |
| Entrypoint and wiring | `cmd/litellm-go/main.go` |
| Routes, handlers, middleware | `internal/api/` |
| SSE writer | `internal/api/sse.go` |
| Request pipeline | `internal/core/service.go` |
| Routing, cooldowns, fallbacks | `internal/router/router.go` |
| Provider adapters | `internal/providers/` |
| Keys and access | `internal/auth/auth.go` |
| Budgets and spend | `internal/budget/`, `internal/spend/`, `pkg/cost/` |
| Rate limits and cache | `internal/ratelimit/`, `internal/cache/`, `internal/redisclient/` |
| Guardrails and callbacks | `internal/guardrails/`, `internal/callbacks/` |
| Persistence and migrations | `internal/database/` |
| Configuration | `internal/config/config.go`, `configs/` |
| Wire types and errors | `pkg/types/`, `pkg/errors/` |
| Tests | `tests/unit/`, `tests/integration/`, `tests/compat/` |

## Anti-patterns seen in this space

* Claiming "drop-in replacement" for behaviour nobody tested.
* Handling one provider's quirk in the core pipeline instead of its adapter.
* Retrying errors that will never succeed, such as a bad key or a bad request.
* Ignoring a config key the proxy does not understand, so the user believes it
  works.
