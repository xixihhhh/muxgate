---
name: muxgate
description: Operate MuxGate — the open-source single-binary async multimodal media gateway for AI video (Seedance, Kling, Wan, MiniMax, Veo, Fal, Replicate, ComfyUI), image, and audio/TTS models with content-addressed deduplication cache, auto-mirror vault, hard USD budget circuit breaker, VCR offline replay, and native stdio MCP tools. Use whenever an agent or pipeline needs to estimate costs, route or generate AI video/image/audio safely with hard USD caps, inspect cached assets, or run zero-cost dry-run/VCR media tests.
---

# MuxGate Agent Skill

MuxGate protects autonomous coding agents and AI video pipelines from double-billing retries, expired vendor CDN links, and runaway video-generation spend.

## Core Guardrail Rule

**Always estimate cost first, and ALWAYS pass an explicit `max_cost_usd` cap when calling `generate_media`!**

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

### Available MCP Tools (6)

1. **`estimate_media_cost`** — Compute pre-flight USD price for a model (supports `duration_sec`, `resolution`, `audio`, `compare: true` across providers).
2. **`list_media_models`** — List all supported video, image, and audio models with pricing and configured/local status.
3. **`generate_media`** — Submit a guarded multimodal job. **Requires `max_cost_usd`**. Automatically checks the SHA-256 deduplication cache first (returning `<5ms` at `$0.00` on hit), mirrors remote outputs to local/S3 Asset Vault, and executes fallback chains on upstream failure.
4. **`get_media_job`** — Poll or inspect job status, provider attempt history, cache hit status, cost/saved USD, and local mirrored asset paths.
5. **`get_budget_status`** — Inspect daily/monthly spend, remaining caps, total `saved_usd`, and cache hit ratio.
6. **`search_cached_assets`** — Search local mirrored assets by prompt substring, modality, or model to reuse existing clips instead of re-generating.

## Recommended Agent Workflow

1. Call `search_cached_assets` to see if a usable mirrored asset already exists locally (`$0.00`).
2. Call `estimate_media_cost` with `compare: true` to choose the best quality/cost model for the shot.
3. Call `get_budget_status` to confirm remaining daily/monthly budget.
4. Call `generate_media` with a tight `max_cost_usd` (e.g. `1.1 * estimated_usd`) and optional `fallback_models: ["kling-3.0", "wan-3.0", "comfyui/wan2.1"]`.
5. Pass the durable local asset path (`assets[0].local_path` or `/assets/<id>`) into downstream video assembly tools such as **ClipForge**, **HotClip**, **Dramake**, or FFmpeg — never depend on expiring vendor CDN URLs.

## HTTP & CLI Quick Reference

```bash
# Zero-key local dry-run gateway + Studio Dashboard at http://127.0.0.1:8787
muxgate serve --mode dry-run

# Pre-flight cross-provider cost comparison
muxgate estimate --model seedance-2.5 --duration 5 --resolution 1080p --audio --compare

# Submit & download mirrored clip
muxgate submit --mode dry-run --model seedance-2.5 --prompt "neon rain in Tokyo" --max-cost 1.5 --out ./shot.mp4

# Inspect budget & cache savings
muxgate budget
muxgate doctor
```
