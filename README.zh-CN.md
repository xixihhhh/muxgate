<p align="center">
  <a href="https://xixihhhh.github.io/muxgate/">
    <img src="./docs/assets/social-preview.png" alt="MuxGate — 开源异步多模态媒体网关" width="100%" />
  </a>
</p>

<p align="center">
  <strong>专为 AI 视频、图像与音频模型打造的开源单二进制网关：内容寻址去重缓存 + 资产自动转存 + 美元硬熔断 + 离线 VCR 录制回放 + 原生 MCP。</strong>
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
  <a href="https://xixihhhh.github.io/muxgate/"><strong>官网与实时省钱计算器</strong></a>
  &nbsp;·&nbsp;
  <a href="./README.md"><strong>English</strong></a>
  &nbsp;·&nbsp;
  <a href="#10-秒极速上手">快速开始</a>
  &nbsp;·&nbsp;
  <a href="#内置原生-mcp-server">MCP 接入</a>
  &nbsp;·&nbsp;
  <a href="#内置-10-大厂商适配器">模型支持</a>
</p>

---

## 为什么需要 MuxGate？

市面上的 LLM 网关（`LiteLLM`、`New-API`）主要面向同步文本流，而 **单次调用动辄 $0.5–$4 的异步 AI 视频/图像/音频管线** 一直面临五个高成本痛点：

1. **重试导致重复扣费**：分镜重跑、Agent 重试或流程中断后重来，相同参数被厂商反复计费。
2. **厂商临时 CDN 链接快速过期**：视频生成链接往往几小时后就返回 `403`/`404`，直接把剪辑时间线和业务数据库搞坏。
3. **异步轮询与鉴权协议碎片化**：火山引擎 Ark（Seedance）、可灵 HS256 JWT、阿里百炼 DashScope（Wan）、MiniMax、Gemini Veo、Fal、Replicate、OpenAI、本地 ComfyUI 各玩各的。
4. **开发与 CI 测试疯狂烧真钱**：没有离线 VCR 录播与零成本合成视频/图片/音频 `dry-run` 模式，跑一次端到端测试就烧掉几美元。
5. **Agent 死循环失控账单**：自主 Coding Agent 一旦进入重试循环，十几分钟就能刷爆 API 额度。

**MuxGate 用一个 ~8 MB 的纯 Go 静态二进制（`CGO_ENABLED=0`，零外部数据库，零 Node/Python 依赖）彻底解决以上全部问题。**

<p align="center">
  <img src="./docs/assets/dashboard.png" alt="MuxGate 内置 Web 控制台" width="100%" />
</p>

---

## 与现有方案对比

| 核心能力 | **MuxGate** | LiteLLM | New-API / One-API | 原生厂商 SDK |
| :--- | :---: | :---: | :---: | :---: |
| 单静态二进制（~8 MB，零外部数据库） | **支持** | 需 Python + DB | 需 MySQL/PG | 无 |
| 统一异步任务状态机（`queued→running→mirroring→succeeded`） | **支持** | 部分 | 不支持 | 各自实现 |
| **SHA-256 内容寻址去重缓存 + `saved_usd` 省钱账本** | **支持 (<5ms)** | 仅文本 Redis | 不支持 | 不支持 |
| **资产自动转存 Vault（本地 + 纯 Go S3/R2/MinIO SigV4）** | **支持** | 不支持 | 不支持 | 不支持 |
| **VCR 离线录播 & 真实可播放 MP4/PNG/WAV Dry-Run** | **支持** | 不支持 | 不支持 | 不支持 |
| **硬美元预算熔断（日/月/单任务/`max_cost_usd`）** | **支持 (HTTP 402)** | 软限流 | 仅用户额度 | 不支持 |
| **跨厂商顺序降级链**（`seedance → kling → wan → comfyui`） | **支持** | 文本模型 | 渠道重试 | 手写 |
| **内置原生 Stdio MCP Server（`muxgate mcp`）** | **支持 (6 个工具)** | 需另装 | 不支持 | 不支持 |
| 内置暗黑控制台（`go:embed`）+ Prometheus `/metrics` | **支持** | 独立部署 | 支持 | 无 |

---

## 10 秒极速上手

### 1. 零 Key 启动 `dry-run` 模式与内置控制台

