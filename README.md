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
  <img src="https://img.shields.io/badge/Docker-%3C10MB%20scratch-18181B?style=flat-square&logo=docker&logoColor=white" alt="Docker scratch" />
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

**MuxGate v0.2.0 solves all of this in a single ~8.2 MB static Go binary (`CGO_ENABLED=0`, `<20MB` scratch Docker image, zero external DB, zero Node/Python runtime).**

<p align="center">
  <img src="./docs/assets/demo.gif" alt="MuxGate v0.2.0 4-Tab Broadcast Media Routing Console live walkthrough — Jobs & Live SSE cache hit savings, live shot-manifest.json Batch run, Asset Vault & Telemetry/Webhooks" width="100%" />
</p>
<p align="center"><sub>Live interactive walkthrough of <code>muxgate serve --mode dry-run</code> across all 4 tabs: Jobs &amp; Live SSE (<code>$saved</code> cache hits) → Batch &amp; Manifest live run → Asset Vault → Telemetry &amp; HMAC Webhooks. (<a href="./docs/assets/dashboard.png">Static high-res capture</a>)</sub></p>

---

## What's New in v0.2.0

- **Batch & `shot-manifest.json` v1.0 Matrix Engine**: Ingest `shot-manifest.json` v1.0 directly via `POST /v1/media/batches/from-manifest` (or generic `POST /v1/media/batches`) with bounded worker concurrency (`1..16`), per-batch hard `max_cost_usd` breaker, in-batch singleflight cache dedup, provider fallback, and exportable resolved `shot-manifest.json` pointing to durable `/assets/...` URIs.
- **HMAC-SHA256 Async Webhook Dispatcher**: Per-job, per-batch, per-project, or global `webhook_url` + `webhook_secret`, signing payloads with `X-MuxGate-Signature-256: sha256=<hex>` & `X-MuxGate-Event`, 3-attempt exponential retry, and a queryable `GET /v1/webhooks/deliveries` ledger.
- **Multi-Project Tenants, Bearer Auth & Isolated Quotas**: `POST /v1/projects`, `GET /v1/projects`, `X-MuxGate-Project`, and optional `Authorization: Bearer <key>` (global admin key or scoped project key) with isolated daily/monthly USD caps and cache-savings ledgers per tenant.
- **Reference Asset Upload & Content-Addressed Deduplication**: `POST /v1/assets/upload` (multipart/form-data or base64 JSON), `GET /v1/assets`, and `DELETE /v1/assets/{id}` storing files by SHA-256 (`asset_<sha256>`) so jobs referencing uploaded assets get deterministic cross-provider cache keys regardless of host URL.
- **Real-Time SSE Event Stream (`/v1/events`) + Provider Telemetry (`GET /v1/providers/stats`)**: Live Server-Sent Events for jobs, batches, budget blocks, assets, and webhooks, plus per-provider request count, success rate %, P50/P95 latency, spend, saved USD, and fallback recoveries.
- **4-Tab 2026 Embedded Broadcast Console**: `Jobs & Live SSE` (with project filter + live SSE wire) | `Batch & Manifest` (paste & run `shot-manifest.json` live) | `Asset Vault` (upload/preview/copy SHA-256/purge) | `Telemetry & Webhooks` (P50/P95 latency + HMAC delivery log).
- **OpenAPI 3.1 + Zero-Dep Client SDKs + 10 Guarded MCP Tools**: Served live at `/openapi.yaml` (`docs/openapi.yaml`), tested zero-dependency `sdk/ts/muxgate.ts` and `sdk/python/muxgate.py`, and 10 stdio JSON-RPC MCP tools inside the same single binary.

---

## MuxGate vs Alternatives

