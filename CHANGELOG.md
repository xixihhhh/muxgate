# Changelog

All notable changes to **MuxGate** are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Security & Maintenance
- Added `.github/workflows/security.yml` running `go vet ./...` and `govulncheck ./...` on push, pull requests, and weekly schedule alongside Dependabot (`gomod`, `github-actions`, `docker`).
- Verified `go vet ./...`, `go test -race ./...`, and `go.mod` cleanliness.
- Added `CHANGELOG.md` and branded `docs/404.html`.

## [0.2.0] - 2026-12-26

### Added
- **Batch `shot-manifest.json` v1.0 Matrix Engine**: bounded-concurrency (`1..16`) batch execution with hard per-batch `max_cost_usd` circuit breakers and resolved durable `/assets/...` manifest output.
- **HMAC-SHA256 Webhooks**: signed asynchronous completion notifications with retry telemetry.
- **Multi-Project Quotas**: per-project daily/monthly USD budget caps alongside global spend guardrails.
- **Content-Addressed Asset Vault**: upload reference media (`POST /v1/assets/upload` → `asset_<sha256>`) and locally mirror generated assets so pipelines never break on expiring vendor CDN links.
- **Live SSE Telemetry & 4-Tab Broadcast Console**: real-time `/v1/events` stream, provider P50/P95 latency & fallback recovery metrics, and upgraded 4-tab embedded dashboard.
- **OpenAPI 3.1 Spec & Zero-Dep SDKs**: `/openapi.yaml`, zero-dependency TypeScript & Python SDKs with test suites, and expanded **10-tool native stdio MCP server** (`muxgate mcp`).
- Live 4-tab console `demo.gif`, Homebrew/Scoop install docs, and SEO/AI discovery kit (`docs/robots.txt`, `docs/sitemap.xml`, `docs/llms.txt`).

## [0.1.1] - 2026-12-26

### Changed
- Redesigned embedded dashboard, landing page, and social preview with the 2026 Broadcast Hardware Instrument visual aesthetic.

## [0.1.0] - 2026-12-26

### Added
- Initial release of `muxgate`, a single-binary Go async multimodal media gateway for AI video, image, and audio models (Seedance, Kling, Wan, MiniMax, Veo, Fal, Replicate, OpenAI, ComfyUI, and zero-key `dry-run` / `vcr` modes).
- SHA-256 request deduplication cache preventing double-billed retries, pre-flight USD cost estimator, automatic provider fallback chains, local asset mirroring, embedded web dashboard, and native stdio MCP server.
- Cross-platform static release binaries (`linux`/`darwin`/`windows`) and `<20MB` multi-stage Docker image.

[Unreleased]: https://github.com/xixihhhh/muxgate/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/xixihhhh/muxgate/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/xixihhhh/muxgate/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/xixihhhh/muxgate/releases/tag/v0.1.0
