<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/budget-sandbox.html?lang=zh"><strong>15 秒预算与熔断沙盘 · 零安装试发 6 条请求</strong></a><br>
  同键改提示词会冲突，原样重试会复用任务。浏览器离线模拟，实际计费以供应商账单为准。
</p>

<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/">
    <img src="./docs/assets/social-preview.png" alt="MuxGate — 开源异步多模态媒体网关" width="100%" />
  </a>
</p>

<p align="center">
  <strong>专为 AI 视频、图像与音频模型打造的开源单二进制网关：SHA-256 去重缓存 + <code>shot-manifest.json</code> 批量矩阵引擎 + HMAC Webhook + 多项目配额 + 资产 Vault + 实时 SSE + 原生 10 工具 MCP。</strong>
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
  <a href="https://xixihhhh.github.io/muxgate/"><strong>官网与实时省钱计算器</strong></a>
  &nbsp;·&nbsp;
  <a href="./README.md"><strong>English</strong></a>
  &nbsp;·&nbsp;
  <a href="./docs/openapi.yaml"><strong>OpenAPI 3.1</strong></a>
  &nbsp;·&nbsp;
  <a href="#10-秒极速上手">快速开始</a>
  &nbsp;·&nbsp;
  <a href="#一行-baseurl-无缝接入-openai-兼容媒体代理">OpenAI 无缝代理</a>
  &nbsp;·&nbsp;
  <a href="#内置原生-mcp-server">MCP（10 工具）</a>
  &nbsp;·&nbsp;
  <a href="#零依赖-typescript--python-sdk">TS / Python SDK</a>
</p>

---

## 为什么需要 MuxGate？

市面上的 LLM 网关（`LiteLLM`、`New-API`）主要面向同步文本流，而 **单次调用动辄 $0.5–$4 的异步 AI 视频/图像/音频管线** 一直面临五个高成本痛点：

1. **重试导致重复扣费**：分镜重跑、Agent 重试或流程中断后重来，相同参数被厂商反复计费。
2. **厂商临时 CDN 链接快速过期**：视频生成链接往往几小时后就返回 `403`/`404`，直接把剪辑时间线和业务数据库搞坏。
3. **异步轮询与鉴权协议碎片化**：火山引擎 Ark（Seedance）、可灵 HS256 JWT、阿里百炼 DashScope（Wan）、MiniMax、Gemini Veo、Fal、Replicate、OpenAI、本地 ComfyUI 各玩各的。
4. **开发与 CI 测试疯狂烧真钱**：没有离线 VCR 录播与零成本合成视频/图片/音频 `dry-run` 模式，跑一次端到端测试就烧掉几美元。
5. **Agent 死循环与多项目失控账单**：自主 Coding Agent 一旦进入重试循环，十几分钟就能刷爆 API 额度。

**MuxGate v0.7.2 用一个纯 Go 静态二进制（`CGO_ENABLED=0`，`<20MB` scratch Docker 镜像，零外部数据库，零 Node/Python 依赖）提供本地媒体网关，内置 `2027-01-02` 多模态定价目录（47 模型，含 Lightricks LTX-2.5 Fast/Pro/ComfyUI 与阿里 HappyWan 45s 旗舰）、商用许可等级（`license_tier`）与生命周期元数据（`active` / `legacy` / `deprecated`）。**

<p align="center">
  <img src="./docs/assets/demo.gif" alt="MuxGate 四标签广电级控制台真实交互录屏：Jobs & Live SSE 缓存省钱、Batch & Manifest 批量渲染、Asset Vault 与 Telemetry/Webhooks" width="100%" />
</p>
<p align="center"><sub><code>muxgate serve --mode dry-run</code> 四标签实时交互录屏：Jobs &amp; Live SSE（<code>$saved</code> 缓存命中）→ Batch &amp; Manifest 实时执行 <code>shot-manifest.json</code> → Asset Vault 资产库 → Telemetry &amp; HMAC Webhooks。（<a href="./docs/assets/dashboard.png">静态高清截图</a>）</sub></p>

---

## 新增异步视频、紧急停单和成本下钻