| Capability | **MuxGate v0.2.0** | LiteLLM | New-API / One-API | Raw Vendor SDKs |
| :--- | :---: | :---: | :---: | :---: |
| Single static binary (~8.2 MB, zero DB server) | **Yes** | No (Python + DB) | Go + MySQL/PG | No |
| Unified Async Job + **Batch / `shot-manifest.json` v1.0 Matrix Engine** | **Yes (1..16 workers)** | Partial | No | Per-vendor |
| **SHA-256 Content-Addressed Deduplication Cache + `saved_usd` Ledger** | **Yes (<5ms)** | Text Redis only | No | No |
| **Auto-Mirror Asset Vault + `asset_<sha256>` Reference Uploads** | **Yes (Local + S3 SigV4)** | No | No | No |
| **HMAC-SHA256 Webhooks (3x Retry) + Live SSE (`/v1/events`) + P50/P95 Stats** | **Yes** | Partial | No | Per-vendor |
| **Multi-Project Tenants + Hard USD Budget Circuit Breaker** | **Yes (HTTP 402)** | Soft / async | User quotas | No |
| **VCR Cassette Record/Replay & Deterministic Valid MP4/PNG/WAV Dry-Run** | **Yes** | No | No | No |
| **Built-in Native Stdio MCP Server (`muxgate mcp`)** | **Yes (10 tools)** | Separate | No | No |
| Embedded 4-Tab Studio Console + OpenAPI 3.1 + Zero-Dep TS/Python SDKs | **Yes** | Separate UI | Yes | No |

---

## Architecture