从 [**GitHub Releases**](https://github.com/xixihhhh/muxgate/releases/latest) 下载对应平台二进制，或用 Go / Docker 直接运行：

```bash
# 方式一：Go 安装（Go 1.24+）
go install github.com/xixihhhh/muxgate/cmd/muxgate@latest
muxgate serve --mode dry-run

# 方式二：Docker（<15MB scratch 镜像）
docker run --rm -p 8787:8787 -e MUXGATE_MODE=dry-run ghcr.io/xixihhhh/muxgate:latest
```

浏览器打开 **`http://127.0.0.1:8787/`** 即可看到实时花费、缓存节省金额、预算水位条、任务队列与内嵌视频/图片/音频预览。

### 2. 两条命令实测「内容寻址缓存命中 + 自动记录省钱账本」

```bash
# 第 1 次请求（缓存未命中 -> 生成可播放 MP4 并镜像到 /assets/<id>）
curl -s http://127.0.0.1:8787/v1/media/jobs \
  -H "Content-Type: application/json" \
  -d '{"model":"seedance-2.5","prompt":"东京雨夜霓虹反射在湿润沥青路面，变形宽银幕眩光","duration_sec":5,"resolution":"1080p","audio":true}'

# 第 2 次相同请求（<5ms 直接命中缓存，cost_usd = 0，saved_usd 自动 +$0.87！）
curl -s http://127.0.0.1:8787/v1/media/jobs \
  -H "Content-Type: application/json" \
  -d '{"model":"seedance-2.5","prompt":"东京雨夜霓虹反射在湿润沥青路面，变形宽银幕眩光","duration_sec":5,"resolution":"1080p","audio":true}'

# 跨厂商实时价格对比估算
muxgate estimate --model seedance-2.5 --duration 5 --resolution 1080p --audio --compare
```

### 3. 切换生产 `live` 或 `vcr` 录播模式

```bash
export ARK_API_KEY="你的火山引擎 Ark Key"
export KLING_ACCESS_KEY="你的可灵 AK"
export KLING_SECRET_KEY="你的可灵 SK"
export DASHSCOPE_API_KEY="你的阿里百炼 Key"
export MUXGATE_BUDGET_DAILY_USD=50
export MUXGATE_BUDGET_PER_JOB_USD=5

# 生产模式（带美元硬熔断与自动降级链）
muxgate serve --mode live

# VCR 录制回放模式（首次录制 JSON 磁带，CI 里 0 元离线回放）
muxgate serve --mode vcr
```

---

## 内置 10 大厂商适配器

全部采用纯 Go 标准库实现，零额外 SDK 体积，支持在 [`internal/catalog/pricing.yaml`](./internal/catalog/pricing.yaml) 中 **15 行声明式新增模型**（社区 PR 极友好）：

| 适配器 | 模态 | 内置模型 | 鉴权环境变量 |
| :--- | :--- | :--- | :--- |
| **`seedance`** | 视频 | `seedance-2.5`、`seedance-2.0`（火山引擎 Ark） | `ARK_API_KEY` |
| **`kling`** | 视频 | `kling-3.0`、`kling-2.6`（内置纯 Go HS256 JWT） | `KLING_ACCESS_KEY`, `KLING_SECRET_KEY` |
| **`wan`** | 视频 / 图像 | `wan-3.0`、`wan-2.6`、`wan-image-2.5`（阿里百炼） | `DASHSCOPE_API_KEY` |
| **`minimax`** | 视频 / 音频 | `minimax-hailuo-2`、`minimax-speech-2.5` | `MINIMAX_API_KEY` |
| **`veo`** | 视频 | `veo-3.1`（Google Gemini 长轮询） | `GEMINI_API_KEY` |
| **`fal`** | 视频 / 图像 | `fal-kling-v3`、`fal-flux-pro` | `FAL_KEY` |
| **`replicate`** | 视频 | `replicate-wan-2.5` | `REPLICATE_API_TOKEN` |
| **`openai`** | 图像 / 语音 | `gpt-image-1`、`openai-tts-1`（支持 `OPENAI_BASE_URL` 对接本地 Kokoro/CosyVoice） | `OPENAI_API_KEY` |
| **`comfyui`** | 视频 / 图像 | `comfyui/wan2.1`、`comfyui/flux-dev`（本地工作流注入，0 API 费用） | 无需 Key（`COMFYUI_URL`） |
| **`mock`** | 视频 / 图像 / 音频 | `mock-video`、`mock-image`、`mock-audio` | 无需 Key（内置演示） |

---

## 内置原生 MCP Server

同一个 `muxgate` 二进制直接内置 JSON-RPC 2.0 stdio MCP 服务，Claude Code / Codex / Cursor 开箱即用，无需装 Node 或 Python：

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

一键安装 Agent Skill / 插件：

```bash
npx skills add xixihhhh/muxgate
# 或在 Claude Code 中：
/plugin marketplace add xixihhhh/muxgate
```

提供 **6 个带预算护栏的 MCP 工具**：
- `estimate_media_cost` — 调用前美元预估与多厂商比价
- `list_media_models` — 查看模型目录、单价、音频支持与就绪状态
- `generate_media` — 生成视频/图像/音频（**强制必填 `max_cost_usd` 上限**，自动走去重缓存与自动转存）
- `get_media_job` — 查询任务进度、重试降级轨迹与本地资产路径
- `get_budget_status` — 查看今日/本月花费、剩余额度与缓存累计省下的美元
- `search_cached_assets` — 检索本地已缓存资产，零成本直接复用

---

## Open AI Video Suite 开源视频工具矩阵

MuxGate 是 [`xixihhhh`](https://github.com/xixihhhh) 开源 AI 视频生产矩阵的统一底层多模态网关，可与以下项目无缝联动：

- **[ClipForge](https://github.com/xixihhhh/clipforge)** — 开源 AI 电商与带货短视频工厂（商品锁定图生视频、动效卡、变体矩阵、剪映草稿）
- **[HotClip](https://github.com/xixihhhh/hotclip)** — 本地优先开源 Opus Clip 替代品（高光提取、9:16 自动构图、FCPXML / 剪映导出）
- **[Dramake](https://github.com/xixihhhh/ai-short-drama-skill)** — 面向 Coding Agents 的 AI 短剧导演 Skill（分镜编排、角色设定集、四关质检）

---

## 开源协议

MIT © 2026 [xixihhhh](https://github.com/xixihhhh)
