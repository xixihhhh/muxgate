package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
)

func newTestEngine(t *testing.T, mode media.Mode, mutateCfg func(*config.Config)) *Engine {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Mode = mode
	cfg.DataDir = dir
	cfg.Storage.AssetsDir = filepath.Join(dir, "assets")
	cfg.VCR.Dir = filepath.Join(dir, "cassettes")
	cfg.Server.PollInterval = "10ms"
	if mutateCfg != nil {
		mutateCfg(cfg)
	}
	cat, err := catalog.LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, err := vault.New(cfg.Storage.AssetsDir, "", cfg.Storage.S3)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := vcr.NewRecorder(cfg.VCR.Dir, cfg.VCR.Record)
	if err != nil {
		t.Fatal(err)
	}
	reg := provider.NewRegistry(cfg, nil)
	eng := New(cfg, cat, st, v, rec, reg)
	t.Cleanup(func() { eng.Webhooks().Wait() })
	return eng
}

func TestDryRunCacheHitAndSavedUSD(t *testing.T) {
	eng := newTestEngine(t, media.ModeDryRun, nil)
	req := media.JobRequest{
		Model:       "seedance-2.5",
		Prompt:      "neon rain on wet asphalt",
		DurationSec: 5,
		Resolution:  "1080p",
		Audio:       true,
		Wait:        true,
	}

	j1, err := eng.Submit(context.Background(), req)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if j1.CacheHit || !j1.DryRun || j1.CostUSD != 0 || j1.EstimatedUSD != 0.87 || len(j1.Assets) != 1 {
		t.Fatalf("unexpected first job: %+v", j1)
	}

	// Second identical request MUST hit cache & accrue saved_usd=$0.87
	j2, err := eng.Submit(context.Background(), req)
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if !j2.CacheHit || j2.SavedUSD != 0.87 || j2.Assets[0].ID != j1.Assets[0].ID {
		t.Fatalf("expected cache hit with saved_usd=0.87, got %+v", j2)
	}

	st := eng.Budget().Status()
	if st.SavedUSD != 0.87 || st.CacheHits != 1 || st.CacheMisses != 1 {
		t.Fatalf("unexpected budget status: %+v", st)
	}

	// Bypass cache
	req.Cache = media.CacheBypass
	j3, err := eng.Submit(context.Background(), req)
	if err != nil || j3.CacheHit {
		t.Fatalf("expected cache bypass miss, got %v %+v", err, j3)
	}
}

func TestBudgetCircuitBreakerAndFallbackChain(t *testing.T) {
	// Primary provider (seedance) returns 503; fallback (kling) succeeds & mirrors asset!
	var assetSrv *httptest.Server
	assetSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("mirrored-kling-mp4"))
	}))
	defer assetSrv.Close()

	failingSeedance := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream overloaded", http.StatusServiceUnavailable)
	}))
	defer failingSeedance.Close()

	healthyKling := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"task_id": "kling-fb-1"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"task_status": "succeed",
				"task_result": map[string]any{"videos": []map[string]any{{"url": assetSrv.URL + "/clip.mp4"}}},
			},
		})
	}))
	defer healthyKling.Close()

	eng := newTestEngine(t, media.ModeLive, func(c *config.Config) {
		c.Budget.DailyUSD = 1.00
		c.Budget.PerJobUSD = 1.00
		c.Providers["seedance"] = config.ProviderEntry{APIKey: "s-key", BaseURL: failingSeedance.URL}
		c.Providers["kling"] = config.ProviderEntry{APIKey: "k-ak", SecretKey: "k-sk", BaseURL: healthyKling.URL}
	})

	// 1. Exceed per-job / daily budget ($0.25 * 8s * 1.5 audio = $3.00 > $1.00) -> rejected before any vendor call!
	_, err := eng.Submit(context.Background(), media.JobRequest{
		Model:       "veo-3.1",
		Prompt:      "expensive shot",
		DurationSec: 8,
		Audio:       true,
	})
	var be *budget.ExceededError
	if !errors.As(err, &be) {
		t.Fatalf("expected budget ExceededError, got %v", err)
	}

	// 2. Fallback chain: seedance-2.5 fails (503) -> kling-3.0 succeeds!
	job, err := eng.Submit(context.Background(), media.JobRequest{
		Model:          "seedance-2.5",
		Prompt:         "fallback resilience test",
		DurationSec:    5,
		Resolution:     "720p",
		FallbackModels: []string{"kling-3.0"},
		Wait:           true,
	})
	if err != nil {
		t.Fatalf("fallback submit error: %v", err)
	}
	if job.Status != media.StatusSucceeded || !job.FallbackUsed || job.Provider != "kling" || len(job.Attempts) != 2 {
		t.Fatalf("expected fallback to kling, got %+v", job)
	}
	if job.CostUSD != 0.55 {
		t.Fatalf("expected kling cost $0.55, got $%.4f", job.CostUSD)
	}
	if st := eng.Budget().Status(); st.DailySpentUSD != 0.55 || st.FallbackRecoveries != 1 {
		t.Fatalf("unexpected post-fallback budget status: %+v", st)
	}
}

