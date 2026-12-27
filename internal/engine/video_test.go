package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

func TestVideoReplayAfterPollRateLimit(t *testing.T) {
	for _, tc := range []struct {
		model, provider string
		cost            float64
	}{{"runway-gen4.5", "runway", 0.6}, {"luma-ray-2", "luma", 1}, {"sora-2", "openai", 0.4}} {
		t.Run(tc.provider, func(t *testing.T) {
			var posted, polled, downloaded atomic.Int32
			const response = "offline-mp4-fixture"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/content") || r.URL.Path == "/result.mp4" {
					downloaded.Add(1)
					if (r.Header.Get("Authorization") != "") != (tc.provider == "openai") {
						t.Error("wrong credentials for media content")
					}
					w.Header().Set("Content-Type", "video/mp4")
					fmt.Fprint(w, response)
					return
				}
				if r.Header.Get("Authorization") != "Bearer offline" {
					t.Error("missing key")
				}
				if r.Method == "POST" {
					posted.Add(1)
					fmt.Fprint(w, `{"id":"video_vcr"}`)
					return
				}
				switch polled.Add(1) {
				case 1:
					http.Error(w, "retry later", 429)
				case 2:
					fmt.Fprint(w, `{"status":"queued","state":"queued"}`)
				default:
					output := "http://" + r.Host + "/result.mp4"
					fmt.Fprintf(w, `{"status":"completed","state":"completed","assets":{"video":%q},"output":[%q]}`, output, output)
				}
			}))
			defer srv.Close()
			e := newTestEngine(t, media.ModeVCR, func(c *config.Config) {
				c.Providers[tc.provider] = config.ProviderEntry{BaseURL: srv.URL, APIKey: "offline"}
				c.Routes.Video.FallbackModels = nil
			})
			req := media.JobRequest{Model: tc.model, Prompt: "offline job", Cache: media.CacheBypass, Wait: true}
			first, err := e.Submit(context.Background(), req)
			if err != nil || first.Status != media.StatusSucceeded || first.AcceptedAt == nil || first.CostUSD != tc.cost || len(first.Assets) != 1 || first.VCRReplayed {
				t.Fatalf("record failed %+v %v", first, err)
			}
			if raw, err := os.ReadFile(first.Assets[0].LocalPath); err != nil || string(raw) != response {
				t.Fatal("media not mirrored", err)
			}
			srv.Close()
			replay, err := e.Submit(context.Background(), req)
			if err != nil || !replay.VCRReplayed || replay.CostUSD != 0 || replay.SavedUSD != tc.cost || replay.Assets[0].SHA256 != first.Assets[0].SHA256 {
				t.Fatalf("replay %+v %v", replay, err)
			}
			if posted.Load() != 1 || polled.Load() != 3 || downloaded.Load() != 1 {
				t.Fatal("repeat POST or network replay")
			}
			if st := e.Budget().Status(); st.TotalSpentUSD != tc.cost || st.ReservedUSD != 0 {
				t.Fatal(st)
			}
		})
	}
}

func TestVideoDryRunCatalog(t *testing.T) {
	e := newTestEngine(t, media.ModeDryRun, nil)
	for model, cost := range map[string]float64{"luma-ray-2": 1, "luma-ray-flash-2": .4, "runway-gen4.5": .6, "runway-gen4-turbo": .25, "sora-2": .4, "sora-2-pro": 1.2} {
		req := media.JobRequest{Model: model, Prompt: "deterministic preview", Cache: media.CacheBypass}
		if strings.Contains(model, "turbo") {
			req.InputImageURL = "https://example.invalid/image.png"
		}
		one, err := e.Submit(context.Background(), req)
		if err != nil || one.Status != media.StatusSucceeded || !one.DryRun || one.EstimatedUSD != cost || one.CostUSD != 0 || len(one.Assets) != 1 {
			t.Fatalf("dry-run %s %+v %v", model, one, err)
		}
		two, err := e.Submit(context.Background(), req)
		if err != nil || one.Assets[0].SHA256 != two.Assets[0].SHA256 || one.Assets[0].ContentType != "video/mp4" {
			t.Fatal("non-deterministic output")
		}
	}
}

