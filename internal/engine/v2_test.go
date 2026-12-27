package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

func TestBatchMatrixAndShotManifestAndBudgetBreaker(t *testing.T) {
	eng := newTestEngine(t, media.ModeDryRun, nil)

	// 1. Ingest shot-manifest.json v1.0 with 3 shots (2 unique + 1 duplicate -> cache hit!)
	p1 := "Aerial drone push-in over Tokyo neon rain street"
	p2 := "Macro studio shot of titanium espresso machine"
	cut := "cut"
	manifest := media.ShotManifest{
		SchemaVersion: "1.0",
		SourceTool:    "clipforge",
		Title:         "Tokyo Launch Spot",
		FPS:           30,
		AspectRatio:   "16:9",
		Tracks:        []media.ShotManifestTrack{{ID: "v1", Kind: "video", Name: "V1 Main"}},
		Shots: []media.ShotManifestShot{
			{ID: "shot-001", Title: "Opening", TimelineInS: 0, TimelineOutS: 5, Speed: 1, TransitionIn: &cut, TransitionOut: &cut, Prompt: &p1},
			{ID: "shot-002", Title: "Hero", TimelineInS: 5, TimelineOutS: 10, Speed: 1, TransitionIn: &cut, TransitionOut: &cut, Prompt: &p2},
			{ID: "shot-003", Title: "Opening Reprise", TimelineInS: 10, TimelineOutS: 15, Speed: 1, TransitionIn: &cut, TransitionOut: &cut, Prompt: &p1},
		},
	}

	maxCap := 5.0
	batch, err := eng.SubmitManifestBatch(context.Background(), media.ManifestBatchRequest{
		Manifest:    manifest,
		Model:       "seedance-2.5",
		Resolution:  "1080p",
		Audio:       true,
		Concurrency: 3,
		MaxCostUSD:  &maxCap,
		ProjectID:   "launch-campaign",
		Wait:        true,
	})
	if err != nil {
		t.Fatalf("SubmitManifestBatch error: %v", err)
	}
	if batch.Status != media.BatchStatusCompleted || batch.Total != 3 || batch.Succeeded != 3 || batch.Failed != 0 {
		t.Fatalf("unexpected batch counters: %+v", batch)
	}
	if batch.Cached != 1 || batch.SavedUSD != 0.87 {
		t.Fatalf("expected 1 cached duplicate saving $0.87, got cached=%d saved=$%.4f", batch.Cached, batch.SavedUSD)
	}
	if batch.ResolvedManifest == nil || len(batch.ResolvedManifest.Shots) != 3 {
		t.Fatalf("expected resolved_manifest with 3 shots")
	}
	for i, sh := range batch.ResolvedManifest.Shots {
		if !strings.HasPrefix(sh.SourceURI, "/assets/") {
			t.Fatalf("shot %d expected /assets/... source_uri, got %q", i, sh.SourceURI)
		}
	}

	// 2. Per-batch hard max_cost_usd breaker trips when 3 uncached $0.87 shots exceed $1.00 cap
	tightCap := 1.00
	b2, err := eng.SubmitBatch(context.Background(), media.BatchRequest{
		Name:         "Breaker Test",
		Concurrency:  1,
		MaxCostUSD:   &tightCap,
		DefaultModel: "seedance-2.5",
		Wait:         true,
		Items: []media.BatchItemRequest{
			{ID: "a", Request: media.JobRequest{Prompt: "unique breaker prompt 1", DurationSec: 5, Resolution: "1080p", Audio: true}},
			{ID: "b", Request: media.JobRequest{Prompt: "unique breaker prompt 2", DurationSec: 5, Resolution: "1080p", Audio: true}},
			{ID: "c", Request: media.JobRequest{Prompt: "unique breaker prompt 3", DurationSec: 5, Resolution: "1080p", Audio: true}},
		},
	})
	if err != nil {
		t.Fatalf("SubmitBatch breaker error: %v", err)
	}
	if !b2.BudgetTripped || b2.Succeeded != 1 || b2.Failed != 2 || b2.Status != media.BatchStatusPartial {
		t.Fatalf("expected batch budget breaker to trip after 1 item: %+v", b2)
	}
}

