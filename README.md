<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/">
    <img src="./docs/assets/social-preview.png" alt="MuxGate — Open-Source Async Multimodal Media Gateway" width="100%" />
  </a>
</p>

<p align="center">
  <strong>The open-source LiteLLM + Content-Addressed Cache + Auto-Mirror Vault + VCR Proxy for AI Video, Image &amp; Audio Models.</strong>
</p>

<p align="center">
  <a href="https://github.com/xixihhhh/muxgate/releases/latest"><img src="https://img.shields.io/github/v/release/xixihhhh/muxgate?style=flat-square&color=0ea5e9" alt="Release" /></a>
  <a href="https://github.com/xixihhhh/muxgate/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/xixihhhh/muxgate/ci.yml?branch=main&style=flat-square&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.24+" />
  <img src="https://img.shields.io/badge/Docker-%3C15MB%20scratch-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Docker <15MB" />
  <img src="https://img.shields.io/badge/MCP-6%20Guarded%20Tools-6366f1?style=flat-square" alt="Built-in MCP" />
  <a href="./LICENSE"><img src="https://img.shields.io/badge/License-MIT-10b981?style=flat-square" alt="MIT License" /></a>
</p>

<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/"><strong>Website &amp; Cost Calculator</strong></a>
  &nbsp;·&nbsp;
  <a href="./README.zh-CN.md"><strong>简体中文</strong></a>
  &nbsp;·&nbsp;
  <a href="#10-second-quick-start">Quick Start</a>
  &nbsp;·&nbsp;
  <a href="#built-in-native-mcp-server">MCP Server</a>
  &nbsp;·&nbsp;
  <a href="#10-built-in-provider-adapters">Providers</a>
</p>

---

## Why MuxGate Exists

Text LLM gateways (`LiteLLM`, `New-API`) were built for synchronous token streams — **not $0.50–$4.00 async video jobs**. Real AI video studios, batch renderers, and autonomous coding agents constantly bleed money on five unsolved problems:

1. **Double-billing retries**: Re-running a storyboard, agent step, or flaky workflow silently bills $0.87–$4.05 per video clip all over again.
2. **Expiring vendor CDN links**: Temporary signed URLs from video vendors die in hours — returning `403`/`404` and breaking timelines, databases, and NLE drafts.
3. **Fragmented async protocols**: Every vendor has different auth (HS256 JWT, `X-DashScope-Async`, `x-goog-api-key`, queue endpoints) and incompatible submit/poll/status JSON schemas.
4. **Burning live money in dev & CI**: Testing a video/image/TTS pipeline without VCR cassettes or deterministic dry-run outputs costs real cash on every CI commit.
5. **Runaway agent loops**: One unguarded coding agent loop calling a flagship video model can drain $200 in 10 minutes.

**MuxGate solves all five in a single ~8 MB static Go binary (`CGO_ENABLED=0`, zero external DB, zero Node/Python runtime).**

<p align="center">
  <img src="./docs/assets/dashboard.png" alt="MuxGate Embedded Studio Dashboard" width="100%" />
</p>

---

## MuxGate vs Alternatives

| Capability | **MuxGate** | LiteLLM | New-API / One-API | Raw Vendor SDKs |
| :--- | :---: | :---: | :---: | :---: |
| Single static binary (~8 MB, zero DB server) | **Yes** | No (Python + DB) | Go + MySQL/PG | No |
| Unified Async Job State Machine (`queued→running→mirroring→succeeded`) | **Yes** | Partial | No | Per-vendor |
| **SHA-256 Content-Addressed Deduplication Cache + `saved_usd` Ledger** | **Yes (<5ms)** | Text Redis only | No | No |
| **Auto-Mirror Asset Vault (Local + Pure-Go S3/R2/MinIO SigV4)** | **Yes** | No | No | No |
| **VCR Cassette Record/Replay & Deterministic Valid MP4/PNG/WAV Dry-Run** | **Yes** | No | No | No |
| **Hard USD Budget Circuit Breaker (Daily / Monthly / Per-Job / `max_cost_usd`)** | **Yes (HTTP 402)** | Soft / async | User quotas | No |
| **Ordered Cross-Provider Fallback Chain** (`seedance → kling → wan → comfyui`) | **Yes** | Text LLMs | Channel retry | Manual |
| **Built-in Native Stdio MCP Server (`muxgate mcp`)** | **Yes (6 tools)** | Separate | No | No |
| Embedded Studio Web Dashboard (`go:embed`) + Prometheus `/metrics` | **Yes** | Separate UI | Yes | No |

