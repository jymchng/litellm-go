# Progress

What was done, the evidence, and what is still open. Newest first. Rule: see
`AGENTS.md`. Overall status is in `docs/IMPLEMENTATION_STATUS.md` and planned
work in `docs/NEXT_STEPS.md`.

## Agent rules (R8), 2026-12-22

- Added `AGENTS.md`, `CLAUDE.md` and the logs it requires.
- Open: a copy installed with `go install` reports its version as `dev`, because only release and Docker builds set it.

## CI and binary releases (R7), 2026-12-22

- `ci.yml` checks formatting, vet, race tests and the build. `release.yml` publishes six binaries and checksums for a version tag.
- Evidence: the v0.1.0 binaries were built by a manual run of `release.yml`; the Linux one reports `v0.1.0`.
- Open: no release has been started by pushing a tag here yet.

## Model order and v0.1.0 (R6), 2026-12-22

- The router keeps group names in config order. Covered by `TestRouterModelGroupsKeepConfigOrder`; the `models_list` fixture passed 50 of 50 runs.
