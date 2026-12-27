package server

import (
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/xixihhhh/muxgate/internal/store"
)

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.engine.Budget().Status()
	queued, inFlight := s.engine.Store().QueueDepth("")
	cassettes := s.engine.VCR().Count()
	provStats := s.engine.ProviderStats()
	snapshot := s.engine.Store().Telemetry()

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
	for _, mode := range slices.Sorted(maps.Keys(snapshot.Lookups)) {
		fmt.Fprintf(&b, "muxgate_cache_hits_total{modality=%q} %d\n", mode, snapshot.Lookups[mode].CacheHits)
	}

	b.WriteString("# HELP muxgate_cache_misses_total Total deduplication cache misses.\n")
	b.WriteString("# TYPE muxgate_cache_misses_total counter\n")
	for _, mode := range slices.Sorted(maps.Keys(snapshot.Lookups)) {
		fmt.Fprintf(&b, "muxgate_cache_misses_total{modality=%q} %d\n", mode, snapshot.Lookups[mode].CacheMisses)
	}

	b.WriteString("# HELP muxgate_cache_hit_ratio Ratio of cache hits over total cache lookups.\n")
	b.WriteString("# TYPE muxgate_cache_hit_ratio gauge\n")
	fmt.Fprintf(&b, "muxgate_cache_hit_ratio %.4f\n", st.CacheHitRate)

	b.WriteString("# HELP muxgate_jobs_total Terminal jobs by provider, modality and final status.\n")
	b.WriteString("# TYPE muxgate_jobs_total counter\n")
	rows := make([]string, 0, len(snapshot.Jobs))
	for key, total := range snapshot.Jobs {
		rows = append(rows, fmt.Sprintf("muxgate_jobs_total{provider=%s,modality=%q,status=%q} %d\n", label(key.Provider), key.Modality, key.Status, total))
	}
	slices.Sort(rows)
	b.WriteString(strings.Join(rows, ""))
	b.WriteString("# HELP muxgate_jobs_created_total Jobs including active ones.\n# TYPE muxgate_jobs_created_total counter\n")
	fmt.Fprintf(&b, "muxgate_jobs_created_total %d\n", st.TotalJobs)
	writeOperations(&b, snapshot)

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
	fmt.Fprintf(&b, "muxgate_batches_total %d\n", snapshot.Batches)

	b.WriteString("# HELP muxgate_webhook_deliveries_total Total webhook deliveries logged.\n")
	b.WriteString("# TYPE muxgate_webhook_deliveries_total counter\n")
	fmt.Fprintf(&b, "muxgate_webhook_deliveries_total %d\n", snapshot.Deliveries)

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
			fmt.Fprintf(&b, "muxgate_provider_requests_total{provider=%s} %d\n", label(ps.Provider), ps.Requests)
		}
	}

	b.WriteString("# HELP muxgate_provider_p95_latency_ms P95 latency in milliseconds per provider.\n")
	b.WriteString("# TYPE muxgate_provider_p95_latency_ms gauge\n")
	for _, ps := range provStats {
		if ps.Requests > 0 {
			fmt.Fprintf(&b, "muxgate_provider_p95_latency_ms{provider=%s} %d\n", label(ps.Provider), ps.P95LatencyMS)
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

// Only backslash, newline and quote have escapes in Prometheus text labels.
var escapeLabel = strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\"", "\\\"")

func label(v string) string { return "\"" + escapeLabel.Replace(v) + "\"" }

func writeOperations(b *strings.Builder, t store.Telemetry) {
	b.WriteString("# HELP muxgate_frozen New job submission is paused.\n# TYPE muxgate_frozen gauge\n")
	if t.Frozen {
		b.WriteString("muxgate_frozen 1\n")
	} else {
		b.WriteString("muxgate_frozen 0\n")
	}
	b.WriteString("# HELP muxgate_webhook_failures_total Webhooks that exhausted delivery attempts.\n# TYPE muxgate_webhook_failures_total counter\n")
	fmt.Fprintf(b, "muxgate_webhook_failures_total %d\n", t.WebhookFailures)
	b.WriteString("# HELP muxgate_usd_spent_total Recorded USD charges by project, provider and model.\n# TYPE muxgate_usd_spent_total counter\n")
	rows := make([]string, 0, len(t.Spend))
	for k, usd := range t.Spend {
		rows = append(rows, fmt.Sprintf("muxgate_usd_spent_total{project=%s,provider=%s,model=%s} %.4f\n", label(k.Project), label(k.Provider), label(k.Model), usd))
	}
	slices.Sort(rows)
	b.WriteString(strings.Join(rows, ""))
	b.WriteString("# HELP muxgate_usd_saved_total Recorded USD savings by project.\n# TYPE muxgate_usd_saved_total counter\n")
	for _, pid := range slices.Sorted(maps.Keys(t.Saved)) {
		fmt.Fprintf(b, "muxgate_usd_saved_total{project=%s} %.4f\n", label(pid), t.Saved[pid])
	}
	b.WriteString("# HELP muxgate_provider_latency_seconds Lifetime provider attempt duration excluding cache hits, simulations and budget rejects.\n# TYPE muxgate_provider_latency_seconds summary\n")
	for _, p := range slices.Sorted(maps.Keys(t.LatencyMS)) {
		samples := t.LatencyMS[p]
		slices.Sort(samples)
		var sum int64
		for _, ms := range samples {
			sum += ms
		}
		for _, q := range []float64{0.5, 0.95, 0.99} {
			n := int(math.Ceil(q*float64(len(samples)))) - 1
			fmt.Fprintf(b, "muxgate_provider_latency_seconds{provider=%s,quantile=\"%g\"} %.3f\n", label(p), q, float64(samples[n])/1000)
		}
		fmt.Fprintf(b, "muxgate_provider_latency_seconds_sum{provider=%s} %.3f\n", label(p), float64(sum)/1000)
		fmt.Fprintf(b, "muxgate_provider_latency_seconds_count{provider=%s} %d\n", label(p), len(samples))
	}
}
