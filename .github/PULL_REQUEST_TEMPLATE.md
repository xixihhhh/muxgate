## Summary

<!-- Describe what this PR changes and why. -->

## Type of Change

- [ ] Bug fix
- [ ] New feature / middleware improvement
- [ ] New model in `internal/catalog/pricing.yaml`
- [ ] New provider adapter in `internal/provider/`
- [ ] Documentation / Dashboard / Landing site

## Verification Checklist

- [ ] `go vet ./...` passes with zero issues
- [ ] `go test -race -v ./...` passes with zero external paid API calls
- [ ] `CGO_ENABLED=0` static build succeeds
- [ ] Updated `README.md` / `README.zh-CN.md` if CLI flags, endpoints, or models changed
