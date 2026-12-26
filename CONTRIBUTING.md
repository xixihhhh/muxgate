# Contributing to MuxGate

Thank you for helping make open-source AI video, image, and audio infrastructure faster, cheaper, and more reliable!

## Quick Dev Setup

Requirements: **Go 1.24+** (zero CGO, zero Node/Python build dependencies).

```bash
git clone https://github.com/xixihhhh/muxgate.git
cd muxgate
go test -race -v ./...
go run ./cmd/muxgate serve --mode dry-run
```

## Adding a New Model (15-Line PR!)

Most new models from existing providers (Seedance, Kling, Wan, MiniMax, Veo, Fal, Replicate, OpenAI, ComfyUI) require **zero Go code**:

1. Edit `internal/catalog/pricing.yaml` and add a declarative entry (`id`, `provider`, `upstream_model`, `modality`, `unit`, `unit_price_usd`, multipliers, aliases).
2. Run `go test -race ./...` to verify schema parsing and estimation math.
3. Open a Pull Request describing the official model ID and pricing source!

## Adding a New Provider Adapter

1. Implement the `provider.Provider` interface in `internal/provider/<vendor>.go` (`Name`, `Configured`, `Health`, `Submit`, `Poll`, `Cancel`).
2. Register it in `provider.NewRegistry` (`internal/provider/provider.go`) and add default config + env vars in `internal/config/config.go`.
3. Add an `httptest.Server` unit test in `internal/provider/provider_test.go` — **never call real paid APIs in tests**.
4. Ensure `go vet ./...` and `go test -race ./...` pass cleanly.

## Code Standards

- Keep dependencies minimal and pure-Go (`CGO_ENABLED=0` cross-compilation must always work).
- Keep `muxgate mcp` stdio strictly clean (logs to `stderr`, JSON-RPC 2.0 only on `stdout`).
- Include tests for every bug fix, adapter, or middleware change.
