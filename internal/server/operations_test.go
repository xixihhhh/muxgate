package server

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

func operatingAPI(t *testing.T, h http.Handler) func(string, string, string, string, int) *httptest.ResponseRecorder {
	return func(method, path, key, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		rr := apiRequest(h, method, path, key, "", "application/json", []byte(body))
		if rr.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, path, rr.Code, status, rr.Body.String())
		}
		return rr
	}
}
func adminConfig(c *config.Config) {
	c.Server.APIKey = "admin0"
	c.Server.APIKeys = []string{"admin1", "admin2"}
}
func TestFreezeProtectsEverySubmissionButNotExistingWork(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeDryRun, adminConfig)
	call := operatingAPI(t, New(e).Handler())
	call("POST", "/v1/admin/freeze", "", "", 401)
	created := call("POST", "/v1/projects", "admin1", `{"id":"x","daily_limit_usd":22.5,"api_keys":["blue","green"]}`, 201)
	if strings.Contains(created.Body.String(), "blue") {
		t.Fatal("key leaked")
	}
	call("POST", "/v1/admin/freeze", "blue", "", 403)
	call("POST", "/v1/admin/unfreeze", "green", "", 403)
	call("POST", "/v1/projects", "admin1", `{"id":"y","api_key":"green"}`, 400)
	call("POST", "/v1/projects", "admin0", `{"id":"y","api_keys":["admin1"]}`, 400)
	rr := call("POST", "/v1/media/jobs", "blue", `{"model":"runway-gen4.5","prompt":"dry run","wait":true}`, 200)
	var j media.Job
	if err := json.Unmarshal(rr.Body.Bytes(), &j); err != nil || !j.DryRun {
		t.Fatal(err)
	}
	for range 2 {
		call("POST", "/v1/admin/freeze", "admin2", "", 200)
	}
	for _, path := range []string{"/v1/media/jobs", "/v1/media/batches", "/v1/media/batches/from-manifest", "/v1/images/generations", "/v1/videos", "/v1/videos/generations", "/v1/audio/speech"} {
		r := call("POST", path, "green", "{}", 503)
		if !strings.Contains(r.Body.String(), "service_frozen") || !strings.Contains(r.Body.String(), "Service Frozen") {
			t.Error(r.Body.String())
		}
	}
	call("GET", "/v1/media/jobs/"+j.ID, "green", "", 200)
	if rr := call("GET", "/v1/videos/"+j.ID+"/content", "blue", "", 200); media.HashBytes(rr.Body.Bytes()) != j.Assets[0].SHA256 {
		t.Fatal("content unavailable")
	}
	call("POST", "/v1/media/estimate", "blue", `{"model":"luma"}`, 200)
	call("GET", "/v1/budget", "green", "", 200)
	if !strings.Contains(call("GET", "/v1/ledger/export?format=json", "blue", "", 200).Body.String(), j.ID) {
		t.Fatal("missing ledger")
	}
	call("GET", "/metrics", "blue", "", 403)
	call("GET", "/metrics", "", "", 401)
	if !strings.Contains(call("GET", "/metrics", "admin1", "", 200).Body.String(), "muxgate_frozen 1") {
		t.Fatal("missing freeze metric")
	}
	call("POST", "/v1/admin/unfreeze", "admin0", "", 200)
	call("POST", "/v1/media/jobs", "green", `{"model":"luma","prompt":"new"}`, 200)
	call("POST", "/v1/projects", "admin0", `{"id":"x","api_keys":["green"]}`, 201)
	if p, _ := e.Store().GetProject("x"); p.DailyLimitUSD != 22.5 {
		t.Fatal("rotating keys reset the project budget")
	}
	call("GET", "/v1/budget", "blue", "", 401)
	call("GET", "/v1/budget", "green", "", 200)
	if total := e.Budget().Status().TotalJobs; total != 2 {
		t.Fatal("unexpected admitted jobs", total)
	}
}

