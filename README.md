<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/budget-sandbox.html"><strong>Try the 15-second budget sandbox · Send 6 requests without installing anything</strong></a><br>
  Change the prompt under the same key to trigger a conflict, or replay it unchanged to reuse the job. Offline simulation. Providers determine actual billing.
</p>

<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/">
    <img src="./docs/assets/social-preview.png" alt="MuxGate — Open-Source Async Multimodal Media Gateway" width="100%" />
  </a>
</p>

<p align="center">
  <strong>The open-source LiteLLM + Content-Addressed Cache + Batch <code>shot-manifest.json</code> Engine + Auto-Mirror Vault + HMAC Webhooks + VCR Proxy for AI Video, Image &amp; Audio Models.</strong>
</p>

<p align="center">
  <a href="https://github.com/xixihhhh/muxgate/releases/latest"><img src="https://img.shields.io/github/v/release/xixihhhh/muxgate?style=flat-square&color=F97316" alt="Release" /></a>
  <a href="https://github.com/xixihhhh/muxgate/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/xixihhhh/muxgate/ci.yml?branch=main&style=flat-square&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.24%2B-18181B?style=flat-square&logo=go&logoColor=white" alt="Go 1.24+" />
  <img src="https://img.shields.io/badge/Docker-%3C20MB%20scratch-18181B?style=flat-square&logo=docker&logoColor=white" alt="Docker scratch" />
  <img src="https://img.shields.io/badge/MCP-10%20Guarded%20Tools-18181B?style=flat-square" alt="Built-in MCP" />
  <img src="https://img.shields.io/badge/OpenAPI-3.1-18181B?style=flat-square" alt="OpenAPI 3.1" />
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-MIT-10B981?style=flat-square" alt="MIT License" /></a>
</p>

<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/"><strong>Website &amp; Cost Calculator</strong></a>
  &nbsp;·&nbsp;
  <a href="./README.zh-CN.md"><strong>简体中文</strong></a>
  &nbsp;·&nbsp;
  <a href="./docs/openapi.yaml"><strong>OpenAPI 3.1</strong></a>
  &nbsp;·&nbsp;
  <a href="#10-second-quick-start">Quick Start</a>
  &nbsp;·&nbsp;
  <a href="#drop-in-openai-compatible-media-proxy">OpenAI Drop-In</a>
  &nbsp;·&nbsp;
  <a href="#built-in-native-mcp-server">MCP (10 Tools)</a>
  &nbsp;·&nbsp;
  <a href="#zero-dep-typescript--python-sdks">TS / Python SDKs</a>
</p>

---

## Why MuxGate Exists

Text LLM gateways (`LiteLLM`, `New-API`) were built for synchronous token streams — **not $0.50–$4.05 async video jobs or multi-shot storyboard matrices**. Real AI video studios, batch renderers, and autonomous coding agents constantly bleed money on five unsolved problems:

1. **Double-billing retries**: Re-running a storyboard, agent step, or flaky workflow silently bills $0.87–$4.05 per video clip all over again.
2. **Expiring vendor CDN links**: Temporary signed URLs from video vendors die in hours — returning `403`/`404` and breaking timelines, databases, and NLE drafts.
3. **Fragmented async protocols**: Every vendor has different auth (HS256 JWT, `X-DashScope-Async`, `x-goog-api-key`, queue endpoints) and incompatible submit/poll/status JSON schemas.
4. **Burning live money in dev & CI**: Testing a video/image/TTS pipeline without VCR cassettes or deterministic dry-run outputs costs real cash on every CI commit.
5. **Runaway agent loops & multi-tenant overruns**: One unguarded coding agent loop or unisolated project calling a flagship video model can drain $200 in 10 minutes.

**MuxGate v0.7.2 runs as a single static Go binary (`CGO_ENABLED=0`, `<20MB` scratch Docker image, zero external DB, zero Node/Python runtime), shipping the `2027-01-02` multimodal pricing catalog (47 models including Lightricks LTX-2.5 Fast/Pro/ComfyUI and Alibaba HappyWan 45s), commercial `license_tier` metadata (`commercial-api` / `open-weights-apache2` / `open-weights-community` / `local-demo`), and lifecycle metadata (`active` / `legacy` / `deprecated`).**

<p align="center">
  <img src="./docs/assets/demo.gif" alt="MuxGate 4-Tab Broadcast Media Routing Console live walkthrough — Jobs & Live SSE cache hit savings, live shot-manifest.json Batch run, Asset Vault & Telemetry/Webhooks" width="100%" />
</p>
<p align="center"><sub>Live interactive walkthrough of <code>muxgate serve --mode dry-run</code> across all 4 tabs: Jobs &amp; Live SSE (<code>$saved</code> cache hits) → Batch &amp; Manifest live run → Asset Vault → Telemetry &amp; HMAC Webhooks. (<a href="./docs/assets/dashboard.png">Static high-res capture</a>)</sub></p>

---

## Freeze, rotate keys and export costs