---

## Architecture

```mermaid
flowchart LR
    Client["Apps / Curl / OpenAI SDK<br/>ClipForge · HotClip · Dramake"] --> HTTP["MuxGate HTTP API<br/>/v1/media/jobs · /v1/videos · /v1/images · /v1/audio"]
    Agent["Claude Code / Codex / Cursor"] --> MCP["Native Stdio MCP<br/>muxgate mcp (6 guarded tools)"]

    HTTP --> Engine
    MCP --> Engine

    subgraph Engine["MuxGate Core Engine (Single Go Binary)"]
        Cache["1. SHA-256 Content-Addressed Cache<br/>&lt;5ms hit · $0.00 · +saved_usd"]
        Budget["2. Hard USD Circuit Breaker<br/>Daily / Monthly / Per-Job / max_cost_usd"]
        Mode["3. Mode Router<br/>Live | VCR Cassette | Dry-Run MP4/PNG/WAV"]
        Fallback["4. Ordered Fallback Chain<br/>seedance → kling → wan → comfyui"]
        Vault["5. Auto-Mirror Asset Vault<br/>Local /assets/&lt;sha256&gt; + S3/R2 SigV4"]
        WAL["WAL JSONL Persistent Store<br/>Zero CGO · Crash-Safe"]

        Cache -->|Miss| Budget --> Mode --> Fallback --> Vault
        Cache -->|Hit| Vault
        Vault --> WAL
    end

    Fallback --> Providers["10 Built-in Adapters<br/>Seedance · Kling · Wan · MiniMax · Veo<br/>Fal · Replicate · OpenAI · ComfyUI · Mock"]
```

---

## 10-Second Quick Start

### 1. Run in Zero-Key `dry-run` Mode