func TestLedgerFiltersIsolationAndCSVSafety(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeDryRun, adminConfig)
	call := operatingAPI(t, New(e).Handler())
	call("POST", "/v1/projects", "admin0", `{"id":"x","api_key":"tenant"}`, 201)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, row := range []store.SpendEntry{
		{Timestamp: start.Add(-1), ProjectID: "x", Model: "runway-gen4.5", CostUSD: .3},
		{Timestamp: start, ProjectID: "x", Model: "runway-gen4.5", CostUSD: .4},
		{Timestamp: start.Add(24*time.Hour - 1), ProjectID: "x", Model: "runway-gen4.5", CostUSD: 0, SavedUSD: .4, CacheHit: true},
		{Timestamp: start.Add(time.Hour), ProjectID: "x", Model: "luma-ray-2", CostUSD: 1},
		{Timestamp: start.Add(24 * time.Hour), ProjectID: "x", Model: "runway-gen4.5", CostUSD: .6},
		{Timestamp: start, ProjectID: "other", Model: "runway-gen4.5", CostUSD: .6},
		{Timestamp: start, ProjectID: "=unsafe", Model: "@text,field", CostUSD: .1},
	} {
		row.JobID = fmt.Sprint("order-", i)
		if err := e.Store().RecordSpend(row); err != nil {
			t.Fatal(err)
		}
	}
	path := "/v1/ledger/export?"
	for _, bad := range []string{"format=pdf", "date=2026-02-31", "from=2026-12-01&to=2026-10-11", "date=2026-12-01&to=2026-12-03", "model=a&model=b"} {
		call("GET", path+bad, "admin1", "", 400)
	}
	call("GET", path+"project=other", "tenant", "", 403)
	call("GET", path+"project_id=other", "tenant", "", 403)
	call("GET", path+"format=json", "", "", 401)
	jsonResult := call("GET", path+"date=2026-12-01&model=runway&format=json", "tenant", "", 200)
	var doc struct {
		Total int
		Data  []store.SpendEntry
	}
	if err := json.Unmarshal(jsonResult.Body.Bytes(), &doc); err != nil || doc.Total != 2 || len(doc.Data) != 2 || doc.Data[0].JobID != "order-1" || doc.Data[1].JobID != "order-2" || doc.Data[1].SavedUSD != .4 {
		t.Fatal(doc, err)
	}
	sheet := call("GET", path+"format=csv&project=x&model=runway-gen4.5&from=2026-12-01&to=2026-12-01", "admin2", "", 200)
	records, err := csv.NewReader(sheet.Body).ReadAll()
	if err != nil || len(records) != 3 || len(records[0]) != 10 || records[1][5] != "0.4000" || records[2][6] != "0.4000" {
		t.Fatal(records, err)
	}
	if sheet.Header().Get("Cache-Control") != "private, no-store" || !strings.HasPrefix(sheet.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatal(sheet.Header())
	}
	records, err = csv.NewReader(call("GET", path+"format=csv", "admin0", "", 200).Body).ReadAll()
	if err != nil || len(records) != 8 || records[7][1] != "'=unsafe" || records[7][4] != "'@text,field" {
		t.Fatal(records, err)
	}
}

func TestOperationalMetricsDimensions(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeLive, adminConfig)
	h := New(e).Handler()
	call := operatingAPI(t, h)
	s := e.Store()
	for i, ms := range []int64{20, 40, 60, 80, 100} {
		if err := s.SaveJob(&media.Job{ID: fmt.Sprint(i), Status: media.StatusSucceeded, Modality: media.ModalityVideo, Provider: "runway", Attempts: []media.Attempt{{Provider: "runway", Status: "succeeded", LatencyMS: ms}}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, hit := range []bool{true, true, false, false} {
		if err := s.RecordLookup("p", media.ModalityVideo, hit); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordSpend(store.SpendEntry{ProjectID: "p\"\nx", Provider: "runway", Model: "model-a", JobID: "job", CostUSD: 1.25, SavedUSD: .75}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWebhookDelivery(&media.WebhookDelivery{ID: "wh", Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err := s.IncrProjectCounter("p", "budget_rejections", 1); err != nil {
		t.Fatal(err)
	}
	reservation, err := e.Budget().Reserve("other", .23, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Budget().Release(reservation)
	rr := call("GET", "/metrics", "admin1", "", 200)
	if rr.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatal(rr.Header())
	}
	text := rr.Body.String()
	for _, want := range []string{
		`muxgate_jobs_total{provider="runway",modality="video",status="succeeded"} 5`,
		`muxgate_cache_hits_total{modality="video"} 2`, `muxgate_cache_misses_total{modality="video"} 2`,
		`muxgate_usd_spent_total{project="p\"\nx",provider="runway",model="model-a"} 1.2500`,
		`muxgate_usd_saved_total{project="p\"\nx"} 0.7500`,
		`muxgate_provider_latency_seconds{provider="runway",quantile="0.5"} 0.060`,
		`muxgate_provider_latency_seconds{provider="runway",quantile="0.95"} 0.100`,
		`muxgate_provider_latency_seconds{provider="runway",quantile="0.99"} 0.100`,
		`muxgate_provider_latency_seconds_count{provider="runway"} 5`, `muxgate_provider_latency_seconds_sum{provider="runway"} 0.300`,
		"muxgate_cache_hit_ratio 0.5000", "muxgate_webhook_failures_total 1", "muxgate_budget_rejections_total 1", "muxgate_jobs_queued 0", "muxgate_reserved_usd 0.2300",
	} {
		if !strings.Contains(text, want+"\n") {
			t.Error("missing", want)
		}
	}
}
func TestConcurrentIntakeLedgerAndMetrics(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeDryRun, adminConfig)
	h := New(e).Handler()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range 5 {
				path, method := "/metrics", "GET"
				switch i % 4 {
				case 0:
					path = "/v1/ledger/export?format=csv"
				case 1:
					path, method = "/v1/admin/freeze", "POST"
					if n%2 != 0 {
						path = "/v1/admin/unfreeze"
					}
				case 2:
					path, method = "/v1/media/jobs", "POST"
				}
				rr := apiRequest(h, method, path, "admin1", "", "application/json", []byte(`{"model":"luma","prompt":"offline"}`))
				if rr.Code != 200 && !(path == "/v1/media/jobs" && rr.Code == 503) {
					t.Error(path, rr.Code)
				}
			}
		}()
	}
	wg.Wait()
}
