package server

import (
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.engine.Budget().Status()
	queued, inFlight := s.engine.Store().QueueDepth("")
	cassettes := s.engine.VCR().Count()
	provStats := s.engine.ProviderStats()
	batches := s.engine.Store().ListBatches(0, "", "")
	deliveries := s.engine.Store().ListWebhookDeliveries(0, "", "", "")

	var b strings.Builder
	b.WriteString("# HELP muxgate_spend_usd_total Total cumulative live USD spend.\n")
	b.WriteString("# TYPE muxgate_spend_usd_total counter\n")
	fmt.Fprintf(&b, "muxgate_spend_usd_total %.4f\n", st.TotalSpentUSD)

	b.WriteString("# HELP muxgate_spend_daily_usd Current UTC day USD spend.\n")
	b.WriteString("# TYPE muxgate_spend_daily_usd gauge\n")
	fmt.Fprintf(&b, "muxgate_spend_daily_usd %.4f\n", st.DailySpentUSD)

	b.WriteString("# HELP muxgate_spend_monthly_usd Current UTC month USD spend.\n")
	b.WriteString("# TYPE muxgate_spend_monthly_usd gauge\n")
	fmt.Fprintf(&b, "muxgate_spend_monthly_usd %.4f\n", st.MonthlySpentUSD)

	b.WriteString("# HELP muxgate_saved_usd_total Total USD saved by content-addressed cache and VCR replays.\n")
	b.WriteString("# TYPE muxgate_saved_usd_total counter\n")
	fmt.Fprintf(&b, "muxgate_saved_usd_total %.4f\n", st.SavedUSD)

	b.WriteString("# HELP muxgate_cache_hits_total Total deduplication cache hits.\n")
	b.WriteString("# TYPE muxgate_cache_hits_total counter\n")
	fmt.Fprintf(&b, "muxgate_cache_hits_total %d\n", st.CacheHits)

	b.WriteString("# HELP muxgate_cache_misses_total Total deduplication cache misses.\n")
	b.WriteString("# TYPE muxgate_cache_misses_total counter\n")
	fmt.Fprintf(&b, "muxgate_cache_misses_total %d\n", st.CacheMisses)

	b.WriteString("# HELP muxgate_cache_hit_ratio Ratio of cache hits over total cache lookups.\n")
	b.WriteString("# TYPE muxgate_cache_hit_ratio gauge\n")
	fmt.Fprintf(&b, "muxgate_cache_hit_ratio %.4f\n", st.CacheHitRate)

	b.WriteString("# HELP muxgate_jobs_total Total jobs processed.\n")
	b.WriteString("# TYPE muxgate_jobs_total counter\n")
	fmt.Fprintf(&b, "muxgate_jobs_total %d\n", st.TotalJobs)

	b.WriteString("# HELP muxgate_jobs_active Currently active async jobs.\n")
	b.WriteString("# TYPE muxgate_jobs_active gauge\n")
	fmt.Fprintf(&b, "muxgate_jobs_active %d\n", queued+inFlight)

	b.WriteString("# HELP muxgate_jobs_queued Jobs waiting for an execution slot.\n# TYPE muxgate_jobs_queued gauge\n")
	fmt.Fprintf(&b, "muxgate_jobs_queued %d\n", queued)
	b.WriteString("# HELP muxgate_jobs_in_flight Jobs executing or mirroring media.\n# TYPE muxgate_jobs_in_flight gauge\n")
	fmt.Fprintf(&b, "muxgate_jobs_in_flight %d\n", inFlight)
	b.WriteString("# HELP muxgate_reserved_usd USD held for unsettled submissions across all projects.\n# TYPE muxgate_reserved_usd gauge\n")
	fmt.Fprintf(&b, "muxgate_reserved_usd %.4f\n", st.ReservedUSD)

	b.WriteString("# HELP muxgate_batches_total Total media batches processed.\n")
	b.WriteString("# TYPE muxgate_batches_total counter\n")
	fmt.Fprintf(&b, "muxgate_batches_total %d\n", len(batches))

	b.WriteString("# HELP muxgate_webhook_deliveries_total Total webhook deliveries logged.\n")
	b.WriteString("# TYPE muxgate_webhook_deliveries_total counter\n")
	fmt.Fprintf(&b, "muxgate_webhook_deliveries_total %d\n", len(deliveries))

	b.WriteString("# HELP muxgate_sse_subscribers Current live SSE subscribers on /v1/events.\n")
	b.WriteString("# TYPE muxgate_sse_subscribers gauge\n")
	fmt.Fprintf(&b, "muxgate_sse_subscribers %d\n", s.engine.Events().SubscriberCount())

	b.WriteString("# HELP muxgate_budget_rejections_total Requests rejected by hard USD budget circuit breaker.\n")
	b.WriteString("# TYPE muxgate_budget_rejections_total counter\n")
	fmt.Fprintf(&b, "muxgate_budget_rejections_total %d\n", st.BudgetRejections)

	b.WriteString("# HELP muxgate_fallback_recoveries_total Jobs recovered via provider fallback chain.\n")
	b.WriteString("# TYPE muxgate_fallback_recoveries_total counter\n")
	fmt.Fprintf(&b, "muxgate_fallback_recoveries_total %d\n", st.FallbackRecoveries)

	b.WriteString("# HELP muxgate_vcr_replays_total Jobs replayed offline from VCR cassettes.\n")
	b.WriteString("# TYPE muxgate_vcr_replays_total counter\n")
	fmt.Fprintf(&b, "muxgate_vcr_replays_total %d\n", st.VCRReplays)

	b.WriteString("# HELP muxgate_vcr_cassettes Stored VCR cassettes on disk.\n")
	b.WriteString("# TYPE muxgate_vcr_cassettes gauge\n")
	fmt.Fprintf(&b, "muxgate_vcr_cassettes %d\n", cassettes)

	b.WriteString("# HELP muxgate_dry_run_jobs_total Jobs executed in dry-run mode.\n")
	b.WriteString("# TYPE muxgate_dry_run_jobs_total counter\n")
	fmt.Fprintf(&b, "muxgate_dry_run_jobs_total %d\n", st.DryRunJobs)

	b.WriteString("# HELP muxgate_provider_requests_total Requests processed per provider.\n")
	b.WriteString("# TYPE muxgate_provider_requests_total counter\n")
	for _, ps := range provStats {
		if ps.Requests > 0 {
			fmt.Fprintf(&b, "muxgate_provider_requests_total{provider=%q} %d\n", ps.Provider, ps.Requests)
		}
	}

	b.WriteString("# HELP muxgate_provider_p95_latency_ms P95 latency in milliseconds per provider.\n")
	b.WriteString("# TYPE muxgate_provider_p95_latency_ms gauge\n")
	for _, ps := range provStats {
		if ps.Requests > 0 {
			fmt.Fprintf(&b, "muxgate_provider_p95_latency_ms{provider=%q} %d\n", ps.Provider, ps.P95LatencyMS)
		}
	}

	b.WriteString("# HELP muxgate_openai_image_requests_total OpenAI-compatible /v1/images/generations proxy requests by outcome.\n")
	b.WriteString("# TYPE muxgate_openai_image_requests_total counter\n")
	fmt.Fprintf(&b, "muxgate_openai_image_requests_total{outcome=\"hit\"} %d\n", s.openaiImageHits.Load())
	fmt.Fprintf(&b, "muxgate_openai_image_requests_total{outcome=\"miss\"} %d\n", s.openaiImageMisses.Load())
	fmt.Fprintf(&b, "muxgate_openai_image_requests_total{outcome=\"error\"} %d\n", s.openaiImageErrors.Load())

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
