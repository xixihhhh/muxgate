package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
)

type countingVendor struct {
	provider.Provider
	calls  atomic.Int32
	submit func(*provider.ProviderRequest) (*provider.SubmitResult, error)
	poll   func(*provider.SubmitResult, *provider.ProviderRequest) (*provider.PollResult, error)
}

func (c *countingVendor) Configured() bool { return true }
func (c *countingVendor) Submit(_ context.Context, req *provider.ProviderRequest) (*provider.SubmitResult, error) {
	c.calls.Add(1)
	if c.submit != nil {
		return c.submit(req)
	}
	return &provider.SubmitResult{Done: true, TaskID: req.JobID, MediaBytes: []byte(req.Request.Prompt), ContentType: "video/mp4", Extension: ".mp4"}, nil
}
func (c *countingVendor) Poll(_ context.Context, task *provider.SubmitResult, req *provider.ProviderRequest) (*provider.PollResult, error) {
	return c.poll(task, req)
}
func countVendor(eng *engine.Engine, name string) *countingVendor {
	p, _ := eng.Registry().Get(name)
	v := &countingVendor{Provider: p}
	eng.Registry().Register(v)
	return v
}

func postJob(h http.Handler, r media.JobRequest) *httptest.ResponseRecorder {
	key := r.IdempotencyKey
	r.IdempotencyKey = ""
	raw, _ := json.Marshal(r)
	req := httptest.NewRequest("POST", "/v1/media/jobs", bytes.NewReader(raw))
	req.Header.Set("Idempotency-Key", key)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestProjectIdempotencySingleFlight(t *testing.T) {
	for _, n := range []int{8, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			eng := newHTTPTestEngine(t, media.ModeLive, nil)
			primary := countVendor(eng, "seedance")
			h := New(eng).Handler()
			r := media.JobRequest{Model: "seedance-2.5", Prompt: "same input", ProjectID: "a", Cache: media.CacheBypass, IdempotencyKey: "order", Wait: true, DurationSec: 5, Resolution: "720p"}
			ids := make(chan string, n)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					rr := postJob(h, r)
					var j media.Job
					if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &j) != nil || j.Status != media.StatusSucceeded || j.ID == "" {
						t.Errorf("bad response: %s", rr.Body.String())
						return
					}
					ids <- j.ID
				}()
			}
			close(start)
			wg.Wait()
			close(ids)
			unique := map[string]bool{}
			for id := range ids {
				unique[id] = true
			}
			if len(unique) != 1 || primary.calls.Load() != 1 || eng.Store().SpendSummary().TotalSpentUSD != .4 {
				t.Fatalf("ids=%d calls=%d ledger=%+v", len(unique), primary.calls.Load(), eng.Store().SpendSummary())
			}
			r.Prompt = "different"
			if rr := postJob(h, r); rr.Code != http.StatusConflict {
				t.Fatalf("conflict: %d", rr.Code)
			}
			r.ProjectID = "b"
			if rr := postJob(h, r); rr.Code != http.StatusOK || primary.calls.Load() != 2 {
				t.Fatalf("scope: %s", rr.Body.String())
			}
			eng.Store().Close()
			disk, err := store.Open(eng.Config().DataDir)
			if err != nil {
				t.Fatal(err)
			}
			defer disk.Close()
			a, ok := disk.GetProjectJobByIdempotencyKey("a", "order")
			b, also := disk.GetProjectJobByIdempotencyKey("b", "order")
			if !ok || !also || a.ID == b.ID || !unique[a.ID] || disk.SpendSummary().TotalSpentUSD != .8 {
				t.Fatal("wrong WAL replay")
			}
		})
	}
}