Use `MUXGATE_API_KEY` or a comma-separated `MUXGATE_API_KEYS` list for administrators. The matching YAML fields are `server.api_key` and `server.api_keys`. Use different random keys for every role. A gateway administrator can rotate project keys from **+ Project → Replace keys only**. The server accepts the complete replacement list as `api_keys` on `POST /v1/projects`. Omit both key fields to retain access or supply an empty array to revoke all project keys. New project records persist key digests. Protect prior data volumes because older records may include raw secrets.

```sh
base=http://127.0.0.1:8787
auth="Authorization: Bearer $MUXGATE_API_KEY"
curl -fsS -H "$auth" -X POST "$base/v1/admin/freeze"
curl -fsS -H "$auth" "$base/v1/ledger/export?format=csv&project=studio&model=runway-gen4.5&date=2026-12-27" -o costs.csv
curl -fsS -H "$auth" "$base/v1/ledger/export?format=json&from=2026-12-01&to=2026-12-31" -o ledger.json
curl -fsS -H "$auth" "$base/metrics"
curl -fsS -H "$auth" -X POST "$base/v1/admin/unfreeze"
```

- **Freeze submissions** in the console pauses all seven generation POST routes, including simulations, with HTTP 503 and `service_frozen`. Only a configured administrator can change this setting. It survives a restart. Workers also check before new provider attempts. Already accepted tasks keep polling and mirroring. Status, downloads, estimates, budget and ledger reads remain available. Use **Resume submissions** when ready. A freeze cannot recall a request already in flight.
- **Export ledger** respects the selected project, model and UTC day. A project key sees only its own rows. The HTTP API also accepts inclusive `from` and `to` dates. See [OpenAPI](docs/openapi.yaml) for the CSV fields and JSON envelope. The ledger contains recorded charges at acceptance and separate savings or simulation flags. Reconcile estimates against supplier invoices. The [offline Action](action/README.md) checks an exported snapshot against a USD ceiling.
- **Prometheus** uses text format 0.0.4. A keyless install exposes `GET /metrics` locally. When keys are configured, give the scraper a gateway admin key. Never put credentials in the URL.

| Question | Metric or PromQL |
| --- | --- |
| Which jobs finished? | `muxgate_jobs_total{provider,modality,status}` counts final states. `muxgate_jobs_created_total` includes active jobs. |
| Are lookups hitting cache? | `muxgate_cache_hit_ratio`, `muxgate_cache_hits_total{modality}` and `muxgate_cache_misses_total{modality}`. Older log entries use `unknown`. |
| Which projects and models cost money? | `sum by (project,model) (increase(muxgate_usd_spent_total[24h]))`. Each series also has a provider label. See `muxgate_usd_saved_total{project}` for savings. |
| How long do attempts take? | `muxgate_provider_latency_seconds{quantile="0.95"}` reports lifetime p95 by provider. The summary also includes p50, p99, sum and count. It excludes cache hits, replay, dry runs and budget rejections. |
| Is work blocked or money held? | `muxgate_budget_rejections_total`, `muxgate_jobs_queued`, `muxgate_jobs_in_flight`, `muxgate_reserved_usd`, `muxgate_frozen` and `muxgate_webhook_failures_total`. |

When upgrading, use `sum(muxgate_cache_hits_total)` and `sum(muxgate_cache_misses_total)` for totals across modalities. Use the JSON ledger for exact UTC date boundaries.

## Video protocol fixtures

Run `muxgate serve --mode dry-run` and submit the [six local examples](configs/video-dry-run.json) with `curl -fsS -H "$auth" -H "Content-Type: application/json" --data-binary @configs/video-dry-run.json "$base/v1/media/batches"`. Every example explicitly sets dry-run. The generated previews test the gateway and do not measure output quality.