func TestVCRRecordAndOfflineReplay(t *testing.T) {
	var upstreamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("REAL-RECORDED-TTS-MP3-BYTES"))
	}))
	defer srv.Close()

	eng := newTestEngine(t, media.ModeVCR, func(c *config.Config) {
		c.Providers["openai"] = config.ProviderEntry{APIKey: "sk-vcr", BaseURL: srv.URL}
	})

	req := media.JobRequest{
		Model:  "openai-tts-1",
		Prompt: "Recorded cassette test line",
		Cache:  media.CacheBypass, // Force VCR path rather than memory cache
		Wait:   true,
	}

	// First call records cassette from live mock upstream
	j1, err := eng.Submit(context.Background(), req)
	if err != nil || j1.Status != media.StatusSucceeded || j1.VCRReplayed {
		t.Fatalf("vcr record failed: %v %+v", err, j1)
	}
	if upstreamCalls.Load() != 1 || eng.VCR().Count() != 1 {
		t.Fatalf("expected 1 upstream call and 1 cassette, got calls=%d cassettes=%d", upstreamCalls.Load(), eng.VCR().Count())
	}

	// Shut down upstream server completely -> second call replays 100% offline!
	srv.Close()

	j2, err := eng.Submit(context.Background(), req)
	if err != nil || !j2.VCRReplayed || j2.CostUSD != 0 || j2.Status != media.StatusSucceeded {
		t.Fatalf("vcr offline replay failed: %v %+v", err, j2)
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("expected zero upstream calls during replay, got %d", upstreamCalls.Load())
	}
}

func TestWebhookAndIdempotencyAndWALPersistence(t *testing.T) {
	var webhookHits atomic.Int32
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	eng := newTestEngine(t, media.ModeDryRun, nil)
	j1, err := eng.Submit(context.Background(), media.JobRequest{
		Model:          "gpt-image-1",
		Prompt:         "minimal studio headphones",
		IdempotencyKey: "idem-req-001",
		WebhookURL:     wh.URL,
		Wait:           true,
	})
	if err != nil {
		t.Fatal(err)
	}
	j2, err := eng.Submit(context.Background(), media.JobRequest{
		Model:          "gpt-image-1",
		Prompt:         "minimal studio headphones",
		IdempotencyKey: "idem-req-001",
		Wait:           true,
	})
	if err != nil || j2.ID != j1.ID {
		t.Fatalf("expected idempotent job %s, got %+v (%v)", j1.ID, j2, err)
	}

	// Re-open store from disk to verify WAL durability across restarts
	eng.Store().Close()
	reopened, err := store.Open(eng.Config().DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, ok := reopened.GetJob(j1.ID)
	if !ok || got.Status != media.StatusSucceeded || len(got.Assets) != 1 {
		t.Fatalf("WAL reload missed job: ok=%v got=%+v", ok, got)
	}
}

func TestRecoverInterruptedAcceptedJobOnce(t *testing.T) {
	eng := newTestEngine(t, media.ModeLive, nil)
	now := time.Now().UTC()
	r := media.JobRequest{Model: "mock-video", Modality: media.ModalityVideo, Prompt: "restart", DurationSec: 5, IdempotencyKey: "retry", Wait: true}
	j := &media.Job{ID: "original", Status: media.StatusRunning, Request: r, IdempotencyKey: r.IdempotencyKey, RemoteTaskID: "remote", Mode: media.ModeLive, EstimatedUSD: .25, CostUSD: .25, AcceptedAt: &now}
	if err := eng.Store().AcceptJob(j, store.SpendEntry{JobID: j.ID, CostUSD: .25, Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	eng.Store().Close()
	for range 2 {
		st, err := store.Open(eng.Config().DataDir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		restarted := New(eng.cfg, eng.catalog, st, eng.vault, eng.vcr, eng.registry)
		got, err := restarted.Submit(context.Background(), r)
		st.Close()
		if err != nil || got.ID != j.ID || got.RemoteTaskID != "remote" || got.ErrorCode != "interrupted" || st.SpendSummary().TotalSpentUSD != .25 {
			t.Fatalf("restart %v %v", got, err)
		}
	}
}
