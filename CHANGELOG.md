# Changelog

All notable changes to **MuxGate** are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.7.3] - 2027-01-02

- **Full MCP 2026 Tool Annotations (10/10 tools)**: Added `annotations` (`title`, `readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) to every tool in `internal/mcp/mcp.go` (without `omitempty` on boolean hints so all 4 hints serialize explicitly) and enforced raw-JSON boolean-hint assertions in `internal/mcp/mcp_test.go`.
- **Official Plugin Directory Manifest & Brand Icon**: Added `.claude-plugin/plugin.json` and a bespoke 512×512 PNG brand icon (`.claude-plugin/icon.png`), passing `claude plugin validate --strict .` with 0 `ICON_MISSING`.

## [0.7.2] - 2027-01-02

- Add Lightricks **LTX-2.5** models to `internal/catalog/pricing.yaml` and `configs/providers.yaml` (catalog version `2027-01-02`, total **47 built-in models**): `ltx-2.5-fast` (`provider: fal`, `fal-ai/ltx-2.5/text-to-video/fast`, max 20s, 1440p, native audio, `$0.04/s` overridable reference rate), `ltx-2.5-pro` (`provider: fal`, `fal-ai/ltx-2.5/text-to-video/pro`, max 10s, 1080p DFR, native audio, `$0.06/s` overridable reference rate), and local `$0.00` `comfyui/ltx-2.5` (`max 20s`, native audio).
- Add commercial **`license_tier`** (`commercial-api` / `open-weights-apache2` / `open-weights-community` / `local-demo`) to `catalog.ModelSpec` and all **47** catalog models, exposed across `EstimateItem`, `EstimateResponse`, `GET /v1/models` (with `?license_tier=` filter), CLI `muxgate catalog` / `muxgate estimate`, all 10 native MCP tools (`list_media_models` / `estimate_media_cost`), OpenAPI 3.1, TypeScript SDK types, embedded dashboard, and `docs/budget-sandbox.html` (with live license badges, `1440p`, and LTX-2.5 presets).

## [0.7.1] - 2026-12-31

- Add Alibaba **HappyWan** (Wan 4.0) 45s / 70-reference flagship models to `internal/catalog/pricing.yaml` and `configs/providers.yaml` (total 44 built-in models, `as_of: 2026-12-31`): `happywan` (`$0.06/s` overridable reference rate, 10s default / 45s max, native audio, aliases `alibaba/happywan`, `alibaba/happy-wan/text-to-video`, `wan-4.0`, `wan4.0`) and `happywan-prime` (`$0.095/s` fast 45s tier, aliases `alibaba/happywan-prime`, `happywan-prime-us`).
- Sync `docs/budget-sandbox.html`, `docs/index.html` (with 45s long-take slider support), embedded dashboard selectors, OpenAPI 3.1, MCP tool hints, SDKs, plugin manifests, and Go catalog/HTTP/MCP/sandbox tests to `0.7.1`.

## [0.7.0] - 2026-12-31

- Refresh the built-in multimodal pricing catalog (`internal/catalog/pricing.yaml`, `as_of: 2026-12-31`): fix `wan-3.0` upstream model ID to DashScope's official `wan3.0-video` (`max_duration_sec: 30`), add `wan-3.0-prime` (`wan3.0-video-prime`), and add 2026-12-31 frontline video & image models (`seedance-2.6`, `seedance-2.6-flash`, `muse-video-2` at `$0.08/s`, `magi-2.5`, `magi-2`, `kling-4.5`, `minimax-h3`, `vidu-q3`, `luma-ray-3`, `ltx-2`, local free `comfyui/ltx-2`, `gpt-image-2`, `seedream-5.5`, `nano-banana-3`, `fal-flux-2-pro`).
- Add model lifecycle metadata (`status`: `active` / `legacy` / `deprecated`, `replacement`, `deprecation_note`, `as_of`, and estimate `warning`) across `catalog`, `GET /v1/models`, `POST /v1/media/estimate`, native MCP tools (`estimate_media_cost`, `list_media_models`), embedded dashboard, OpenAPI 3.1, and CLI (`muxgate catalog`, `muxgate estimate`).
- Mark `sora-2` / `sora-2-pro` as `deprecated` (OpenAI shut down Sora API on `2026-09-24`) with migration guidance to `seedance-2.6` / `muse-video-2` / `magi-2` while preserving backward compatibility for historical ledgers and legacy aliases (`seedance-2.0`, `kling-2.6`, `luma-ray-2`, `minimax-hailuo-2`, `gpt-image-1`, etc. marked `legacy`).
- Upgrade `docs/budget-sandbox.html` and bilingual `docs/index.html` with interactive 2026-12-31 model cost comparisons, local `$0.00` ComfyUI LTX-2 comparison, and live `sora-2` deprecation warning alerts; ensure all `docs/*.html` pages carry self-referencing canonical links.

## [0.6.0] - 2026-12-27

- Add Luma Dream Machine and Runway Gen-4 family jobs, digest-checked dry runs, offline HTTP fixtures and VCR replays. The legacy Sora adapter requires a compatible endpoint because the first-party service retired.
- Rotate gateway and project credentials. Keep an upstream key bound to its asynchronous task throughout polling and cancellation.
- Pause new submissions across restarts with an authenticated switch. Preserve accepted work, downloads and accounting.
- Export project, model and UTC day costs from the WAL in CSV or JSON. Check a local ledger snapshot with a read-only Action.
- Protect Prometheus scrapes and add cost attribution, terminal job labels, per-modality cache counters, provider latency quantiles and webhook failure counts. Use `muxgate_jobs_created_total` for all jobs including queued work.

## [0.5.0] - 2026-12-27

- Sign in to the console with an in-memory gateway or project key. Unauthorized requests stop refreshing and close the event stream. API keys in query strings are no longer accepted.
- Probe routes with `GET /v1/capabilities` and method-specific `OPTIONS`. Create, inspect and download videos through `/v1/videos`, sharing project budgets, idempotency and storage with media jobs. Read image mode and job headers with both URL and base64 responses.
- Report queue depth and outstanding reservations. Refuse a second writer before WAL recovery. Run HTTP and stdio processes with separate data directories.
- Build non-root amd64 and arm64 images for GHCR. Back up existing volumes and check ownership before upgrading.


## [0.4.0] - 2026-12-27

### Fixed

- Reject uploads above 32 MiB with HTTP 413 and remove multipart temporary files. Exact-limit uploads retain their complete content.
- Serialize concurrent creation by project and idempotency key. Conflicting requests return 409. Separate dry-run, live and VCR caches and respect cache-only mode even when caching is disabled.
- Reserve request, batch, project and global budgets before each candidate. Persist accepted task IDs and estimated spend in a single WAL entry. Poll and mirror failures cannot trigger a second purchase.
- Recover a torn final log write before appending. Use incremental batch progress, running spend totals and immutable SSE and async HTTP snapshots.
- Distinguish first frames from reference images, resolve local reference IDs for Seedance, replay all VCR outputs and preserve manifest source, extensions and warnings.

### Operating notes

- One gateway writer per data directory. Interrupted orders require provider reconciliation. Cache keys changed, including cassette filenames.
- Build the local Docker Compose image from source. Release archives include cross-platform checksums.

## [0.3.0] - 2026-12-26

### Added
- **Drop-In OpenAI-Compatible Media Proxy (`POST /v1/images/generations`)**:
  - 1-line `baseURL` drop-in support for the official OpenAI SDK (TypeScript & Python), LangChain, and Vercel AI SDK.
  - Full payload support and strict validation for `model` (including aliases `dall-e-3`, `dall-e-2`, `gpt-image-1.5`), `prompt`, `size` (`1024x1024`, `1792x1024`, `1024x1792`, `1536x1024`, `512x512`, `256x256`, `auto`, `720p`/`1080p`/`2k`/`4k` mapped to dimensions & aspect ratio), `n` (`1..10`), `response_format` (`url` | `b64_json`), `quality`, `style`, and `user` (fallback project tenant alongside `Authorization: Bearer <project_key>`, `X-MuxGate-Project`, `?project=`, and `project_id`).
  - Spec-compliant OpenAI JSON responses (`created`, `data[].url` / `data[].b64_json`, `data[].revised_prompt`) with telemetry headers `X-MuxGate-Cache: HIT|MISS`, `X-MuxGate-Job-Id`, `X-MuxGate-Cost-USD`, `X-MuxGate-Saved-USD`, `X-MuxGate-Project`, `X-MuxGate-Model`, `X-MuxGate-Provider`, and `X-MuxGate-Asset-Id`.
  - Cross-format SHA-256 caching (`url` and `b64_json` share the exact same vaulted PNG bytes) and canonical alias cache keys across `Engine` and `Batch`.
  - Native multi-image (`n > 1`) generation across `dry-run`, `mock-image`, and `live` OpenAI/Fal/Wan providers with per-index deterministic PNGs persisted in the Auto-Mirror Vault.
  - OpenAI-formatted error JSON (`{ "error": { "message", "type", "param", "code" } }`) across validation (`400`), auth (`401`/`403`), hard USD budget breaches (`402`/`429`), cache-only misses (`404`), upstream failures (`502`), and timeouts (`504`).
  - Prometheus `muxgate_openai_image_requests_total{outcome="hit|miss|error"}` counters exposed on `/metrics`.
  - Full OpenAPI 3.1 request/response/header/error schemas for `POST /v1/images/generations` in `docs/openapi.yaml` and embedded `/openapi.yaml`.
- **Dry-Run Project Budget Enforcement**: `budget.Guard.CheckForProject` enforces `per_job_limit_usd`, `daily_limit_usd`, `monthly_limit_usd`, and `max_cost_usd` in `dry-run` mode without charging live spend.
- **Security & Maintenance**:
  - Added `.github/workflows/security.yml` running `go vet ./...` and `govulncheck ./...` on push, pull requests, and weekly schedule alongside Dependabot (`gomod`, `github-actions`, `docker`).
  - Added `CHANGELOG.md` and branded `docs/404.html`.

### Fixed
- **Concurrent Asset Vault Writes**: Replaced fixed `<id>.tmp` temp paths in `Vault.StoreBytes` and `Vault.StoreUpload` with unique `os.CreateTemp` atomic renames so concurrent identical asset writes never collide under `-race`.
- **CORS Header Exposure**: Added `Access-Control-Expose-Headers` for `X-MuxGate-*` telemetry headers so browser clients can inspect cache hit/miss and cost headers.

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

[Unreleased]: https://github.com/xixihhhh/muxgate/compare/v0.7.1...HEAD
[0.7.1]: https://github.com/xixihhhh/muxgate/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/xixihhhh/muxgate/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/xixihhhh/muxgate/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/xixihhhh/muxgate/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/xixihhhh/muxgate/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/xixihhhh/muxgate/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/xixihhhh/muxgate/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/xixihhhh/muxgate/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/xixihhhh/muxgate/releases/tag/v0.1.0
