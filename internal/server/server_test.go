package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
)

func newTestServer(t *testing.T, mode media.Mode) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Mode = mode
	cfg.DataDir = dir
	cfg.Storage.AssetsDir = filepath.Join(dir, "assets")
	cfg.VCR.Dir = filepath.Join(dir, "cassettes")
	cat, _ := catalog.LoadDefault()
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, _ := vault.New(cfg.Storage.AssetsDir, "", cfg.Storage.S3)
	rec, _ := vcr.NewRecorder(cfg.VCR.Dir, true)
	reg := provider.NewRegistry(cfg, nil)
	eng := engine.New(cfg, cat, st, v, rec, reg)
	return httptest.NewServer(New(eng).Handler())
}

func TestHTTPEndpointsEndToEnd(t *testing.T) {
	ts := newTestServer(t, media.ModeDryRun)
	defer ts.Close()

	// 1. Dashboard HTML
	resp, err := http.Get(ts.URL + "/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("dashboard GET /: %v %d", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Estimate
	estBody := `{"model":"seedance-2.5","duration_sec":5,"resolution":"1080p","audio":true,"compare":true}`
	resp, err = http.Post(ts.URL+"/v1/media/estimate", "application/json", strings.NewReader(estBody))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("estimate failed: %v %d", err, resp.StatusCode)
	}
	var estResp media.EstimateResponse
	_ = json.NewDecoder(resp.Body).Decode(&estResp)
	resp.Body.Close()
	if estResp.Primary.EstimatedUSD != 0.87 || len(estResp.Comparisons) == 0 {
		t.Fatalf("unexpected estimate response: %+v", estResp)
	}

	// 3. Submit identical video job twice -> miss then cache hit + saved_usd
	jobPayload := `{"model":"seedance-2.5","prompt":"tokyo rain night","duration_sec":5,"resolution":"1080p","audio":true}`
	r1, _ := http.Post(ts.URL+"/v1/media/jobs", "application/json", strings.NewReader(jobPayload))
	var j1 media.Job
	_ = json.NewDecoder(r1.Body).Decode(&j1)
	r1.Body.Close()
	if r1.StatusCode != 200 || j1.CacheHit || len(j1.Assets) != 1 {
		t.Fatalf("first job unexpected: code=%d job=%+v", r1.StatusCode, j1)
	}

	r2, _ := http.Post(ts.URL+"/v1/media/jobs", "application/json", strings.NewReader(jobPayload))
	var j2 media.Job
	_ = json.NewDecoder(r2.Body).Decode(&j2)
	r2.Body.Close()
	if !j2.CacheHit || j2.SavedUSD != 0.87 {
		t.Fatalf("second job expected cache hit: %+v", j2)
	}

	// 4. Download mirrored asset from /assets/{id}
	ar, err := http.Get(ts.URL + j2.Assets[0].URL)
	if err != nil || ar.StatusCode != 200 || ar.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("asset download failed: %v status=%d ct=%s", err, ar.StatusCode, ar.Header.Get("Content-Type"))
	}
	ar.Body.Close()

	// 5. OpenAI-compatible image & speech routes
	imgResp, _ := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"minimal ceramic mug"}`))
	if imgResp.StatusCode != 200 {
		t.Fatalf("images/generations failed: %d", imgResp.StatusCode)
	}
	imgResp.Body.Close()

	ttsResp, _ := http.Post(ts.URL+"/v1/audio/speech", "application/json", strings.NewReader(`{"model":"openai-tts-1","input":"Welcome to MuxGate","voice":"alloy"}`))
	if ttsResp.StatusCode != 200 || ttsResp.Header.Get("X-MuxGate-Cache") != "MISS" {
		t.Fatalf("audio/speech failed: %d hdr=%s", ttsResp.StatusCode, ttsResp.Header.Get("X-MuxGate-Cache"))
	}
	ttsResp.Body.Close()

	// 6. Budget guard rejection HTTP 402
	overCap, _ := http.Post(ts.URL+"/v1/media/jobs", "application/json", strings.NewReader(`{"model":"veo-3.1","prompt":"expensive","duration_sec":8,"max_cost_usd":0.10}`))
	if overCap.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("expected 402 for max_cost_usd breach, got %d", overCap.StatusCode)
	}
	overCap.Body.Close()

	// 7. Prometheus /metrics
	mResp, _ := http.Get(ts.URL + "/metrics")
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(mResp.Body)
	mResp.Body.Close()
	if !strings.Contains(buf.String(), "muxgate_saved_usd_total 0.8700") {
		t.Fatalf("expected saved_usd metric in /metrics, got:\n%s", buf.String())
	}

	// 8. Model lifecycle metadata via HTTP /v1/models and /v1/media/estimate
	depResp, err := http.Get(ts.URL + "/v1/models?modality=video&status=deprecated")
	if err != nil || depResp.StatusCode != 200 {
		t.Fatalf("GET /v1/models deprecated failed: %v %d", err, depResp.StatusCode)
	}
	var modelList struct {
		CatalogVersion string `json:"catalog_version"`
		Data           []struct {
			ID              string `json:"id"`
			UpstreamModel   string `json:"upstream_model"`
			Status          string `json:"status"`
			LicenseTier     string `json:"license_tier"`
			Replacement     string `json:"replacement"`
			DeprecationNote string `json:"deprecation_note"`
		} `json:"data"`
	}
	_ = json.NewDecoder(depResp.Body).Decode(&modelList)
	depResp.Body.Close()
	if modelList.CatalogVersion != "2027-01-02" || len(modelList.Data) != 2 || modelList.Data[0].Status != "deprecated" || modelList.Data[0].LicenseTier != "commercial-api" || modelList.Data[0].Replacement != "seedance-2.6" {
		t.Fatalf("unexpected deprecated models response: %+v", modelList)
	}

	// Verify GET /v1/models?license_tier=open-weights-community exposes LTX-2.5 Fast/Pro/ComfyUI
	commResp, err := http.Get(ts.URL + "/v1/models?modality=video&license_tier=open-weights-community")
	if err != nil || commResp.StatusCode != 200 {
		t.Fatalf("GET /v1/models license_tier failed: %v %d", err, commResp.StatusCode)
	}
	var commList struct {
		CatalogVersion string `json:"catalog_version"`
		Data           []struct {
			ID          string `json:"id"`
			LicenseTier string `json:"license_tier"`
		} `json:"data"`
	}
	_ = json.NewDecoder(commResp.Body).Decode(&commList)
	commResp.Body.Close()
	if len(commList.Data) != 5 {
		t.Fatalf("expected 5 open-weights-community video models (ltx-2.5-fast/pro/comfyui + ltx-2/comfyui), got %+v", commList.Data)
	}
	for _, m := range commList.Data {
		if m.LicenseTier != "open-weights-community" {
			t.Fatalf("unexpected license_tier in filtered response: %+v", m)
		}
	}

	soraResp, err := http.Post(ts.URL+"/v1/media/estimate", "application/json", strings.NewReader(`{"model":"sora-2","duration_sec":4,"compare":true}`))
	if err != nil || soraResp.StatusCode != 200 {
		t.Fatalf("estimate sora-2 failed: %v %d", err, soraResp.StatusCode)
	}
	var soraEst media.EstimateResponse
	_ = json.NewDecoder(soraResp.Body).Decode(&soraEst)
	soraResp.Body.Close()
	if soraEst.Status != "deprecated" || soraEst.Replacement != "seedance-2.6" || !strings.Contains(soraEst.Warning, "2026-09-24") || soraEst.Primary.EstimatedUSD != 0.4 {
		t.Fatalf("unexpected sora-2 estimate metadata: %+v", soraEst)
	}

	museResp, err := http.Post(ts.URL+"/v1/media/estimate", "application/json", strings.NewReader(`{"model":"muse-video-2","duration_sec":5,"resolution":"720p","audio":true,"compare":true}`))
	if err != nil || museResp.StatusCode != 200 {
		t.Fatalf("estimate muse-video-2 failed: %v %d", err, museResp.StatusCode)
	}
	var museEst media.EstimateResponse
	_ = json.NewDecoder(museResp.Body).Decode(&museEst)
	museResp.Body.Close()
	if museEst.Primary.EstimatedUSD != 0.4 || museEst.Status != "active" || museEst.LicenseTier != "commercial-api" || museEst.Warning != "" {
		t.Fatalf("unexpected muse-video-2 estimate: %+v", museEst)
	}

	// HappyWan 45s long-take estimate via alias wan-4.0
	hwResp, err := http.Post(ts.URL+"/v1/media/estimate", "application/json", strings.NewReader(`{"model":"wan-4.0","duration_sec":45,"resolution":"1080p","audio":true,"compare":true}`))
	if err != nil || hwResp.StatusCode != 200 {
		t.Fatalf("estimate happywan failed: %v %d", err, hwResp.StatusCode)
	}
	var hwEst media.EstimateResponse
	_ = json.NewDecoder(hwResp.Body).Decode(&hwEst)
	hwResp.Body.Close()
	if hwEst.Primary.Model != "happywan" || hwEst.Primary.EstimatedUSD != 4.8938 || hwEst.Status != "active" || hwEst.Primary.LicenseTier != "commercial-api" {
		t.Fatalf("unexpected happywan 45s estimate: %+v", hwEst)
	}

	// Lightricks LTX-2.5 Fast 1440p estimate with license_tier metadata
	ltxResp, err := http.Post(ts.URL+"/v1/media/estimate", "application/json", strings.NewReader(`{"model":"ltx-2.5-fast","duration_sec":10,"resolution":"1440p","audio":true,"compare":true}`))
	if err != nil || ltxResp.StatusCode != 200 {
		t.Fatalf("estimate ltx-2.5-fast failed: %v %d", err, ltxResp.StatusCode)
	}
	var ltxEst media.EstimateResponse
	_ = json.NewDecoder(ltxResp.Body).Decode(&ltxEst)
	ltxResp.Body.Close()
	if ltxEst.Primary.Model != "ltx-2.5-fast" || ltxEst.Primary.EstimatedUSD != 0.66 || ltxEst.LicenseTier != "open-weights-community" || ltxEst.Primary.LicenseTier != "open-weights-community" {
		t.Fatalf("unexpected ltx-2.5-fast estimate: %+v", ltxEst)
	}
}