func TestUploadAssetDeduplicationAndSSEAndTelemetry(t *testing.T) {
	eng := newTestEngine(t, media.ModeDryRun, func(c *config.Config) {
		c.Webhook.BaseBackoffMS = 5
	})

	ch, unsub := eng.Events().Subscribe("demo-proj")
	defer unsub()

	// Upload reference PNG twice -> content-addressed asset_<sha256>, second deduplicated
	imgBytes, ct, _ := media.GenerateSyntheticMedia(media.ModalityImage, "ref-key", "gpt-image-1", "reference")
	a1, d1, err := eng.UploadAsset(context.Background(), imgBytes, media.ModalityImage, ct, "hero.png", "demo-proj", "hero reference")
	if err != nil || d1 || !strings.HasPrefix(a1.ID, "asset_") {
		t.Fatalf("first upload failed: err=%v dedup=%v asset=%+v", err, d1, a1)
	}
	a2, d2, err := eng.UploadAsset(context.Background(), imgBytes, media.ModalityImage, ct, "hero-copy.png", "demo-proj", "hero reference")
	if err != nil || !d2 || a2.ID != a1.ID {
		t.Fatalf("second upload expected deduplicated same ID: err=%v dedup=%v a2=%+v", err, d2, a2)
	}

	// Job 1 references asset_<sha256>, Job 2 references /assets/asset_<sha256> -> MUST hit cache!
	j1, err := eng.Submit(context.Background(), media.JobRequest{
		Model:         "seedance-2.5",
		Prompt:        "camera orbits hero product",
		InputImageURL: a1.ID,
		ProjectID:     "demo-proj",
		DurationSec:   5,
		Resolution:    "1080p",
		Wait:          true,
	})
	if err != nil || j1.CacheHit {
		t.Fatalf("job1 unexpected: %v %+v", err, j1)
	}
	j2, err := eng.Submit(context.Background(), media.JobRequest{
		Model:         "seedance-2.5",
		Prompt:        "camera orbits hero product",
		InputImageURL: "http://127.0.0.1:8787" + a1.URL,
		ProjectID:     "demo-proj",
		DurationSec:   5,
		Resolution:    "1080p",
		Wait:          true,
	})
	if err != nil || !j2.CacheHit {
		t.Fatalf("expected deterministic cache hit across uploaded asset URL forms: %v %+v", err, j2)
	}

	// Check SSE events received
	seenTypes := map[string]bool{}
	timeout := time.After(500 * time.Millisecond)
	for len(seenTypes) < 2 {
		select {
		case ev := <-ch:
			seenTypes[ev.Type] = true
		case <-timeout:
			t.Fatalf("timed out waiting for SSE events; seen=%v", seenTypes)
		}
	}
	if !seenTypes["asset.uploaded"] || !seenTypes["job.succeeded"] {
		t.Fatalf("expected asset.uploaded and job.succeeded SSE events, got %v", seenTypes)
	}

	// Check provider telemetry
	stats := eng.ProviderStats()
	foundSeedance := false
	for _, ps := range stats {
		if ps.Provider == "seedance" {
			foundSeedance = true
			if ps.Requests != 2 || ps.Succeeded != 2 || ps.CacheHits != 1 || ps.SuccessRatePct != 100 || ps.P50LatencyMS <= 0 {
				t.Fatalf("unexpected seedance telemetry: %+v", ps)
			}
		}
	}
	if !foundSeedance {
		t.Fatalf("seedance telemetry missing")
	}

	// Delete uploaded asset
	if err := eng.DeleteAsset(a1.ID); err != nil {
		t.Fatalf("DeleteAsset failed: %v", err)
	}
	if _, ok := eng.Store().GetAsset(a1.ID); ok {
		t.Fatalf("expected asset to be deleted from store")
	}
}

func TestVCRReplaysEveryOutput(t *testing.T) {
	eng := newTestEngine(t, media.ModeVCR, nil)
	r := media.JobRequest{Model: "mock-image", Prompt: "three outputs", Count: 3, Cache: media.CacheBypass, Wait: true}
	first, err := eng.Submit(context.Background(), r)
	if err != nil || len(first.Assets) != 3 {
		t.Fatalf("recording: %+v, %v", first, err)
	}
	second, err := eng.Submit(context.Background(), r)
	if err != nil || !second.VCRReplayed || len(second.Assets) != 3 {
		t.Fatalf("replay: %+v, %v", second, err)
	}
	for i, a := range second.Assets {
		if a.SHA256 != first.Assets[i].SHA256 {
			t.Fatalf("wrong output at %d", i)
		}
	}
}

func TestManifestSourceAndTimeline(t *testing.T) {
	eng := newTestEngine(t, media.ModeDryRun, nil)
	m := media.ShotManifest{SchemaVersion: "1.0", Source: map[string]any{"tool": "screenforge"}, SourceTool: "screenforge", Extensions: map[string]any{"vendor": "kept"}, Warnings: []any{"test"},
		Shots: []media.ShotManifestShot{{ID: "trimmed", Kind: "video", SourceURI: "original.mp4", SourceInS: 45, SourceOutS: 51, TimelineInS: 2, TimelineOutS: 5, Speed: 2, Subtitles: []media.ShotManifestSubtitle{{StartS: 2.5, EndS: 3, Text: "Start"}}}}}
	b, err := eng.SubmitManifestBatch(context.Background(), media.ManifestBatchRequest{Manifest: m, Wait: true, Model: "mock-video"})
	if err != nil {
		t.Fatal(err)
	}
	out := b.ResolvedManifest
	shot := out.Shots[0]
	if out.Source.(map[string]any)["tool"] != "screenforge" || out.Extensions["vendor"] != "kept" || len(out.Warnings) != 1 || shot.SourceInS != 0 || shot.SourceOutS != 3 || shot.TimelineInS != 2 || shot.Speed != 1 || shot.Subtitles[0].StartS != 2.5 || shot.Metadata["muxgate_original_source"] == nil {
		t.Fatalf("manifest %+v", out)
	}
	m.Shots[0].Kind = "audio"
	if _, err := eng.SubmitManifestBatch(context.Background(), media.ManifestBatchRequest{Manifest: m}); err == nil {
		t.Fatal("accepted nonvisual as generated video")
	}
}