func TestAdmissionBoundaries(t *testing.T) {
	for _, stage := range []string{"rejected", "poll", "mirror"} {
		t.Run(stage, func(t *testing.T) {
			eng := newHTTPTestEngine(t, media.ModeLive, nil)
			primary, backup := countVendor(eng, "seedance"), countVendor(eng, "kling")
			primary.submit = func(r *provider.ProviderRequest) (*provider.SubmitResult, error) {
				if stage == "rejected" {
					return nil, errors.New("not accepted")
				}
				return &provider.SubmitResult{TaskID: "task-" + r.JobID, Done: stage == "mirror"}, nil
			}
			var persisted atomic.Bool
			snapshot := t.TempDir()
			primary.poll = func(s *provider.SubmitResult, r *provider.ProviderRequest) (*provider.PollResult, error) {
				// Read the committed WAL without opening a competing live writer.
				b, err := os.ReadFile(filepath.Join(eng.Config().DataDir, "state.wal.jsonl"))
				if err != nil {
					return nil, err
				}
				if err := os.WriteFile(filepath.Join(snapshot, "state.wal.jsonl"), b, 0600); err != nil {
					return nil, err
				}
				disk, err := store.Open(snapshot)
				if err != nil {
					return nil, err
				}
				defer disk.Close()
				j, ok := disk.GetJob(r.JobID)
				persisted.Store(ok && j.RemoteTaskID == s.TaskID && j.AcceptedAt != nil && disk.SpendSummary().TotalSpentUSD == .4)
				return nil, errors.New("poll disconnected")
			}
			capUSD := .41
			r := media.JobRequest{Model: "seedance-2.5", Prompt: "guard", DurationSec: 5, Resolution: "720p", FallbackModels: []string{"kling-3.0"}, IdempotencyKey: "delivery", Wait: true}
			batch, err := eng.SubmitBatch(context.Background(), media.BatchRequest{Items: []media.BatchItemRequest{{Request: r}}, MaxCostUSD: &capUSD, Wait: true})
			if err != nil || batch.Failed != 1 || batch.Succeeded != 0 || batch.CostUSD > capUSD || backup.calls.Load() != 0 || primary.calls.Load() != 1 {
				t.Fatalf("batch %v, err %v", batch, err)
			}
			if stage == "rejected" && (!batch.BudgetTripped || batch.CostUSD != 0) {
				t.Fatalf("unfunded fallback: %+v", batch)
			}
			if stage == "poll" && !persisted.Load() {
				t.Fatal("provider ID and charge not durable at first poll")
			}
			j, err := eng.Submit(context.Background(), r)
			if err != nil || j.ID != batch.Items[0].JobID || primary.calls.Load() != 1 || backup.calls.Load() != 0 {
				t.Fatalf("duplicate submission: %v %v", j, err)
			}
			if stage != "rejected" && (j.RemoteTaskID == "" || batch.CostUSD != .4 || j.CostUSD != .4) {
				t.Fatalf("lost accepted order %+v", j)
			}
			if status := eng.Budget().Status(); status.ReservedUSD != 0 || status.TotalSpentUSD != batch.CostUSD {
				t.Fatalf("unexpected balance %+v", status)
			}
		})
	}
}

func TestConcurrentGlobalBudgetAndCacheIsolation(t *testing.T) {
	for _, reject429 := range []bool{false, true} {
		eng := newHTTPTestEngine(t, media.ModeLive, func(cfg *config.Config) { cfg.Budget.DailyUSD = .41; cfg.Budget.RejectHTTP429 = reject429 })
		primary := countVendor(eng, "seedance")
		h := New(eng).Handler()
		r := media.JobRequest{Model: "seedance-2.5", Prompt: "same", DurationSec: 5, Resolution: "720p", ModeOverride: media.ModeDryRun, Wait: true}
		if rr := postJob(h, r); rr.Code != 200 {
			t.Fatal(rr.Body.String())
		}
		r.ModeOverride = media.ModeLive
		var wg sync.WaitGroup
		var paid atomic.Int32
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				next := r
				if i > 0 {
					next.ProjectID = fmt.Sprint("project-", i)
				}
				rr := postJob(h, next)
				if rr.Code == 200 {
					paid.Add(1)
					return
				}
				if (!reject429 && rr.Code != 402) || (reject429 && rr.Code != 429) {
					t.Errorf("wrong rejection: %d", rr.Code)
				}
			}(i)
		}
		wg.Wait()
		if paid.Load() != 1 || primary.calls.Load() != 1 || eng.Budget().Status().TotalSpentUSD != .4 {
			t.Fatalf("payments=%d calls=%d budget=%+v", paid.Load(), primary.calls.Load(), eng.Budget().Status())
		}
		eng.Config().Cache.Enabled = false
		r.Cache = media.CacheOnly
		if _, err := eng.Submit(context.Background(), r); !errors.Is(err, engine.ErrCacheMissOnly) || primary.calls.Load() != 1 {
			t.Fatalf("cache only: %v", err)
		}
	}
}