| 供应商 | 模型与输入 | 单密钥或多密钥环境变量 |
| --- | --- | --- |
| [Luma Dream Machine v1](https://docs.lumalabs.ai/reference/creategeneration) | `luma-ray-2`、`luma-ray-flash-2`，文字或首帧 URL，5 或 9 秒 | `LUMA_API_KEY`、`LUMA_API_KEYS` |
| [Runway](https://docs.dev.runwayml.com/api/) | `runway-gen4.5` 支持文字或首帧，`runway-gen4-turbo` 需要首帧，2 至 10 秒 | `RUNWAY_API_SECRET`、`RUNWAY_API_SECRETS` |
| OpenAI 视频兼容协议 | `sora-2`、`sora-2-pro`，4、8 或 12 秒 | `OPENAI_API_KEY`、`OPENAI_API_KEYS` |

[OpenAI 已于 2026 年 9 月 24 日停止提供 Sora API](https://developers.openai.com/api/docs/deprecations/)。默认官方地址拒绝 Sora 下单，也不会因此切到其他付费模型。可用离线回放或在 `OPENAI_BASE_URL` 显式配置可信兼容服务，务必使用该端点自己的密钥。此地址同时影响图像与语音。Luma 和兼容服务的删除请求只能尽力取消，无法保证远端停止或退款。

多密钥可用逗号分隔，也可在 YAML 的 `providers.<name>.api_keys` 设置。新任务轮换，轮询、鉴权下载和取消继续用原密钥。轮询遇到临时错误最多重试三次，并遵守 Retry-After。[六条离线样例](configs/video-dry-run.json)逐条指定了模拟模式，可提交给 `POST /v1/media/batches` 验证。

用 `MUXGATE_API_KEY` 或 `MUXGATE_API_KEYS` 配置管理员密钥。登录后可通过 **+ Project → Replace keys only** 更换项目的整组密钥，不改原预算。也可向 `POST /v1/projects` 传入 `id` 和 `api_keys`。省略两个密钥字段就会保留原有密钥，空数组撤销全部项目密钥。请保护历史数据目录，旧记录可能含有明文凭据。

```sh
base=http://127.0.0.1:8787
auth="Authorization: Bearer $MUXGATE_API_KEY"
curl -fsS -H "$auth" -X POST "$base/v1/admin/freeze"
curl -fsS -H "$auth" "$base/v1/ledger/export?format=csv&project=studio&model=runway-gen4.5&date=2026-12-27" -o costs.csv
curl -fsS -H "$auth" "$base/v1/ledger/export?format=json&from=2026-12-01&to=2026-12-31" -o ledger.json
curl -fsS -H "$auth" "$base/metrics"
curl -fsS -H "$auth" -X POST "$base/v1/admin/unfreeze"
```

- **Freeze submissions** 会让全部七个新生成入口返回 503 和 `service_frozen`，也包括模拟提交。只有管理员可停单或恢复。重启保留状态。已受理任务继续轮询和下载，仍可查进度、读取结果、查预算和对账。已发往上游的请求无法通过停单追回。
- **Export ledger** 支持项目、模型和 UTC 日期。项目密钥只看自己的记录。接口支持含首尾日的 `from`、`to`。受理时的估算支出需再与供应商账单核对。可用[离线 Action](action/README.md)检查导出的 JSON 是否超限。
- **Prometheus** 在配置密钥后要求管理员鉴权。使用 `muxgate_cache_hit_ratio` 看命中率，`muxgate_usd_spent_total` 按项目、模型和供应商拆分，`muxgate_provider_latency_seconds` 提供 p50、p95、p99。预算拦截、排队、未结算预留额、停单和回调失败分别看 `muxgate_budget_rejections_total`、`muxgate_jobs_queued`、`muxgate_reserved_usd`、`muxgate_frozen` 和 `muxgate_webhook_failures_total`。详见 [OpenAPI](docs/openapi.yaml)。

## v0.7.2 2027-01-02 模型目录、LTX-2.5 与商用许可分级（47 模型）

- **Lightricks LTX-2.5 全家桶**：新增 **`ltx-2.5-fast`**（`fal-ai/ltx-2.5/text-to-video/fast`，最长 20s、最高 1440p、原生音画，可配置参考价 `$0.04/s`）、**`ltx-2.5-pro`**（`fal-ai/ltx-2.5/text-to-video/pro`，最长 10s、1080p DFR、原生音画，可配置参考价 `$0.06/s`）及本地 `$0.00` **`comfyui/ltx-2.5`**（最长 20s、原生音画），均标明 `license_tier: open-weights-community`。
- **全量 47 模型商用许可等级（`license_tier`）**：为 `internal/catalog/pricing.yaml` 与 `configs/providers.yaml` 全部 47 款模型补齐准确的 `license_tier`（`commercial-api` / `open-weights-apache2` / `open-weights-community` / `local-demo`），并在 `GET /v1/models`（支持 `?license_tier=` 过滤）、`POST /v1/media/estimate`、CLI（`muxgate catalog --license-tier`、`muxgate estimate`）、10 工具 MCP（`list_media_models` / `estimate_media_cost`）、OpenAPI 3.1、TS SDK 与 `docs/budget-sandbox.html`（许可徽章 + 1440p）全链路透出。
- **阿里 HappyWan（Wan 4.0）45s 旗舰与全主力阵容**：内置 `happywan` / `happywan-prime`、`seedance-2.6` / `flash`、`muse-video-2`（`$0.08/s`）、`magi-2.5`、`magi-2`（`open-weights-apache2`）、`wan-3.0`（`wan3.0-video`）、`kling-4.5`、`minimax-h3`、`vidu-q3`、`luma-ray-3`、`ltx-2`、`comfyui/ltx-2`、`gpt-image-2`、`seedream-5.5`、`nano-banana-3`、`fal-flux-2-pro`。所有内置单价均为可配置参考单价（可在 `pricing.yaml` 覆盖）。
- **退役与老代告警透出**：估算 `sora-2` / `sora-2-pro` 时自动提示 OpenAI 已于 `2026-09-24` 停服并推荐替代模型，同时兼容历史账本与全部旧别名。完整说明见 [`docs/releases/v0.7.2.md`](./docs/releases/v0.7.2.md)。

## v0.7.2 的重试、预算和恢复边界

- 先读 `GET /v1/capabilities` 和 `GET /v1/models?modality=video`，检查路由、配置和单首帧支持。两者不下单，也不代表付费服务已验证。未知路径的预检返回 404。
- `POST /v1/videos` 接受 JSON 或 multipart。可用 `{"model":"mock-video","prompt":"Sunrise","seconds":"4","size":"1280x720"}` 测试。最多传一张 `input_reference` 首帧文件、图片 URL 或本项目资产。立即保存返回的 `id`，轮询 `GET /v1/videos/{id}`，完成后取 `GET /v1/videos/{id}/content`。取消走 `DELETE /v1/media/jobs/{id}`。暂不支持多帧、缩略图和精灵图。
- 图片支持 `response_format` 设为 `b64_json` 或 `url`。图片和视频都要检查 `X-MuxGate-Mode`，包括缓存命中。dry-run、VCR 回放和 mock 供应商均属模拟。
- 用 `MUXGATE_API_KEY` 或 `server.api_key` 开启鉴权。请求使用 Bearer 或 X-API-Key 头，URL 查询参数里的密钥已停用。控制台只在当前页面内存保留密钥，401 后停止轮询和事件订阅。健康检查和已知的 `/assets/` 链接仍可直接读取，请限制服务的网络访问。
- 监控 `muxgate_jobs_queued`、`muxgate_jobs_in_flight` 和 `muxgate_reserved_usd`。同一 WAL 目录只允许一个进程写入，stdio 服务可用 `muxgate mcp --mode dry-run --data-dir .muxgate-mcp` 隔离。
- Compose 仍从源码构建，容器以 UID/GID 65532 运行。升级旧卷前请先备份，再检查该用户是否可写 `/data`，保留备份用于回滚。
- 每笔订单使用独立的 `Idempotency-Key`。同项目同参数的并发重试会拿到同一个任务，换参数复用同键返回 409。
- 每次提交以及切换备用模型前，都会检查请求、批次、项目和全局预算。超限返回 402 或 429，部分成功的批次在明细中标出失败项及 `budget_tripped`。
- 供应商受理后，网关先把远端任务 ID 和目录估价一同写入日志。轮询或下载失败不会再下单。估算费用可能与供应商最终账单有差异，重试前请先核对原任务。
- 每个数据目录只运行一个写入进程。重启时中断的任务会标记为待核对，提交过程中崩溃且无法确认供应商是否受理时，按估价计入预算。
- 文件上限为 32 MiB，超限返回 413。真实、模拟和 VCR 缓存按项目与模式隔离。缓存键升级后旧录像文件名不匹配，离线回放前请显式准备新样本。

### v0.3.0 已有能力

- **一行 `baseURL` 无缝替换的 OpenAI 兼容图像代理（`POST /v1/images/generations`）**：官方 **OpenAI SDK（TS / Python）**、**LangChain**、**Vercel AI SDK** 只需改一行 `baseURL`，即可自动接入 MuxGate 的 **SHA-256 去重缓存**、**Asset Vault 永久镜像**、**多项目硬预算熔断**与 **Prometheus `/metrics`**。
- **完整兼容 OpenAI Images 规范**：支持 `model`（`gpt-image-1`、`dall-e-3`、`dall-e-2`、`fal-flux-pro`、`wan-image-2.5`、`mock-image` 等）、`prompt`、`size`（`1024x1024`/`1792x1024`/`1024x1792`/`512x512`/`auto` 自动解析宽高与宽高比）、`n`（`1..10` 多图生成，按索引确定性落盘至 Vault）、`response_format`（`url` | `b64_json`，两者共享同一份 SHA-256 缓存）、`quality`、`style`、`user`（项目配额兜底），响应头返回 `X-MuxGate-Cache: HIT|MISS`、`X-MuxGate-Job-Id`、`X-MuxGate-Cost-USD`、`X-MuxGate-Saved-USD`。
- **标准 OpenAI 错误格式与 `dry-run` 端到端真 PNG**：参数校验（`400`）、鉴权失败（`401`/`403`）、项目预算超限（`402`/`429`，`type: "insufficient_quota"`）与上游失败（`502`）均返回标准 OpenAI `{ "error": { "message", "type", "param", "code" } }`；`dry-run` 模式零 API Key 即可生成真实可解码 PNG 并完成 Vault 镜像、多项目预算校验与 `b64_json` 返回。
- **Prometheus 代理指标与并发原子写入**：新增 `muxgate_openai_image_requests_total{outcome="hit|miss|error"}` 计数器，并升级 Vault 唯一临时文件原子重命名，全量并发测试通过 `go test -race`。

### v0.2.0 已包含能力

- **批量渲染 & `shot-manifest.json` v1.0 矩阵引擎**：通过 `POST /v1/media/batches` 与 `POST /v1/media/batches/from-manifest` 直接吞吐 `shot-manifest.json` v1.0；支持 `1..16` 受控并发、单批次硬美元熔断 `max_cost_usd`、批内单飞缓存去重与厂商降级，并导出所有 `source_uri` 已自动替换为持久化 `/assets/...` 的成品 manifest！
- **HMAC-SHA256 异步 Webhook 分发与指数退避重试**：支持任务级/批次级/项目级/全局 `webhook_url` + `webhook_secret`，附带 `X-MuxGate-Signature-256: sha256=<hex>` 与 `X-MuxGate-Event`，3 次指数退避重试，并持久化至 `GET /v1/webhooks/deliveries` 账本。
- **多项目多租户隔离、Bearer 鉴权与独立预算配额**：`POST/GET /v1/projects`、`X-MuxGate-Project` 请求头、可选 `Authorization: Bearer <key>`（全局管理 Key 或项目专属 Key），每个项目拥有独立的日/月美元上限与缓存省钱账本。
- **参考资产上传与内容寻址去重**：`POST /v1/assets/upload`（支持 multipart 与 base64）、`GET /v1/assets`、`DELETE /v1/assets/{id}`，统一按 SHA-256 存为 `asset_<sha256>`，引用已上传资产的任务可跨厂商获得 100% 确定性的缓存 Key。
- **实时 SSE 事件流 (`/v1/events`) + 厂商遥测 (`GET /v1/providers/stats`)**：实时推送任务/批次/熔断/Webhook/资产事件；按厂商统计请求数、成功率 %、P50/P95 延迟、花费、节省金额与降级恢复次数。
- **升级 4 标签 2026 广电硬件控制台**：`Jobs & Live SSE`（含项目筛选与实时 SSE 帧流）| `Batch & Manifest`（在线粘贴运行 `shot-manifest.json`）| `Asset Vault`（上传/预览/复制 SHA-256/清理）| `Telemetry & Webhooks`（P50/P95 延迟 + HMAC 投递账本）。
- **OpenAPI 3.1 + 零依赖 TS/Python SDK + 10 个带护栏的原生 MCP 工具**：内置 `/openapi.yaml`、零依赖 `sdk/ts/muxgate.ts` 与 `sdk/python/muxgate.py`，`muxgate mcp` 扩充至 **10 个受控 stdio 工具**。

---

## 一行 `baseURL` 无缝接入 OpenAI 兼容媒体代理

无需改写现有业务代码，只需把 OpenAI SDK / LangChain / Vercel AI SDK 的 `baseURL` 指向 `http://127.0.0.1:8787/v1`：

```ts
// OpenAI TypeScript SDK — 一行替换 baseURL
import OpenAI from "openai";

const openai = new OpenAI({
  baseURL: "http://127.0.0.1:8787/v1",
  apiKey: process.env.MUXGATE_PROJECT_KEY ?? "muxgate",
  defaultHeaders: { "X-MuxGate-Project": "studio-tokyo" },
});

const img = await openai.images.generate({
  model: "gpt-image-1", // 也支持 dall-e-3 / fal-flux-pro / wan-image-2.5 / mock-image
  prompt: "极简拉丝钛金属意式咖啡机，黑曜石台面",
  size: "1792x1024",
  n: 2,
  response_format: "url", // 或 "b64_json"，两者复用同一份 SHA-256 缓存
});
```

```python
# OpenAI Python SDK & LangChain — 一行替换 base_url
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8787/v1", api_key="muxgate")
res = client.images.generate(
    model="dall-e-3",
    prompt="东京雨夜霓虹反射在湿润沥青路面",
    size="1024x1024",
    quality="hd",
    response_format="b64_json",
    user="studio-tokyo",  # 自动映射为多项目预算配额的兜底 project_id
)
```

```ts
// Vercel AI SDK (@ai-sdk/openai)
import { createOpenAI } from "@ai-sdk/openai";
import { experimental_generateImage as generateImage } from "ai";

const muxgate = createOpenAI({
  baseURL: "http://127.0.0.1:8787/v1",
  apiKey: "muxgate",
  headers: { "X-MuxGate-Project": "web-app" },
});
const { image } = await generateImage({
  model: muxgate.image("gpt-image-1"),
  prompt: "广电级控制室控制台特写",
  size: "1024x1024",
});
```

---

## 10 秒极速上手

```bash
# 方式一：Homebrew（macOS / Linux）
brew install xixihhhh/tap/muxgate
muxgate serve --mode dry-run

# 方式二：Scoop（Windows）
scoop bucket add xixihhhh https://github.com/xixihhhh/scoop-bucket
scoop install xixihhhh/muxgate
muxgate serve --mode dry-run

# 方式三：Go 安装（Go 1.24+）
go install github.com/xixihhhh/muxgate/cmd/muxgate@v0.7.2
muxgate catalog
muxgate estimate --model happywan --duration 45 --resolution 1080p --audio --compare
muxgate serve --mode dry-run

# 方式四：Docker Compose 本地源码构建
git clone --branch v0.7.2 https://github.com/xixihhhh/muxgate.git
cd muxgate
docker compose up --build
```

浏览器打开 **`http://127.0.0.1:8787/`** 即可体验 4 标签广电级控制台（OpenAPI 3.1 位于 `/openapi.yaml`）。

### 一键实测 `shot-manifest.json` 批量矩阵与参考资产上传

```bash
# 直接提交 shot-manifest.json v1.0（4 并发 + 硬预算 $8.00 + 重复分镜 0 元命中缓存）
curl -s -X POST "http://127.0.0.1:8787/v1/media/batches/from-manifest?model=seedance-2.5&resolution=1080p&audio=true&concurrency=4&max_cost_usd=8&wait=true" \
  -H "Content-Type: application/json" \
  -H "X-MuxGate-Project: studio-tokyo" \
  -d '{
    "schema_version":"1.0",
    "source_tool":"clipforge",
    "title":"东京雨夜发布短片",
    "fps":30,"aspect_ratio":"16:9",
    "shots":[
      {"id":"shot-001","title":"开场","source_uri":"","source_in_s":0,"source_out_s":5,"timeline_in_s":0,"timeline_out_s":5,"prompt":"东京雨夜霓虹反射在湿润沥青路面"},
      {"id":"shot-002","title":"重现","source_uri":"","source_in_s":0,"source_out_s":5,"timeline_in_s":5,"timeline_out_s":10,"prompt":"东京雨夜霓虹反射在湿润沥青路面"}
    ]
  }'

# 上传参考图（自动按 SHA-256 存为 asset_<sha256> 并去重）
curl -s -X POST http://127.0.0.1:8787/v1/assets/upload -F "file=@hero.png"

# 订阅实时 SSE 事件流 & 查询各厂商 P50/P95 延迟遥测
curl -N http://127.0.0.1:8787/v1/events
curl -s http://127.0.0.1:8787/v1/providers/stats
```

---

## 零依赖 TypeScript / Python SDK

- **TypeScript (`sdk/ts/muxgate.ts`)**：基于标准 Fetch + Web Crypto（零依赖，支持 Node 20+/24+、Deno、Bun、浏览器），含 `streamEvents()` 与 `verifyWebhookSignature()`。
- **Python (`sdk/python/muxgate.py`)**：纯 Python 3.9+ 标准库实现（零第三方依赖），含 `iter_events()`、`submit_manifest_batch()`、`upload_asset()` 与 `verify_webhook_signature()`。

---

## 内置原生 MCP Server

同一个 `muxgate` 二进制直接内置 JSON-RPC 2.0 stdio MCP 服务，Claude Code / Codex / Cursor 开箱即用，无需装 Node 或 Python：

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

一键安装 Agent Skill / 插件：

```bash
npx skills add xixihhhh/muxgate
# 或在 Claude Code 中：
/plugin marketplace add xixihhhh/muxgate
```

提供 **10 个带预算护栏的 MCP 工具**：
- `estimate_media_cost` — 调用前美元预估与多厂商比价
- `list_media_models` — 查看模型目录、单价、音频支持与就绪状态
- `generate_media` — 生成视频/图像/音频（**强制必填 `max_cost_usd` 上限**，支持项目隔离与 `asset_<sha256>` 引用）
- `get_media_job` — 查询任务进度、降级轨迹与本地资产路径
- `get_budget_status` — 查看全局或指定项目的花费、剩余额度与缓存累计省钱
- `search_cached_assets` — 检索本地已缓存资产，零成本直接复用
- `submit_media_batch` — 提交批量任务或 `shot-manifest.json` v1.0（**强制必填 `max_cost_usd` 批次硬熔断**）
- `get_batch_status` — 查询批次进度（`completed/failed/cached/saved_usd`）并获取已解析的 `shot-manifest.json`
- `list_provider_telemetry` — 查看各厂商请求数、成功率 %、P50/P95 延迟与降级恢复统计
- `list_vault_assets` — 浏览 Asset Vault 中的上传参考资产（`asset_<sha256>`）与生成成品资产

---

## Open AI Video Suite 开源视频工具矩阵

MuxGate 是 [`xixihhhh`](https://github.com/xixihhhh) 开源 AI 视频生产矩阵的统一底层多模态网关，原生互通 `shot-manifest.json` v1.0：

- **[ClipForge](https://github.com/xixihhhh/clipforge)** — 开源 AI 电商与带货短视频工厂
- **[HotClip](https://github.com/xixihhhh/hotclip)** — 本地优先开源 Opus Clip 替代品
- **[Dramake](https://github.com/xixihhhh/ai-short-drama-skill)** — 面向 Coding Agents 的 AI 短剧导演 Skill
- **[CutBridge](https://github.com/xixihhhh/cutbridge)** — 跨软件 NLE 时间线通用转换桥（剪映 ↔ 达芬奇 ↔ Premiere ↔ OTIO ↔ `shot-manifest.json`）

---

## 开源协议

MIT © 2026 [xixihhhh](https://github.com/xixihhhh)
