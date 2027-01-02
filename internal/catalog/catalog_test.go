package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xixihhhh/muxgate/internal/media"
)

func TestCatalogEstimateAndComparison(t *testing.T) {
	cat, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if cat.Version != "2027-01-02" {
		t.Fatalf("expected catalog version 2027-01-02, got %q", cat.Version)
	}
	if len(cat.List("")) != 47 {
		t.Fatalf("expected 47 built-in models, got %d", len(cat.List("")))
	}
	validTiers := map[string]bool{
		LicenseCommercialAPI:        true,
		LicenseOpenWeightsApache2:   true,
		LicenseOpenWeightsCommunity: true,
		LicenseLocalDemo:            true,
	}
	for _, sp := range cat.List("") {
		if !validTiers[sp.LicenseTier] {
			t.Fatalf("model %q has missing or invalid license_tier %q", sp.ID, sp.LicenseTier)
		}
	}

	// Flagship alias resolution
	spec, ok := cat.Resolve("seedance")
	if !ok || spec.ID != "seedance-2.6" {
		t.Fatalf("expected alias seedance -> seedance-2.6, got %+v %v", spec, ok)
	}
	// Backwards-compatible alias for seedance-2.5
	spec25, ok := cat.Resolve("doubao-seedance-2.5")
	if !ok || spec25.ID != "seedance-2.5" {
		t.Fatalf("expected alias doubao-seedance-2.5 -> seedance-2.5, got %+v %v", spec25, ok)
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
	if est.Status != StatusActive || est.Warning != "" {
		t.Fatalf("expected active status and no warning for seedance-2.5, got status=%q warning=%q", est.Status, est.Warning)
	}
	if len(est.Comparisons) < 15 {
		t.Fatalf("expected video comparisons, got %d", len(est.Comparisons))
	}
	// Comparisons must be sorted cheapest-first (local $0.00 models first)
	if est.Comparisons[0].EstimatedUSD != 0 || !est.Comparisons[0].Local {
		t.Fatalf("expected local $0.00 model first, got %+v", est.Comparisons[0])
	}
}

func TestCatalog20261231LineupAndLifecycleMetadata(t *testing.T) {
	cat, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}

	// Critical upstream_model fix: wan-3.0 -> wan3.0-video (max 30s) & wan-3.0-prime -> wan3.0-video-prime
	wan3, ok := cat.Resolve("wan-3.0")
	if !ok || wan3.UpstreamModel != "wan3.0-video" || wan3.MaxDurationSec != 30 || wan3.Status != StatusActive {
		t.Fatalf("unexpected wan-3.0 spec: %+v", wan3)
	}
	wan3Prime, ok := cat.Resolve("wan-3.0-prime")
	if !ok || wan3Prime.UpstreamModel != "wan3.0-video-prime" || wan3Prime.MaxDurationSec != 30 || wan3Prime.Status != StatusActive {
		t.Fatalf("unexpected wan-3.0-prime spec: %+v", wan3Prime)
	}

	// Verify all new 2026-12-31 frontline video & image models + aliases
	expected := []struct {
		query    string
		id       string
		provider string
		upstream string
		modality media.Modality
		status   string
	}{
		{"seedance-2.6", "seedance-2.6", "seedance", "doubao-seedance-2-6-261215", media.ModalityVideo, StatusActive},
		{"doubao-seedance-2.6", "seedance-2.6", "seedance", "doubao-seedance-2-6-261215", media.ModalityVideo, StatusActive},
		{"bytedance/seedance-2.6", "seedance-2.6", "seedance", "doubao-seedance-2-6-261215", media.ModalityVideo, StatusActive},
		{"seedance", "seedance-2.6", "seedance", "doubao-seedance-2-6-261215", media.ModalityVideo, StatusActive},
		{"seedance-2.6-flash", "seedance-2.6-flash", "seedance", "doubao-seedance-2-6-flash-261215", media.ModalityVideo, StatusActive},
		{"happywan", "happywan", "wan", "happywan", media.ModalityVideo, StatusActive},
		{"alibaba/happywan", "happywan", "wan", "happywan", media.ModalityVideo, StatusActive},
		{"alibaba/happy-wan/text-to-video", "happywan", "wan", "happywan", media.ModalityVideo, StatusActive},
		{"wan-4.0", "happywan", "wan", "happywan", media.ModalityVideo, StatusActive},
		{"wan4.0", "happywan", "wan", "happywan", media.ModalityVideo, StatusActive},
		{"happywan-prime", "happywan-prime", "wan", "happywan-prime", media.ModalityVideo, StatusActive},
		{"alibaba/happywan-prime", "happywan-prime", "wan", "happywan-prime", media.ModalityVideo, StatusActive},
		{"happywan-prime-us", "happywan-prime", "wan", "happywan-prime", media.ModalityVideo, StatusActive},
		{"magi-2.5", "magi-2.5", "fal", "sand-ai/magi-2.5/text-to-video", media.ModalityVideo, StatusActive},
		{"sand-ai/magi-2.5", "magi-2.5", "fal", "sand-ai/magi-2.5/text-to-video", media.ModalityVideo, StatusActive},
		{"fal/magi-2.5", "magi-2.5", "fal", "sand-ai/magi-2.5/text-to-video", media.ModalityVideo, StatusActive},
		{"magi2.5", "magi-2.5", "fal", "sand-ai/magi-2.5/text-to-video", media.ModalityVideo, StatusActive},
		{"magi-2", "magi-2", "fal", "sand-ai/magi-2/text-to-video", media.ModalityVideo, StatusActive},
		{"sand-ai/magi-2", "magi-2", "fal", "sand-ai/magi-2/text-to-video", media.ModalityVideo, StatusActive},
		{"fal/magi-2", "magi-2", "fal", "sand-ai/magi-2/text-to-video", media.ModalityVideo, StatusActive},
		{"muse-video-2", "muse-video-2", "fal", "meta/muse-video-2/text-to-video", media.ModalityVideo, StatusActive},
		{"meta/muse-video-2", "muse-video-2", "fal", "meta/muse-video-2/text-to-video", media.ModalityVideo, StatusActive},
		{"muse-2", "muse-video-2", "fal", "meta/muse-video-2/text-to-video", media.ModalityVideo, StatusActive},
		{"muse-video-2.0", "muse-video-2", "fal", "meta/muse-video-2/text-to-video", media.ModalityVideo, StatusActive},
		{"kling-4.5", "kling-4.5", "kling", "kling-4.5-preview", media.ModalityVideo, StatusActive},
		{"kling-v4.5", "kling-4.5", "kling", "kling-4.5-preview", media.ModalityVideo, StatusActive},
		{"minimax-h3", "minimax-h3", "minimax", "MiniMax-H3", media.ModalityVideo, StatusActive},
		{"minimax/h3", "minimax-h3", "minimax", "MiniMax-H3", media.ModalityVideo, StatusActive},
		{"hailuo-3", "minimax-h3", "minimax", "MiniMax-H3", media.ModalityVideo, StatusActive},
		{"vidu-q3", "vidu-q3", "fal", "fal-ai/vidu/q3/text-to-video", media.ModalityVideo, StatusActive},
		{"luma-ray-3", "luma-ray-3", "luma", "ray-3", media.ModalityVideo, StatusActive},
		{"ltx-2.5-fast", "ltx-2.5-fast", "fal", "fal-ai/ltx-2.5/text-to-video/fast", media.ModalityVideo, StatusActive},
		{"ltx-2.5", "ltx-2.5-fast", "fal", "fal-ai/ltx-2.5/text-to-video/fast", media.ModalityVideo, StatusActive},
		{"lightricks/ltx-2.5-fast", "ltx-2.5-fast", "fal", "fal-ai/ltx-2.5/text-to-video/fast", media.ModalityVideo, StatusActive},
		{"ltx-2.5-pro", "ltx-2.5-pro", "fal", "fal-ai/ltx-2.5/text-to-video/pro", media.ModalityVideo, StatusActive},
		{"lightricks/ltx-2.5-pro", "ltx-2.5-pro", "fal", "fal-ai/ltx-2.5/text-to-video/pro", media.ModalityVideo, StatusActive},
		{"comfyui/ltx-2.5", "comfyui/ltx-2.5", "comfyui", "ltx25_local_workflow", media.ModalityVideo, StatusActive},
		{"local-ltx-2.5", "comfyui/ltx-2.5", "comfyui", "ltx25_local_workflow", media.ModalityVideo, StatusActive},
		{"ltx-2", "ltx-2", "fal", "fal-ai/ltx-2/text-to-video/fast", media.ModalityVideo, StatusActive},
		{"comfyui/ltx-2", "comfyui/ltx-2", "comfyui", "ltx2_local_workflow", media.ModalityVideo, StatusActive},
		{"gpt-image-2", "gpt-image-2", "openai", "gpt-image-2", media.ModalityImage, StatusActive},
		{"seedream-5.5", "seedream-5.5", "seedance", "seedream-5-5", media.ModalityImage, StatusActive},
		{"nano-banana-3", "nano-banana-3", "veo", "gemini-nano-banana-3", media.ModalityImage, StatusActive},
		{"fal-flux-2-pro", "fal-flux-2-pro", "fal", "fal-ai/flux-2-pro", media.ModalityImage, StatusActive},
	}
	for _, tc := range expected {
		sp, ok := cat.Resolve(tc.query)
		if !ok {
			t.Fatalf("failed to resolve %q", tc.query)
		}
		if sp.ID != tc.id || sp.Provider != tc.provider || sp.UpstreamModel != tc.upstream || sp.Modality != tc.modality || sp.Status != tc.status || sp.AsOf != "2027-01-02" {
			t.Fatalf("mismatch for %q: got %+v", tc.query, sp)
		}
	}

	// Lightricks LTX-2.5 Fast (1440p/20s), Pro (1080p/10s), ComfyUI local ($0) + license_tier coverage
	ltxFast, _ := cat.Resolve("ltx-2.5-fast")
	if ltxFast.MaxDurationSec != 20 || !ltxFast.SupportsAudio || ltxFast.LicenseTier != LicenseOpenWeightsCommunity || ltxFast.ResolutionMultipliers["1440p"] != 1.65 {
		t.Fatalf("unexpected ltx-2.5-fast spec: %+v", ltxFast)
	}
	// 10s * $0.04 * 1.65 (1440p) = $0.66
	ltxFastEst, err := cat.Estimate(media.EstimateRequest{Model: "ltx-2.5-fast", DurationSec: 10, Resolution: "1440p", Audio: true}, nil)
	if err != nil || ltxFastEst.Primary.EstimatedUSD != 0.66 || ltxFastEst.LicenseTier != LicenseOpenWeightsCommunity || ltxFastEst.Primary.LicenseTier != LicenseOpenWeightsCommunity {
		t.Fatalf("unexpected ltx-2.5-fast 1440p estimate: %+v err=%v", ltxFastEst, err)
	}
	ltxPro, _ := cat.Resolve("ltx-2.5-pro")
	if ltxPro.MaxDurationSec != 10 || !ltxPro.SupportsAudio || ltxPro.LicenseTier != LicenseOpenWeightsCommunity {
		t.Fatalf("unexpected ltx-2.5-pro spec: %+v", ltxPro)
	}
	// 8s * $0.06 * 1.35 (1080p) = $0.648
	ltxProEst, err := cat.Estimate(media.EstimateRequest{Model: "ltx-2.5-pro", DurationSec: 8, Resolution: "1080p", Audio: true}, nil)
	if err != nil || ltxProEst.Primary.EstimatedUSD != 0.648 || ltxProEst.Primary.LicenseTier != LicenseOpenWeightsCommunity {
		t.Fatalf("unexpected ltx-2.5-pro 1080p estimate: %+v err=%v", ltxProEst, err)
	}
	localLTX25, _ := cat.Resolve("comfyui/ltx-2.5")
	if !localLTX25.Local || localLTX25.UnitPriceUSD != 0 || localLTX25.MaxDurationSec != 20 || !localLTX25.SupportsAudio || localLTX25.LicenseTier != LicenseOpenWeightsCommunity {
		t.Fatalf("unexpected comfyui/ltx-2.5 spec: %+v", localLTX25)
	}
	// Check Apache-2.0, commercial-api, and local-demo license tiers
	if sp, _ := cat.Resolve("magi-2"); sp.LicenseTier != LicenseOpenWeightsApache2 {
		t.Fatalf("expected magi-2 open-weights-apache2, got %q", sp.LicenseTier)
	}
	if sp, _ := cat.Resolve("comfyui/wan2.1"); sp.LicenseTier != LicenseOpenWeightsApache2 {
		t.Fatalf("expected comfyui/wan2.1 open-weights-apache2, got %q", sp.LicenseTier)
	}
	if sp, _ := cat.Resolve("happywan"); sp.LicenseTier != LicenseCommercialAPI {
		t.Fatalf("expected happywan commercial-api, got %q", sp.LicenseTier)
	}
	if sp, _ := cat.Resolve("mock-video"); sp.LicenseTier != LicenseLocalDemo {
		t.Fatalf("expected mock-video local-demo, got %q", sp.LicenseTier)
	}

	// HappyWan (Wan 4.0) 45s flagship & Prime: slightly above wan-3.0 (~5-10%) and 45s long-take estimation
	hw, _ := cat.Resolve("happywan")
	hwPrime, _ := cat.Resolve("happywan-prime")
	if hw.MaxDurationSec != 45 || hw.DefaultDurationSec != 10 || !hw.SupportsAudio || hw.UnitPriceUSD <= wan3.UnitPriceUSD || hw.UnitPriceUSD > wan3.UnitPriceUSD*1.12 {
		t.Fatalf("unexpected happywan spec: %+v (wan-3.0=$%.4f)", hw, wan3.UnitPriceUSD)
	}
	if hwPrime.MaxDurationSec != 45 || !hwPrime.SupportsAudio || hwPrime.UnitPriceUSD <= hw.UnitPriceUSD {
		t.Fatalf("unexpected happywan-prime spec: %+v", hwPrime)
	}
	// 45s * $0.06 * 1.45 (1080p) * 1.25 (audio) = $4.8938
	hwEst, err := cat.Estimate(media.EstimateRequest{Model: "wan-4.0", DurationSec: 45, Resolution: "1080p", Audio: true}, nil)
	if err != nil || hwEst.Primary.Model != "happywan" || hwEst.Primary.EstimatedUSD != 4.8938 || hwEst.Status != StatusActive {
		t.Fatalf("unexpected happywan 45s estimate: %+v err=%v", hwEst, err)
	}
	// 45s * $0.095 * 1.00 (720p) * 1.25 (audio) = $5.3438
	hwPrimeEst, err := cat.Estimate(media.EstimateRequest{Model: "happywan-prime", DurationSec: 45, Resolution: "720p", Audio: true}, nil)
	if err != nil || hwPrimeEst.Primary.Model != "happywan-prime" || hwPrimeEst.Primary.EstimatedUSD != 5.3438 || hwPrimeEst.Status != StatusActive {
		t.Fatalf("unexpected happywan-prime 45s estimate: %+v err=%v", hwPrimeEst, err)
	}

	// MAGI-2.5 reference price must sit above MAGI-2 720p base rate
	magi2, _ := cat.Resolve("magi-2")
	magi25, _ := cat.Resolve("magi-2.5")
	if magi25.UnitPriceUSD <= magi2.UnitPriceUSD || !magi25.SupportsAudio {
		t.Fatalf("expected magi-2.5 ($%.4f) > magi-2 ($%.4f) with audio support", magi25.UnitPriceUSD, magi2.UnitPriceUSD)
	}

	// Muse Video 2 must be $0.08/s and comfyui/ltx-2 must be local $0.00
	muse, _ := cat.Resolve("muse-video-2")
	if muse.UnitPriceUSD != 0.08 || !muse.SupportsAudio {
		t.Fatalf("expected muse-video-2 at $0.08/s with audio, got %+v", muse)
	}
	localLTX, _ := cat.Resolve("comfyui/ltx-2")
	if !localLTX.Local || localLTX.UnitPriceUSD != 0 {
		t.Fatalf("expected comfyui/ltx-2 local $0.00, got %+v", localLTX)
	}

	// Legacy annotations with replacement guidance
	for _, legacyID := range []string{"seedance-2.0", "kling-2.6", "luma-ray-2", "minimax-hailuo-2", "gpt-image-1"} {
		sp, ok := cat.Resolve(legacyID)
		if !ok || sp.Status != StatusLegacy || sp.Replacement == "" {
			t.Fatalf("expected %s to be legacy with replacement, got %+v", legacyID, sp)
		}
	}

	// Deprecated Sora models must surface clear 2026-09-24 warning & replacement while remaining estimable
	for _, sora := range []struct {
		id       string
		expected float64
	}{
		{"sora-2", 0.40},
		{"sora-2-pro", 1.20},
	} {
		est, err := cat.Estimate(media.EstimateRequest{Model: sora.id, Compare: true}, nil)
		if err != nil {
			t.Fatalf("Estimate(%s): %v", sora.id, err)
		}
		if est.Primary.EstimatedUSD != sora.expected {
			t.Fatalf("Estimate(%s) = $%.4f, want $%.4f", sora.id, est.Primary.EstimatedUSD, sora.expected)
		}
		if est.Status != StatusDeprecated || est.Primary.Status != StatusDeprecated {
			t.Fatalf("expected deprecated status for %s, got resp=%q primary=%q", sora.id, est.Status, est.Primary.Status)
		}
		if est.Replacement != "seedance-2.6" || est.Primary.Replacement != "seedance-2.6" {
			t.Fatalf("expected replacement seedance-2.6 for %s, got %q", sora.id, est.Replacement)
		}
		if !strings.Contains(est.DeprecationNote, "2026-09-24") || !strings.Contains(est.Warning, "2026-09-24") || !strings.Contains(est.Warning, "seedance-2.6") {
			t.Fatalf("expected deprecation warning mentioning 2026-09-24 and seedance-2.6, got note=%q warning=%q", est.DeprecationNote, est.Warning)
		}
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
	if !ok || sp.UnitPriceUSD != 0.20 || sp.Status != StatusActive {
		t.Fatalf("expected overridden price 0.20 with default active status, got %+v", sp)
	}
	if _, ok := cat.Resolve("custom-studio-v1"); !ok {
		t.Fatalf("expected new custom model to be registered")
	}
}