func TestFreezeWhilePollingAndQueued(t *testing.T) {
	polled := make(chan struct{}, 1)
	finish := make(chan struct{})
	var submissions atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST":
			submissions.Add(1)
			fmt.Fprint(w, `{"id":"first"}`)
		case r.URL.Path == "/content.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "clip")
		default:
			select {
			case polled <- struct{}{}:
			default:
			}
			select {
			case <-finish:
				fmt.Fprintf(w, `{"status":"SUCCEEDED","output":["http://%s/content.mp4"]}`, r.Host)
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("timeout")
			}
		}
	}))
	defer srv.Close()
	e := newTestEngine(t, media.ModeLive, func(c *config.Config) {
		c.Server.Workers = 1
		c.Providers["runway"] = config.ProviderEntry{BaseURL: srv.URL, APIKey: "offline"}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req := media.JobRequest{Model: "runway", Prompt: "first"}
	first, err := e.Submit(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-polled:
	case <-ctx.Done():
		t.Fatal("never polled")
	}
	req.Prompt = "second"
	queued, err := e.Submit(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Store().SetFrozen(true); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Submit(ctx, req); !errors.Is(err, store.ErrFrozen) {
		t.Fatal(err)
	}
	if _, err = e.SubmitBatch(ctx, media.BatchRequest{}); !errors.Is(err, store.ErrFrozen) {
		t.Fatal(err)
	}
	close(finish)
	one, err := e.WaitJob(ctx, first.ID)
	if err != nil || one.Status != media.StatusSucceeded || one.CostUSD != 0.6 || len(one.Assets) != 1 {
		t.Fatal(one, err)
	}
	two, err := e.WaitJob(ctx, queued.ID)
	if err != nil || two.ErrorCode != "service_frozen" || two.CostUSD != 0 || two.Status != media.StatusFailed {
		t.Fatal(two, err)
	}
	if st := e.Budget().Status(); st.ReservedUSD != 0 || st.TotalSpentUSD != .6 || submissions.Load() != 1 {
		t.Fatal(st)
	}
}

func TestCancellationInterruptsPollWithNoSecondBilling(t *testing.T) {
	active := make(chan struct{}, 1)
	var deletes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "POST":
			fmt.Fprint(w, `{"id":"task-cancel"}`)
		case "GET":
			active <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("poll did not stop")
			}
		case "DELETE":
			deletes.Add(1)
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	e := newTestEngine(t, media.ModeLive, func(c *config.Config) {
		c.Providers["luma"] = config.ProviderEntry{BaseURL: srv.URL, APIKey: "test"}
	})
	j, err := e.Submit(context.Background(), media.JobRequest{Model: "luma", Prompt: "cancel"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-active:
	case <-time.After(5 * time.Second):
		t.Fatal("never polled")
	}
	done, err := e.CancelJob(j.ID)
	if err != nil || done.Status != media.StatusCancelled || deletes.Load() != 1 || done.CostUSD != 1 {
		t.Fatal(done, err, deletes.Load())
	}
	if entries := e.Store().Ledger(store.LedgerFilter{}); len(entries) != 1 || entries[0].JobID != j.ID {
		t.Fatal(entries)
	}
}

func TestSoraDoesNotFallBackFromRetiredEndpoint(t *testing.T) {
	e := newTestEngine(t, media.ModeLive, func(c *config.Config) {
		c.Providers["openai"] = config.ProviderEntry{APIKey: "offline", BaseURL: "https://api.openai.com"}
	})
	estimate, err := e.Estimate(media.EstimateRequest{Model: "sora", Compare: true})
	if err != nil || estimate.Primary.Configured || !e.ModelConfigured("openai", media.ModalityImage) {
		t.Fatal("incorrect compatibility advertisement", estimate, err)
	}
	j, err := e.Submit(context.Background(), media.JobRequest{Model: "sora-2", Prompt: "offline", Wait: true, FallbackModels: []string{"mock-video"}})
	if err != nil || j.Status != media.StatusFailed || j.CostUSD != 0 || len(j.Attempts) != 1 || !strings.Contains(j.Error, "retired") {
		t.Fatal(j, err)
	}
}

func TestPreviewBatchFixture(t *testing.T) {
	data, err := os.ReadFile("../../configs/video-dry-run.json")
	if err != nil {
		t.Fatal(err)
	}
	var req media.BatchRequest
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Items) != 6 {
		t.Fatal(len(req.Items))
	}
	for _, item := range req.Items {
		if item.Request.ModeOverride != media.ModeDryRun {
			t.Fatal("unsafe fixture")
		}
	}
	e := newTestEngine(t, media.ModeDryRun, nil)
	result, err := e.SubmitBatch(context.Background(), req)
	if err != nil || result.Succeeded != 6 || result.CostUSD != 0 {
		t.Fatal(result, err)
	}
	if len(e.Store().Ledger(store.LedgerFilter{Project: "preview"})) != 6 {
		t.Fatal("missing preview ledger rows")
	}
}

func TestInvalidVideoParametersNeverSelectAPaidFallback(t *testing.T) {
	e := newTestEngine(t, media.ModeLive, nil)
	for _, model := range []string{"runway-gen4-turbo", "luma-ray-2"} {
		job, err := e.Submit(context.Background(), media.JobRequest{Model: model, Prompt: "bad duration", DurationSec: 1, Wait: true, FallbackModels: []string{"mock-video"}})
		if err != nil || job.ErrorCode != "invalid_video_input" || job.Status != media.StatusFailed || job.CostUSD != 0 || len(job.Attempts) != 1 {
			t.Fatal(job, err)
		}
	}
}
