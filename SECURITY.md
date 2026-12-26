# Security Policy

## Supported Versions

| Version | Supported |
| ------- | --------- |
| `0.1.x` | Yes       |

## Reporting a Vulnerability

Please **do not** open public GitHub Issues for suspected security vulnerabilities (such as API key leakage, SSRF in asset mirroring/webhooks, path traversal in `/assets/{id}`, or budget circuit-breaker bypasses).

Instead, report privately via **GitHub Security Advisories**:
- Go to `https://github.com/xixihhhh/muxgate/security/advisories/new`

Include:
1. Affected version (`muxgate version`) and deployment mode (`live` / `vcr` / `dry-run`)
2. Minimal reproduction steps or Go test case
3. Potential impact

We aim to acknowledge reports within 48 hours and publish a fix release promptly.

## Security Hardening Recommendations

- Bind `muxgate serve` to `127.0.0.1:8787` (default) when running locally.
- When exposing MuxGate over a network, always set `MUXGATE_API_KEY` and place it behind TLS.
- Keep `MUXGATE_BUDGET_DAILY_USD` and `MUXGATE_BUDGET_PER_JOB_USD` strictly bounded when connecting autonomous AI agents via `muxgate mcp`.
- Never commit live `muxgate.yaml` files containing real provider API keys; prefer environment variables.
