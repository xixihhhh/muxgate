package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xixihhhh/muxgate/internal/media"
)

func TestCatalogEstimateAndComparison(t *testing.T) {
	cat, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if len(cat.List("")) < 15 {
		t.Fatalf("expected at least 15 built-in models, got %d", len(cat.List("")))
	}

	// Alias resolution
	spec, ok := cat.Resolve("seedance")
	if !ok || spec.ID != "seedance-2.5" {
		t.Fatalf("expected alias seedance -> seedance-2.5, got %+v %v", spec, ok)
	}

	// 5s * $0.08 * 1.5 (1080p) * 1.45 (audio) = $0.87
	est, err := cat.Estimate(media.EstimateRequest{
		Model:       "seedance-2.5",
		DurationSec: 5,
		Resolution:  "1080p",
		Audio:       true,
		Compare:     true,
	}, nil)
	if err != nil {
		t.Fatalf("Estimate: %v", err)
	}
	if est.Primary.EstimatedUSD != 0.87 {
		t.Fatalf("expected $0.87, got $%.4f (%s)", est.Primary.EstimatedUSD, est.Primary.Breakdown)
	}
	if len(est.Comparisons) < 5 {
		t.Fatalf("expected video comparisons, got %d", len(est.Comparisons))
	}
	// Comparisons must be sorted cheapest-first (comfyui/wan2.1 at $0.00 first)
	if est.Comparisons[0].EstimatedUSD != 0 {
		t.Fatalf("expected local $0.00 model first, got %+v", est.Comparisons[0])
	}
}

func TestCatalogOverride(t *testing.T) {
	dir := t.TempDir()
	customPath := filepath.Join(dir, "custom.yaml")
	err := os.WriteFile(customPath, []byte(`
models:
  - id: seedance-2.5
    provider: seedance
    upstream_model: custom-seedance
    display_name: Custom Seedance
    modality: video
    unit: second
    unit_price_usd: 0.20
  - id: custom-studio-v1
    provider: comfyui
    modality: video
    unit: job
    unit_price_usd: 0.0
    local: true
`), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := LoadWithOverride(customPath)
	if err != nil {
		t.Fatal(err)
	}
	sp, ok := cat.Resolve("seedance-2.5")
	if !ok || sp.UnitPriceUSD != 0.20 {
		t.Fatalf("expected overridden price 0.20, got %+v", sp)
	}
	if _, ok := cat.Resolve("custom-studio-v1"); !ok {
		t.Fatalf("expected new custom model to be registered")
	}
}
