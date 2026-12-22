# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- CI, and prebuilt binaries for Linux, macOS and Windows (amd64 and arm64) for every version tag.
- `AGENTS.md` with the rules for people and coding agents, and the logs it requires.

## [0.1.0] - 2026-12-22

First tagged release.

### Changed

- The module path is `github.com/jymchng/litellm-go`, so `go install` works.
- The command is `litellm-go` instead of `server`.

### Fixed

- `/v1/models` lists models in config order instead of a random order.
- The Docker image builds with Go 1.26, and Docker Compose passes the OpenAI, Anthropic and Gemini keys to the proxy.
