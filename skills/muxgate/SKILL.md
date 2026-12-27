---
name: muxgate
description: Operate MuxGate v0.4.0 — the open-source single-binary async multimodal media gateway for AI video (Seedance, Kling, Wan, MiniMax, Veo, Fal, Replicate, ComfyUI), image, and audio/TTS models with a drop-in OpenAI-compatible /v1/images/generations proxy (1-line baseURL swap, url & b64_json, X-MuxGate-Cache), SHA-256 deduplication cache, shot-manifest.json v1.0 batch matrix engine, HMAC-SHA256 webhooks, multi-project quotas, content-addressed Asset Vault uploads, live SSE telemetry, zero-dep TS/Python SDKs, and 10 guarded stdio MCP tools. Use whenever an agent or pipeline needs to estimate costs, proxy OpenAI Images calls with caching & budget guards, render single shots or shot-manifest.json batches with hard USD caps, inspect provider P50/P95 telemetry, manage Vault assets, or run zero-cost dry-run/VCR media tests.
---

# MuxGate Agent Skill (v0.4.0)

## v0.4.0 reliability and operating limits

- Send an `Idempotency-Key` per order. Within one project, equivalent retries return the original job, including concurrent requests. Reusing a key with different generation inputs returns HTTP 409.
- Each provider attempt must fit request, batch, project and gateway limits. A rejected job costs nothing and returns HTTP 402 or 429. A partially successful batch reports its per-item failures and `budget_tripped`.
- Provider acceptance records the task ID and catalog estimate together before polling. If polling or mirroring fails, check that task with the provider before creating another order. The estimate is conservative and may differ from the provider invoice.
- Use one writer per data directory. Restart recovery preserves charges and marks interrupted work for review. A crash during submission can leave the provider outcome unknown. The gateway accounts for that exposure and does not retry it automatically.
- Uploads accept up to 32 MiB of file data. Larger files return HTTP 413. Live, dry-run and VCR use separate project caches. The new cache key changes cassette names, so record fresh fixtures explicitly before offline replay.

MuxGate protects autonomous coding agents and AI video pipelines from double-billing retries, expired vendor CDN links, and runaway video-generation spend.

## Core Guardrail Rule

**Always estimate cost first, and ALWAYS pass an explicit `max_cost_usd` cap when calling `generate_media` or `submit_media_batch`!**

## Built-in Native MCP Server (`muxgate mcp`)

No Node or Python runtime is needed — the single `muxgate` Go binary speaks JSON-RPC 2.0 MCP directly on stdio:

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

Switch `--mode dry-run` to `--mode vcr` (offline CI replay) or `--mode live` (with provider API keys set in environment) when ready for production renders.

### Available MCP Tools (10 Guarded Tools)

1. **`estimate_media_cost`** — Compute pre-flight USD price for a model (supports `duration_sec`, `resolution`, `audio`, `compare: true` across providers).
2. **`list_media_models`** — List all supported video, image, and audio models with pricing and configured/local status.
3. **`generate_media`** — Submit a guarded multimodal job. **Requires `max_cost_usd`**. Supports `project_id`, `reference_asset_ids` (`asset_<sha256>`), `webhook_url`, and `fallback_models`. Checks SHA-256 cache first (`<5ms` at `$0.00` on hit) and auto-mirrors outputs to the Vault.
4. **`get_media_job`** — Poll or inspect job status, provider attempt history, cache hit status, cost/saved USD, and local mirrored asset paths.
5. **`get_budget_status`** — Inspect global or per-project (`project_id`) daily/monthly spend, remaining caps, total `saved_usd`, and cache hit ratio.
6. **`search_cached_assets`** — Search local mirrored assets by prompt substring, modality, model, or project to reuse existing clips at `$0.00`.
7. **`submit_media_batch`** — Submit a bounded-concurrency (`1..16`) matrix batch from either an `items` array OR a cross-repo `shot-manifest.json` v1.0 `manifest` object. **Requires `max_cost_usd`** hard per-batch circuit breaker; exports a resolved `shot-manifest.json` pointing to durable `/assets/...` URIs.
8. **`get_batch_status`** — Inspect batch progress counters (`completed/failed/cached/saved_usd`), per-item statuses, and resolved `shot-manifest.json`.
9. **`list_provider_telemetry`** — Inspect per-provider request count, success rate %, P50/P95 latency (ms), spend, saved USD, and fallback recoveries.
10. **`list_vault_assets`** — Browse all content-addressed Vault assets (uploaded `asset_<sha256>` references and generated mirrored outputs) with SHA-256 digests and sizes.

## Recommended Agent Workflow

1. Call `list_vault_assets` / `search_cached_assets` to check if a usable reference or generated asset already exists (`$0.00`).
2. Call `estimate_media_cost` with `compare: true` and `list_provider_telemetry` to pick the fastest, most cost-effective model.
3. Call `get_budget_status` (with `project_id` if running inside a multi-tenant workspace) to confirm remaining daily/monthly budget.
4. Call `generate_media` or `submit_media_batch` (with `shot-manifest.json` v1.0) using a tight `max_cost_usd` cap and `fallback_models`.
5. Pass the resolved `shot-manifest.json` or durable `/assets/...` paths directly into **ClipForge**, **HotClip**, **Dramake**, **CutBridge**, or FFmpeg — never depend on expiring vendor CDN URLs.

## HTTP, OpenAI Drop-In Proxy, SDK & CLI Quick Reference

```bash
# Zero-key local dry-run gateway + 4-Tab Broadcast Console at http://127.0.0.1:8787
muxgate serve --mode dry-run

# Drop-in OpenAI-compatible POST /v1/images/generations (1-line baseURL: http://127.0.0.1:8787/v1)
# Supports url & b64_json, n (1..10), size (1024x1024/1792x1024/512x512/auto), quality, style,
# project routing (Bearer key / X-MuxGate-Project / user), X-MuxGate-Cache: HIT|MISS, and OpenAI error JSON.
curl -i -s -X POST http://127.0.0.1:8787/v1/images/generations \
  -H "Content-Type: application/json" \
  -H "X-MuxGate-Project: studio-tokyo" \
  -d '{"model":"gpt-image-1","prompt":"Minimalist studio mug","size":"1024x1024","n":2,"response_format":"b64_json"}'

# Ingest shot-manifest.json v1.0 directly into a bounded-concurrency batch
curl -s -X POST "http://127.0.0.1:8787/v1/media/batches/from-manifest?model=seedance-2.5&concurrency=4&max_cost_usd=8&wait=true" \
  -H "Content-Type: application/json" --data-binary @shot-manifest.json

# Upload content-addressed reference asset (asset_<sha256>)
curl -s -X POST http://127.0.0.1:8787/v1/assets/upload -F "file=@hero.png"

# Inspect live SSE events, Prometheus /metrics & OpenAPI 3.1 spec
curl -N http://127.0.0.1:8787/v1/events
curl -s http://127.0.0.1:8787/metrics
curl -s http://127.0.0.1:8787/openapi.yaml
```