Download a prebuilt binary from [**GitHub Releases**](https://github.com/xixihhhh/muxgate/releases/latest), install with Go, or run via Docker:

```bash
# Option A: Go install (Go 1.24+)
go install github.com/xixihhhh/muxgate/cmd/muxgate@latest
muxgate serve --mode dry-run

# Option B: Docker (<15MB scratch image)
docker run --rm -p 8787:8787 -e MUXGATE_MODE=dry-run ghcr.io/xixihhhh/muxgate:latest
```

Open the embedded Studio Dashboard at **`http://127.0.0.1:8787/`**.

### 2. Verify Cache Deduplication + `saved_usd` in Two Commands

```bash
# Call 1 (Cache MISS -> generates valid playable dry-run MP4 & mirrors to /assets/<id>)
curl -s http://127.0.0.1:8787/v1/media/jobs \
  -H "Content-Type: application/json" \
  -d '{"model":"seedance-2.5","prompt":"Neon rain on Tokyo asphalt","duration_sec":5,"resolution":"1080p","audio":true}'

# Call 2 (Identical payload -> <5ms CACHE HIT, $0.00 cost, saved_usd += $0.87!)
curl -s http://127.0.0.1:8787/v1/media/jobs \
  -H "Content-Type: application/json" \
  -d '{"model":"seedance-2.5","prompt":"Neon rain on Tokyo asphalt","duration_sec":5,"resolution":"1080p","audio":true}'

# Pre-flight cross-provider price comparison
muxgate estimate --model seedance-2.5 --duration 5 --resolution 1080p --audio --compare
```

### 3. Switch to Live Production or VCR Mode

```bash
export ARK_API_KEY="your-volcengine-ark-key"
export KLING_ACCESS_KEY="your-kling-ak"
export KLING_SECRET_KEY="your-kling-sk"
export DASHSCOPE_API_KEY="your-dashscope-key"
export MUXGATE_BUDGET_DAILY_USD=50
export MUXGATE_BUDGET_PER_JOB_USD=5

# Live production with hard USD guard + automatic fallback chain
muxgate serve --mode live

# Or record once & replay offline in CI at $0.00
muxgate serve --mode vcr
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

### Claude Code / Cursor / Codex Configuration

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

### 6 Budget-Guarded MCP Tools

| Tool | Purpose | Safety Guard |
| :--- | :--- | :--- |
| `estimate_media_cost` | Instant pre-flight USD estimate + cross-provider comparison | Read-only |
| `list_media_models` | List models, pricing, audio support & local/configured status | Read-only |
| `generate_media` | Submit multimodal job with cache, auto-mirror & fallback | **Requires `max_cost_usd`** + hard budget breaker |
| `get_media_job` | Poll job state, attempts, cache hit status & local asset path | Read-only |
| `get_budget_status` | Live daily/monthly spend, remaining caps & cumulative `saved_usd` | Read-only |
| `search_cached_assets` | Search locally mirrored assets to reuse clips at `$0.00` | Read-only |

---

## HTTP API & CLI Reference

### REST & OpenAI-Compatible Endpoints

| Method & Path | Description |
| :--- | :--- |
| `POST /v1/media/jobs` | Submit unified async job (supports `Idempotency-Key`, `cache`, `fallback_models`, `max_cost_usd`, `webhook_url`, `wait`) |
| `GET /v1/media/jobs` | List jobs (filter by `status`, `modality`, `limit`) |
| `GET /v1/media/jobs/{id}` | Poll single job status, attempts, cost, and mirrored assets |
| `DELETE /v1/media/jobs/{id}` | Cancel an in-flight job and refund budget reservation |
| `POST /v1/media/estimate` | Pre-flight USD cost estimate + cross-provider comparison |
| `POST /v1/videos/generations` | OpenAI-compatible synchronous/wait video generation route |
| `POST /v1/images/generations` | OpenAI-compatible image generation route |
| `POST /v1/audio/speech` | OpenAI-compatible TTS streaming raw audio bytes + `X-MuxGate-Cache` headers |
| `GET /v1/models` | List models with pricing and configuration status |
| `GET /v1/budget` · `GET /v1/providers` · `GET /v1/assets` | Gateway spend, health matrix, and cached asset search |
| `GET /assets/{id}` | Immutable content-addressed local Vault asset serving (supports HTTP Range) |
| `GET /healthz` · `GET /metrics` · `GET /` | Health probe, Prometheus exposition metrics, and embedded Web Dashboard |

### CLI Commands

```bash
muxgate serve [--addr 127.0.0.1:8787] [--mode dry-run|vcr|live] [--config muxgate.yaml]
muxgate mcp [--mode dry-run|vcr|live] [--config muxgate.yaml]
muxgate estimate --model seedance-2.5 --duration 5 --resolution 1080p --audio --compare
muxgate submit --model seedance-2.5 --prompt "..." --max-cost 2.0 --out ./clip.mp4
muxgate budget
muxgate doctor
muxgate version
```

---

## Part of the Open AI Video Suite

MuxGate pairs seamlessly as the shared media-generation backbone for the **Open AI Video Suite** by [`xixihhhh`](https://github.com/xixihhhh):

- **[ClipForge](https://github.com/xixihhhh/clipforge)** — AI E-Commerce & UGC Short-Video Factory (product-locked video, kinetic overlays, variant matrix, Jianying/CapCut drafts)
- **[HotClip](https://github.com/xixihhhh/hotclip)** — Local-First Open-Source Opus Clip Alternative (10-signal highlight detection, 9:16 auto-reframe, FCPXML v1.10)
- **[Dramake](https://github.com/xixihhhh/ai-short-drama-skill)** — AI Short-Drama Director Skill for Coding Agents (storyboards, character bibles, 4-gate anti-slop QA)

---

## License

MIT © 2026 [xixihhhh](https://github.com/xixihhhh)
