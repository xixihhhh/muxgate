package server

import (
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.engine.Budget().Status()
	active := s.engine.Store().ActiveJobCount()
	cassettes := s.engine.VCR().Count()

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
	fmt.Fprintf(&b, "muxgate_jobs_active %d\n", active)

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

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