```mermaid
flowchart LR
    Client["Apps / TS & Python SDKs / OpenAI SDK<br/>ClipForge · HotClip · Dramake · CutBridge"] --> HTTP["MuxGate HTTP + SSE API<br/>/v1/media/jobs · /v1/media/batches · /v1/assets/upload · /v1/events"]
    Agent["Claude Code / Codex / Cursor"] --> MCP["Native Stdio MCP<br/>muxgate mcp (10 guarded tools)"]

    HTTP --> Engine
    MCP --> Engine

    subgraph Engine["MuxGate v0.2.0 Core Engine (Single Go Binary)"]
        Tenant["1. Auth & Project Tenant<br/>Bearer Key · X-MuxGate-Project"]
        Cache["2. SHA-256 Content-Addressed Cache<br/>&lt;5ms hit · asset_&lt;sha256&gt; refs · +saved_usd"]
        Budget["3. Hard USD Circuit Breaker<br/>Per-Project Daily / Monthly / Per-Job / Batch Cap"]
        Batch["4. Batch &amp; shot-manifest.json Engine<br/>1..16 Workers · Singleflight Dedup · Fallback Chain"]
        Vault["5. Auto-Mirror &amp; Upload Asset Vault<br/>Local /assets/&lt;id&gt; + Pure-Go S3/R2 SigV4"]
        Signals["6. SSE Event Hub + HMAC Webhooks + WAL Store<br/>3x Exponential Retry · P50/P95 Telemetry"]

        Tenant --> Cache -->|Miss| Budget --> Batch --> Vault --> Signals
        Cache -->|Hit| Vault
    end

    Batch --> Providers["10 Built-in Adapters<br/>Seedance · Kling · Wan · MiniMax · Veo<br/>Fal · Replicate · OpenAI · ComfyUI · Mock"]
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
go install github.com/xixihhhh/muxgate/cmd/muxgate@latest
muxgate serve --mode dry-run

# Option D: Docker (<10MB scratch image)
docker run --rm -p 8787:8787 -e MUXGATE_MODE=dry-run ghcr.io/xixihhhh/muxgate:latest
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

Both SDKs ship right in this repo with **zero third-party dependencies**, full `v0.2.0` API coverage, live SSE streaming, and constant-time HMAC-SHA256 webhook verification:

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

## 10 Built-in Provider Adapters

Every adapter is pure Go, cleanly tested with `httptest.Server`, and configured solely via environment variables or `muxgate.yaml`:

| Provider | Modalities | Models Included | Auth Env Var(s) |
| :--- | :--- | :--- | :--- |
| **`seedance`** | Video | `seedance-2.5`, `seedance-2.0` (Volcengine Ark / BytePlus) | `ARK_API_KEY` |
| **`kling`** | Video | `kling-3.0`, `kling-2.6` (HS256 JWT built-in) | `KLING_ACCESS_KEY`, `KLING_SECRET_KEY` |
| **`wan`** | Video, Image | `wan-3.0`, `wan-2.6`, `wan-image-2.5` (DashScope) | `DASHSCOPE_API_KEY` |
| **`minimax`** | Video, Audio | `minimax-hailuo-2`, `minimax-speech-2.5` | `MINIMAX_API_KEY` |
| **`veo`** | Video | `veo-3.1` (Google Gemini Long-Running Ops) | `GEMINI_API_KEY` |
| **`fal`** | Video, Image | `fal-kling-v3`, `fal-flux-pro` (Queue API) | `FAL_KEY` |
| **`replicate`** | Video | `replicate-wan-2.5` (Predictions API) | `REPLICATE_API_TOKEN` |
| **`openai`** | Image, Audio | `gpt-image-1`, `openai-tts-1` (works with local Kokoro/CosyVoice via `OPENAI_BASE_URL`) | `OPENAI_API_KEY` |
| **`comfyui`** | Video, Image | `comfyui/wan2.1`, `comfyui/flux-dev` (local `/prompt` + `/history` + `/view`) | None (`COMFYUI_URL`) |
| **`mock`** | Video, Image, Audio | `mock-video`, `mock-image`, `mock-audio` | None (built-in) |

**Community PRs can add new models in 15 lines** by appending a YAML entry to [`internal/catalog/pricing.yaml`](./internal/catalog/pricing.yaml) (or override at runtime via `MUXGATE_PRICING_FILE`).

---

## Built-in Native MCP Server

Run `muxgate mcp` inside the **exact same Go binary** — zero Node.js, zero Python, zero extra dependencies.

```json
{
  "mcpServers": {
    "muxgate": {
      "command": "muxgate",
      "args": ["mcp", "--mode", "dry-run"]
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
| `POST /v1/media/jobs` · `GET /v1/media/jobs` · `GET/DELETE /v1/media/jobs/{id}` | Unified async jobs (`X-MuxGate-Project`, `Idempotency-Key`, `reference_asset_ids`, `webhook_url`, `webhook_secret`) |
| `POST /v1/media/batches` · `POST /v1/media/batches/from-manifest` | Bounded-concurrency (`1..16`) batch & `shot-manifest.json` v1.0 matrix execution with hard `max_cost_usd` cap |
| `GET /v1/media/batches` · `GET /v1/media/batches/{id}` · `GET /v1/media/batches/{id}/manifest` | Inspect batch counters & export resolved `shot-manifest.json` pointing to `/assets/...` |
| `POST /v1/assets/upload` · `GET /v1/assets` · `DELETE /v1/assets/{id}` · `GET /assets/{id}` | Content-addressed `asset_<sha256>` reference upload (multipart/base64), Vault search, purge & immutable Range serving |
| `POST /v1/projects` · `GET /v1/projects` · `GET /v1/budget` | Multi-project tenants, Bearer keys, isolated daily/monthly USD caps & cache-savings ledgers |
| `GET /v1/events` · `GET /v1/providers/stats` · `GET /v1/webhooks/deliveries` | Real-time SSE stream, per-provider P50/P95 telemetry & HMAC-SHA256 webhook delivery ledger |
| `POST /v1/media/estimate` · `GET /v1/models` · `GET /v1/providers` | Pre-flight cost estimation, model catalog & fallback route inspection |
| `POST /v1/videos/generations` · `POST /v1/images/generations` · `POST /v1/audio/speech` | OpenAI-compatible multimodal drop-in routes |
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
