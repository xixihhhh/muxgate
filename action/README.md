# Local ledger check

Supply a trusted, workspace-relative JSON export from `GET /v1/ledger/export?format=json` and a USD limit. Pin a reviewed action commit when running on untrusted changes. The check only reads the supplied ledger, reports an aggregate and emits a status. No gateway token, provider credentials or media files are needed.

```yaml
permissions:
  contents: read
steps:
  - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1
    with:
      persist-credentials: false
  - uses: xixihhhh/muxgate@v0.7.2
    with:
      input: audit/ledger.json
      max-usd: '50.00'
```

The limit is inclusive. Empty exports are unverified. Repeated job IDs, invalid values, files over 16 MiB, symbolic links and paths outside the checkout fail closed. The result covers the supplied snapshot and filters only. An editable file cannot establish completeness or authorize spending. Keep server-side caps enabled.