- [Luma Dream Machine v1](https://docs.lumalabs.ai/reference/creategeneration) accepts a prompt and optional HTTP(S) first frame. Use 5 or 9 seconds. [Deletion](https://docs.lumalabs.ai/reference/deletegeneration) is best effort.
- [Runway](https://docs.dev.runwayml.com/api/) uses Gen-4.5 for text or first-frame generation. Gen-4 Turbo requires a frame. Choose 2–10 seconds. [Catalog rates](https://docs.dev.runwayml.com/guides/pricing/) are estimates, configurable per contract.
- [OpenAI retired the Sora API on September 24, 2026](https://developers.openai.com/api/docs/deprecations/). The default host refuses new Sora orders without paid fallback. For an explicitly trusted compatible service, set its own `OPENAI_BASE_URL` and corresponding credentials. This setting also routes images and speech. Use 4, 8 or 12 seconds. The adapter posts multipart jobs, polls by ID and downloads authenticated content. A compatible service must implement active cancellation via DELETE for remote cancellation to work. Never assume a refund.
- The three adapters accept `providers.<name>.api_keys` or comma-separated `LUMA_API_KEYS`, `RUNWAY_API_SECRETS`, `OPENAI_API_KEYS`. New submissions rotate through keys. Polls, downloads and cancellations keep their original key. Only safe poll requests retry transient HTTP failures, up to three times with backoff and Retry-After. The [contract fixtures](internal/provider/testdata/video-contracts.json) and VCR tests run without paid API access.

## v0.7.2 2027-01-02 catalog, LTX-2.5 & commercial `license_tier` metadata (47 models)

- **Lightricks LTX-2.5 family**: Added **`ltx-2.5-fast`** (`fal-ai/ltx-2.5/text-to-video/fast`, max 20s, up to 1440p, native audio, `$0.04/s` configurable ref), **`ltx-2.5-pro`** (`fal-ai/ltx-2.5/text-to-video/pro`, max 10s, 1080p DFR, native audio, `$0.06/s` configurable ref), and local `$0.00` **`comfyui/ltx-2.5`** (max 20s, native audio), all tagged `license_tier: open-weights-community`.
- **Commercial `license_tier` metadata across all 47 models**: Every entry in `internal/catalog/pricing.yaml` and `configs/providers.yaml` declares `license_tier` (`commercial-api`, `open-weights-apache2`, `open-weights-community`, or `local-demo`), surfaced across `GET /v1/models` (with `?license_tier=` filter), `POST /v1/media/estimate`, CLI (`muxgate catalog --license-tier`, `muxgate estimate`), native 10-tool MCP (`list_media_models`, `estimate_media_cost`), OpenAPI 3.1, TS SDK, and `docs/budget-sandbox.html`.
- **Alibaba HappyWan (Wan 4.0) 45s flagship**: Includes **`happywan`** (`"Alibaba HappyWan (45s Native Audio, 70 Refs)"`, `$0.06/s` overridable reference rate, aliases `alibaba/happywan`, `alibaba/happy-wan/text-to-video`, `wan-4.0`, `wan4.0`) and **`happywan-prime`** (`"Alibaba HappyWan Prime (Fast 45s)"`, aliases `alibaba/happywan-prime`, `happywan-prime-us`).
- **Frontline video & image lineup**: Also includes `seedance-2.6`, `seedance-2.6-flash`, `muse-video-2` (`$0.08/s` native audio), `magi-2.5` (`sand-ai/magi-2.5/text-to-video`, 1080p native audio, 70 refs), `magi-2` (`open-weights-apache2`), `wan-3.0` (`wan3.0-video`), `wan-3.0-prime`, `kling-4.5`, `minimax-h3`, `vidu-q3`, `luma-ray-3`, `ltx-2`, local `$0.00` `comfyui/ltx-2`, plus image models `gpt-image-2`, `seedream-5.5`, `nano-banana-3`, and `fal-flux-2-pro`. Every built-in price is a configurable reference estimate overridable in `muxgate.yaml` or `MUXGATE_PRICING_FILE`.
- **Lifecycle warnings & migration guidance**: Estimating `sora-2` / `sora-2-pro` emits a clear warning citing OpenAI's `2026-09-24` Sora API shutdown and recommends `seedance-2.6`, `muse-video-2`, or `magi-2`, while preserving historical ledger lookups. See [`docs/releases/v0.7.2.md`](./docs/releases/v0.7.2.md).

## v0.7.2 reliability and operating limits

- Check `GET /v1/capabilities` and `GET /v1/models?modality=video` before ordering. The former describes HTTP operations, the latter indicates provider configuration and single first-frame support. Neither creates a job or proves paid service availability. Unknown paths return 404 on preflight.
- `POST /v1/videos` accepts JSON or multipart, e.g. `{"model":"mock-video","prompt":"Sunrise","seconds":"4","size":"1280x720"}`. Supply at most one `input_reference` file, image URL or project asset. Store the returned `id` immediately. Poll `GET /v1/videos/{id}`, then fetch `GET /v1/videos/{id}/content` when completed. Use `DELETE /v1/media/jobs/{id}` for cancellation. Other variants and multi-frame inputs are unsupported.
- Check `X-MuxGate-Mode` on videos and images, including cached responses. Dry-run fixtures, VCR replays and the mock provider are simulations. Request `response_format: "b64_json"` for inline image bytes or `url` for a vault link.
- Set `MUXGATE_API_KEY` or `server.api_key` to protect the API. Use Bearer or X-API-Key headers. Query-string secrets are rejected. Console keys stay in page memory and a 401 stops polling and events. Keep the listener private. Health and immutable `/assets/` links remain public to anyone with network access and the URL.
- Monitor `muxgate_jobs_queued`, `muxgate_jobs_in_flight` and `muxgate_reserved_usd`. A second process cannot open the same WAL directory. Give stdio a separate directory via `muxgate mcp --mode dry-run --data-dir .muxgate-mcp`.
- Compose builds locally and runs as UID/GID 65532. Before upgrading an existing volume, back it up and confirm that this user can write to `/data`. Keep the backup for rollback.
- Send an `Idempotency-Key` per order. Within one project, equivalent retries return the original job, including concurrent requests. Reusing a key with different generation inputs returns HTTP 409.
- Each provider attempt must fit request, batch, project and gateway limits. A rejected job costs nothing and returns HTTP 402 or 429. A partially successful batch reports its per-item failures and `budget_tripped`.
- Provider acceptance records the task ID and catalog estimate together before polling. If polling or mirroring fails, check that task with the provider before creating another order. The estimate is conservative and may differ from the provider invoice.
- Use one writer per data directory. Restart recovery preserves charges and marks interrupted work for review. A crash during submission can leave the provider outcome unknown. The gateway accounts for that exposure and does not retry it automatically.
- Uploads accept up to 32 MiB of file data. Larger files return HTTP 413. Live, dry-run and VCR use separate project caches. The new cache key changes cassette names, so record fresh fixtures explicitly before offline replay.

### Included from v0.3.0

- **Drop-In OpenAI-Compatible Media Proxy (`POST /v1/images/generations`)**: Swap a single `baseURL` line in the official **OpenAI SDK** (TypeScript / Python), **LangChain**, or **Vercel AI SDK** to route image generation through MuxGate's **SHA-256 cache**, **Auto-Mirror Asset Vault**, **per-project USD budget guard**, and **Prometheus `/metrics`** with zero code rewrites.
- **OpenAI Images request fields**: Supports `model` (including `gpt-image-1`, `dall-e-3`, `dall-e-2`, `fal-flux-pro`, `wan-image-2.5`, `mock-image`), `prompt`, `size` (`1024x1024`, `1792x1024`, `1024x1792`, `512x512`, `auto`, etc. parsed to dimensions & aspect ratio), `n` (`1..10` multi-image outputs with per-index deterministic Vault assets), `response_format` (`url` | `b64_json` sharing the same vaulted SHA-256 cache), `quality`, `style`, `user` (fallback project tenant), and `X-MuxGate-Cache: HIT|MISS`, `X-MuxGate-Job-Id`, `X-MuxGate-Cost-USD`, `X-MuxGate-Saved-USD` headers.
- **Spec-Compliant OpenAI Error JSON & Project Guardrails**: Validation (`400`), auth (`401`/`403`), hard USD budget breaches (`402` / `429` with `type: "insufficient_quota"`), and upstream failures (`502`) all return standard OpenAI `{ "error": { "message", "type", "param", "code" } }` JSON; project caps are enforced in both `live` and `dry-run` modes, and dry-run produces real valid PNG bytes so `b64_json` and Vault mirroring work end-to-end with zero API keys.
- **Prometheus Proxy Metrics & Atomic Vault Concurrency**: New `muxgate_openai_image_requests_total{outcome="hit|miss|error"}` counters alongside core spend/cache/rejection metrics, plus lock-free unique temp-file atomic commits in the Asset Vault verified under `go test -race`.

### Included from v0.2.0

- **Batch & `shot-manifest.json` v1.0 Matrix Engine**: Ingest `shot-manifest.json` v1.0 directly via `POST /v1/media/batches/from-manifest` (or generic `POST /v1/media/batches`) with bounded worker concurrency (`1..16`), per-batch hard `max_cost_usd` breaker, in-batch singleflight cache dedup, provider fallback, and exportable resolved `shot-manifest.json` pointing to durable `/assets/...` URIs.
- **HMAC-SHA256 Async Webhook Dispatcher**: Per-job, per-batch, per-project, or global `webhook_url` + `webhook_secret`, signing payloads with `X-MuxGate-Signature-256: sha256=<hex>` & `X-MuxGate-Event`, 3-attempt exponential retry, and a queryable `GET /v1/webhooks/deliveries` ledger.
- **Multi-Project Tenants, Bearer Auth & Isolated Quotas**: `POST /v1/projects`, `GET /v1/projects`, `X-MuxGate-Project`, and optional `Authorization: Bearer <key>` (global admin key or scoped project key) with isolated daily/monthly USD caps and cache-savings ledgers per tenant.
- **Reference Asset Upload & Content-Addressed Deduplication**: `POST /v1/assets/upload` (multipart/form-data or base64 JSON), `GET /v1/assets`, and `DELETE /v1/assets/{id}` storing files by SHA-256 (`asset_<sha256>`) so jobs referencing uploaded assets get deterministic cross-provider cache keys regardless of host URL.
- **Real-Time SSE Event Stream (`/v1/events`) + Provider Telemetry (`GET /v1/providers/stats`)**: Live Server-Sent Events for jobs, batches, budget blocks, assets, and webhooks, plus per-provider request count, success rate %, P50/P95 latency, spend, saved USD, and fallback recoveries.
- **4-Tab 2026 Embedded Broadcast Console**: `Jobs & Live SSE` (with project filter + live SSE wire) | `Batch & Manifest` (paste & run `shot-manifest.json` live) | `Asset Vault` (upload/preview/copy SHA-256/purge) | `Telemetry & Webhooks` (P50/P95 latency + HMAC delivery log).
- **OpenAPI 3.1 + Zero-Dep Client SDKs + 10 Guarded MCP Tools**: Served live at `/openapi.yaml` (`docs/openapi.yaml`), tested zero-dependency `sdk/ts/muxgate.ts` and `sdk/python/muxgate.py`, and 10 stdio JSON-RPC MCP tools inside the same single binary.

---

## Drop-In OpenAI-Compatible Media Proxy

Point any existing OpenAI Images client at MuxGate with **one `baseURL` change** — immediately gaining SHA-256 cache hits (`X-MuxGate-Cache: HIT`), permanent local/S3 Vault URLs, valid `b64_json` PNG payloads, per-project hard USD caps (`X-MuxGate-Project`, project Bearer key, or `user`), and Prometheus `/metrics`:

### OpenAI TypeScript / JavaScript SDK

```ts
import OpenAI from "openai";

const openai = new OpenAI({
  baseURL: "http://127.0.0.1:8787/v1", // 1-line swap -> SHA-256 cache + Vault + budget guard
  apiKey: process.env.MUXGATE_PROJECT_KEY ?? "muxgate",
  defaultHeaders: { "X-MuxGate-Project": "studio-tokyo" },
});

const img = await openai.images.generate({
  model: "gpt-image-1", // or "dall-e-3", "fal-flux-pro", "wan-image-2.5", "mock-image"
  prompt: "Minimalist brushed titanium espresso machine on obsidian plinth",
  size: "1792x1024",
  n: 2,
  response_format: "url", // or "b64_json" (shares the exact same SHA-256 cache!)
});
console.log(img.data[0].url); // permanent http://127.0.0.1:8787/assets/<hash>.png
```

### OpenAI Python SDK & LangChain

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://127.0.0.1:8787/v1",  # 1-line swap
    api_key="muxgate",
)
res = client.images.generate(
    model="dall-e-3",
    prompt="Neon rain on wet Tokyo asphalt, anamorphic lens",
    size="1024x1024",
    quality="hd",
    response_format="b64_json",
    user="studio-tokyo",  # fallback MuxGate project tenant for budget quotas
)
```

```python
# LangChain (langchain-community / langchain-openai)
from langchain_community.utilities.dalle_image_generator import DallEAPIWrapper

dalle = DallEAPIWrapper(
    model="dall-e-3",
    size="1024x1024",
    openai_api_base="http://127.0.0.1:8787/v1",  # 1-line swap
    openai_api_key="muxgate",
)
image_url = dalle.run("Minimalist studio ceramic mug")
```

### Vercel AI SDK (`@ai-sdk/openai`)

```ts
import { createOpenAI } from "@ai-sdk/openai";
import { experimental_generateImage as generateImage } from "ai";

const muxgate = createOpenAI({
  baseURL: "http://127.0.0.1:8787/v1", // 1-line swap
  apiKey: "muxgate",
  headers: { "X-MuxGate-Project": "web-app" },
});

const { image } = await generateImage({
  model: muxgate.image("gpt-image-1"),
  prompt: "Editorial broadcast studio console in obsidian graphite",
  size: "1024x1024",
});
```

### Verify Cache `MISS` → `HIT` & `b64_json` with `curl` (Zero API Keys)

```bash
muxgate serve --mode dry-run

# 1st call -> X-MuxGate-Cache: MISS (generates real valid PNG & mirrors to Vault)
curl -i -s -X POST http://127.0.0.1:8787/v1/images/generations \
  -H "Content-Type: application/json" \
  -H "X-MuxGate-Project: studio-tokyo" \
  -d '{"model":"gpt-image-1","prompt":"Minimal ceramic mug","size":"1024x1024","n":2}'

# 2nd identical call requesting b64_json -> X-MuxGate-Cache: HIT ($0.00, reads vaulted PNGs!)
curl -i -s -X POST http://127.0.0.1:8787/v1/images/generations \
  -H "Content-Type: application/json" \
  -H "X-MuxGate-Project: studio-tokyo" \
  -d '{"model":"gpt-image-1","prompt":"Minimal ceramic mug","size":"1024x1024","n":2,"response_format":"b64_json"}'
```

---

## MuxGate vs Alternatives

| Capability | **MuxGate v0.7.2** | LiteLLM | New-API / One-API | Raw Vendor SDKs |
| :--- | :---: | :---: | :---: | :---: |
| Single static binary (zero DB server) | **Yes** | No (Python + DB) | Go + MySQL/PG | No |
| **Drop-In OpenAI `/v1/images/generations` Proxy (`url` & `b64_json`, `n`, `X-MuxGate-Cache`)** | **Yes (1-line `baseURL`)** | Partial | Partial | OpenAI only |
| Unified Async Job + **Batch / `shot-manifest.json` v1.0 Matrix Engine** | **Yes (1..16 workers)** | Partial | No | Per-vendor |
| **SHA-256 Content-Addressed Deduplication Cache + `saved_usd` Ledger** | **Yes** | Text Redis only | No | No |
| **Auto-Mirror Asset Vault + `asset_<sha256>` Reference Uploads** | **Yes (Local + S3 SigV4)** | No | No | No |
| **HMAC-SHA256 Webhooks (3x Retry) + Live SSE (`/v1/events`) + P50/P95 Stats** | **Yes** | Partial | No | Per-vendor |
| **Multi-Project Tenants + Hard USD Budget Circuit Breaker** | **Yes (HTTP 402/429)** | Soft / async | User quotas | No |
| **VCR Cassette Record/Replay & Deterministic Valid MP4/PNG/WAV Dry-Run** | **Yes** | No | No | No |
| **Built-in Native Stdio MCP Server (`muxgate mcp`)** | **Yes (10 tools)** | Separate | No | No |
| Embedded 4-Tab Studio Console + OpenAPI 3.1 + Zero-Dep TS/Python SDKs | **Yes** | Separate UI | Yes | No |

---

## Architecture

```mermaid
flowchart LR
    Client["Apps / OpenAI SDK / LangChain / Vercel AI SDK<br/>TS & Python SDKs · ClipForge · HotClip · Dramake · CutBridge"] --> HTTP["MuxGate HTTP + SSE API<br/>/v1/images/generations · /v1/media/jobs · /v1/media/batches · /v1/events"]
    Agent["Claude Code / Codex / Cursor"] --> MCP["Native Stdio MCP<br/>muxgate mcp (10 guarded tools)"]

    HTTP --> Engine
    MCP --> Engine

    subgraph Engine["MuxGate v0.7.2 Core Engine (Single Go Binary)"]
        Tenant["1. Auth & Project Tenant<br/>Bearer Key · X-MuxGate-Project"]
        Cache["2. SHA-256 Content-Addressed Cache<br/>hit · asset_&lt;sha256&gt; refs · +saved_usd"]
        Budget["3. Hard USD Circuit Breaker<br/>Per-Project Daily / Monthly / Per-Job / Batch Cap"]
        Batch["4. Batch &amp; shot-manifest.json Engine<br/>1..16 Workers · Singleflight Dedup · Fallback Chain"]
        Vault["5. Auto-Mirror &amp; Upload Asset Vault<br/>Local /assets/&lt;id&gt; + Pure-Go S3/R2 SigV4"]
        Signals["6. SSE Event Hub + HMAC Webhooks + WAL Store<br/>3x Exponential Retry · P50/P95 Telemetry"]

        Tenant --> Cache -->|Miss| Budget --> Batch --> Vault --> Signals
        Cache -->|Hit| Vault
    end

    Batch --> Providers["12 Built-in Adapters<br/>Seedance · Kling · Wan · MiniMax · Veo<br/>Luma · Runway · Fal · Replicate · OpenAI · ComfyUI · Mock"]
```

---

## 10-Second Quick Start

### 1. Install & Run in Zero-Key `dry-run` Mode

Install via **Homebrew**, **Scoop**, **Go**, **Docker**, or download a prebuilt binary from [**GitHub Releases**](https://github.com/xixihhhh/muxgate/releases/latest):

```bash
# Option A: Homebrew (macOS / Linux)
brew install xixihhhh/tap/muxgate
muxgate serve --mode dry-run

# Option B: Scoop (Windows)
scoop bucket add xixihhhh https://github.com/xixihhhh/scoop-bucket
scoop install xixihhhh/muxgate
muxgate serve --mode dry-run

# Option C: Go install (Go 1.24+)
go install github.com/xixihhhh/muxgate/cmd/muxgate@v0.7.2
muxgate catalog
muxgate estimate --model happywan --duration 45 --resolution 1080p --audio --compare
muxgate serve --mode dry-run

# Option D: Docker Compose (build from source)
git clone --branch v0.7.2 https://github.com/xixihhhh/muxgate.git
cd muxgate
docker compose up --build
```

Open the embedded **4-Tab Broadcast Console** at **`http://127.0.0.1:8787/`** (and OpenAPI 3.1 schema at `/openapi.yaml`).

### 2. Render a `shot-manifest.json` v1.0 Batch & Verify Deduplication

```bash
# Run a shot-manifest.json v1.0 batch with 4 workers and a hard $8.00 breaker
curl -s -X POST "http://127.0.0.1:8787/v1/media/batches/from-manifest?model=seedance-2.5&resolution=1080p&audio=true&concurrency=4&max_cost_usd=8&wait=true" \
  -H "Content-Type: application/json" \
  -H "X-MuxGate-Project: studio-tokyo" \
  -d '{
    "schema_version": "1.0",
    "source_tool": "clipforge",
    "title": "Tokyo Midnight Launch",
    "fps": 30,
    "aspect_ratio": "16:9",
    "shots": [
      {"id":"shot-001","title":"Opening","source_uri":"","source_in_s":0,"source_out_s":5,"timeline_in_s":0,"timeline_out_s":5,"prompt":"Neon rain on wet Tokyo asphalt"},
      {"id":"shot-002","title":"Reprise","source_uri":"","source_in_s":0,"source_out_s":5,"timeline_in_s":5,"timeline_out_s":10,"prompt":"Neon rain on wet Tokyo asphalt"}
    ]
  }'

# Upload a reference frame by SHA-256 (`asset_<sha256>`) for deterministic cross-provider cache keys
curl -s -X POST http://127.0.0.1:8787/v1/assets/upload -F "file=@hero.png"

# Watch live SSE events and query per-provider P50/P95 telemetry
curl -N http://127.0.0.1:8787/v1/events
curl -s http://127.0.0.1:8787/v1/providers/stats
```

---

## Zero-Dep TypeScript & Python SDKs

Both SDKs ship right in this repo with **zero third-party dependencies**, the unified jobs API, live SSE streaming, and constant-time HMAC-SHA256 webhook verification:

- **TypeScript (`sdk/ts/muxgate.ts`)** — standard Fetch + Web Crypto (Node 20+/24+, Deno, Bun, browsers):
  ```ts
  import { MuxGateClient, verifyWebhookSignature } from "./sdk/ts/muxgate.ts";

  const mg = new MuxGateClient({ baseUrl: "http://127.0.0.1:8787", projectId: "studio-tokyo" });
  const batch = await mg.submitManifestBatch({ manifest, model: "seedance-2.5", concurrency: 4, max_cost_usd: 8, wait: true });
  const resolved = await mg.getResolvedManifest(batch.id); // every shot.source_uri -> /assets/...
  ```
- **Python (`sdk/python/muxgate.py`)** — pure Python 3.9+ stdlib (`urllib`, `hmac`, `hashlib`):
  ```python
  from sdk.python.muxgate import MuxGateClient, verify_webhook_signature

  mg = MuxGateClient("http://127.0.0.1:8787", project_id="studio-tokyo")
  up = mg.upload_asset("hero.png")  # -> asset_<sha256>
  job = mg.submit_job("Orbital camera shot", model="seedance-2.5", reference_asset_ids=[up["id"]], max_cost_usd=2.0, wait=True)
  ```

---

## 12 Built-in Provider Adapters

Every adapter is pure Go, cleanly tested with `httptest.Server`, and configured solely via environment variables or `muxgate.yaml`:

| Provider | Modalities | Models Included (2027-01-02 Catalog) | Auth Env Var(s) |
| :--- | :--- | :--- | :--- |
| **`seedance`** | Video, Image | `seedance-2.6`, `seedance-2.6-flash`, `seedance-2.5`, `seedream-5.5` (legacy: `seedance-2.0`) | `ARK_API_KEY` |
| **`kling`** | Video | `kling-4.5`, `kling-3.0` (legacy: `kling-2.6`; HS256 JWT built-in) | `KLING_ACCESS_KEY`, `KLING_SECRET_KEY` |
| **`wan`** | Video, Image | `happywan` (Wan 4.0 · 45s/70 refs), `happywan-prime` (Fast 45s), `wan-3.0` (`wan3.0-video`), `wan-3.0-prime` (`wan3.0-video-prime`) (legacy: `wan-2.6`, `wan-image-2.5`) | `DASHSCOPE_API_KEY` |
| **`minimax`** | Video, Audio | `minimax-h3`, `minimax-speech-2.5` (legacy: `minimax-hailuo-2`) | `MINIMAX_API_KEY` |
| **`veo`** | Video, Image | `veo-3.1`, `nano-banana-3` (Google Gemini Long-Running Ops / Image) | `GEMINI_API_KEY` |
| **`fal`** | Video, Image | `muse-video-2` (`$0.08/s`), `magi-2.5`, `magi-2`, `vidu-q3`, `ltx-2`, `fal-kling-v3`, `fal-flux-2-pro` (legacy: `fal-flux-pro`) | `FAL_KEY` |
| **`replicate`** | Video | `replicate-wan-2.5` (legacy, Predictions API) | `REPLICATE_API_TOKEN` |
| **`luma`** | Video | `luma-ray-3` (HDR reasoning; legacy: `luma-ray-2`, `luma-ray-flash-2`) | `LUMA_API_KEY` |
| **`runway`** | Video | `runway-gen4.5`, `runway-gen4-turbo` | `RUNWAY_API_SECRET` |
| **`openai`** | Image, Audio, Video | `gpt-image-2`, `openai-tts-1` (legacy: `gpt-image-1`; deprecated `sora-2`, `sora-2-pro` via compatible endpoint) | `OPENAI_API_KEY` |
| **`comfyui`** | Video, Image | `comfyui/ltx-2` (`$0.00` local 4K 50fps audio+video), `comfyui/wan2.1`, `comfyui/flux-dev` | None (`COMFYUI_URL`) |
| **`mock`** | Video, Image, Audio | `mock-video`, `mock-image`, `mock-audio` | None (built-in) |

**Community PRs can add new models in 15 lines** by appending a YAML entry to [`internal/catalog/pricing.yaml`](./internal/catalog/pricing.yaml) (or override at runtime via `MUXGATE_PRICING_FILE`).

---

## Built-in Native MCP Server

Download the [v0.7.2 binary](https://github.com/xixihhhh/muxgate/releases/tag/v0.7.2), verify its archive against `SHA256SUMS.txt`, and place the executable on your PATH. Run `muxgate mcp` inside the **exact same Go binary** — zero Node.js, zero Python, zero extra dependencies.

```json
{
  "mcpServers": {
    "muxgate": {
      "command": "muxgate",
      "args": ["mcp", "--mode", "dry-run", "--data-dir", ".muxgate-mcp"]
    }
  }
}
```

Install the companion Agent Skill or Plugin:

```bash
# skills.sh
npx skills add xixihhhh/muxgate

# Claude Code plugin marketplace
/plugin marketplace add xixihhhh/muxgate
/plugin install muxgate --marketplace xixihhhh/muxgate
```

### 10 Budget-Guarded MCP Tools

| Tool | Purpose | Safety Guard |
| :--- | :--- | :--- |
| `estimate_media_cost` | Instant pre-flight USD estimate + cross-provider comparison | Read-only |
| `list_media_models` | List models, pricing, audio support & local/configured status | Read-only |
| `generate_media` | Submit multimodal job with cache, auto-mirror, `asset_<sha256>` refs & fallback | **Requires `max_cost_usd`** + hard budget breaker |
| `get_media_job` | Poll job state, attempts, cache hit status & local asset path | Read-only |
| `get_budget_status` | Live global or per-project spend, remaining caps & cumulative `saved_usd` | Read-only |
| `search_cached_assets` | Search locally mirrored assets to reuse clips at `$0.00` | Read-only |
| `submit_media_batch` | Run bounded-concurrency (`1..16`) batch or `shot-manifest.json` v1.0 matrix | **Requires `max_cost_usd`** batch breaker |
| `get_batch_status` | Poll batch progress (`completed/failed/cached/saved_usd`) & resolved manifest | Read-only |
| `list_provider_telemetry` | Inspect per-provider requests, success rate %, P50/P95 latency & fallback recoveries | Read-only |
| `list_vault_assets` | Browse uploaded `asset_<sha256>` reference assets & generated Vault outputs | Read-only |

---

## HTTP API & CLI Reference

Full OpenAPI 3.1 schema: [`docs/openapi.yaml`](./docs/openapi.yaml) (also served live at `GET /openapi.yaml`).

| Method & Path | Description |
| :--- | :--- |
| `GET /v1/capabilities` · `POST /v1/videos` · `GET /v1/videos/{id}` · `GET /v1/videos/{id}/content` | Discover, submit, poll and download videos |
| `POST /v1/media/jobs` · `GET /v1/media/jobs` · `GET/DELETE /v1/media/jobs/{id}` | Unified async jobs (`X-MuxGate-Project`, `Idempotency-Key`, `reference_asset_ids`, `webhook_url`, `webhook_secret`) |
| `POST /v1/media/batches` · `POST /v1/media/batches/from-manifest` | Bounded-concurrency (`1..16`) batch & `shot-manifest.json` v1.0 matrix execution with hard `max_cost_usd` cap |
| `GET /v1/media/batches` · `GET /v1/media/batches/{id}` · `GET /v1/media/batches/{id}/manifest` | Inspect batch counters & export resolved `shot-manifest.json` pointing to `/assets/...` |
| `POST /v1/assets/upload` · `GET /v1/assets` · `DELETE /v1/assets/{id}` · `GET /assets/{id}` | Content-addressed `asset_<sha256>` reference upload (multipart/base64), Vault search, purge & immutable Range serving |
| `POST /v1/projects` · `GET /v1/projects` · `GET /v1/budget` | Multi-project tenants, Bearer keys, isolated daily/monthly USD caps & cache-savings ledgers |
| `GET /v1/events` · `GET /v1/providers/stats` · `GET /v1/webhooks/deliveries` | Real-time SSE stream, per-provider P50/P95 telemetry & HMAC-SHA256 webhook delivery ledger |
| `POST /v1/media/estimate` · `GET /v1/models` · `GET /v1/providers` | Pre-flight cost estimation, model catalog & fallback route inspection |
| `POST /v1/images/generations` · `POST /v1/videos/generations` · `POST /v1/audio/speech` | Drop-in OpenAI-compatible proxy (`url` & `b64_json`, `n`, `size`, `quality`, `style`, `X-MuxGate-Cache` & OpenAI error JSON) |
| `POST /v1/admin/freeze` · `POST /v1/admin/unfreeze` | Persist or lift the global submission pause with a gateway admin key |
| `GET /v1/ledger/export` | Project-scoped CSV or JSON costs and savings |
| `GET /openapi.yaml` · `GET /healthz` · `GET /metrics` · `GET /` | OpenAPI 3.1 spec, liveness probe, Prometheus exposition metrics & embedded 4-Tab Console |

---

## Part of the Open AI Video Suite

MuxGate pairs seamlessly as the shared media-generation backbone for the **Open AI Video Suite** by [`xixihhhh`](https://github.com/xixihhhh):

- **[ClipForge](https://github.com/xixihhhh/clipforge)** — AI E-Commerce & UGC Short-Video Factory (`shot-manifest.json` v1.0 native)
- **[HotClip](https://github.com/xixihhhh/hotclip)** — Local-First Open-Source Opus Clip Alternative (`shot-manifest.json` v1.0 + FCPXML v1.10)
- **[Dramake](https://github.com/xixihhhh/ai-short-drama-skill)** — AI Short-Drama Director Skill for Coding Agents
- **[CutBridge](https://github.com/xixihhhh/cutbridge)** — Universal NLE Timeline Bridge (CapCut/Jianying ↔ Resolve ↔ Premiere ↔ OTIO ↔ `shot-manifest.json`)

---

## License

MIT © 2026 [xixihhhh](https://github.com/xixihhhh)
