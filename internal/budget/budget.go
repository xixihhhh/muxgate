package budget

import (
	"fmt"
	"math"
	"sync"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

// ExceededError is returned whenever a hard USD budget limit prevents an upstream API call.
type ExceededError struct {
	LimitType           string  `json:"limit_type"` // "per_job" | "max_cost_usd" | "daily" | "monthly"
	EstimatedUSD        float64 `json:"estimated_usd"`
	LimitUSD            float64 `json:"limit_usd"`
	RemainingDailyUSD   float64 `json:"remaining_daily_usd"`
	RemainingMonthlyUSD float64 `json:"remaining_monthly_usd"`
	Message             string  `json:"message"`
}

func (e *ExceededError) Error() string {
	return e.Message
}

// Reservation represents an in-flight USD budget hold.
type Reservation struct {
	JobID     string
	AmountUSD float64
}

// Guard enforces hard USD spending limits across concurrent jobs.
type Guard struct {
	mu           sync.Mutex
	cfg          config.BudgetConfig
	store        *store.Store
	reservations map[string]float64
}

func NewGuard(cfg config.BudgetConfig, st *store.Store) *Guard {
	return &Guard{
		cfg:          cfg,
		store:        st,
		reservations: make(map[string]float64),
	}
}

// Reserve atomically verifies per-job, max_cost_usd, daily, and monthly caps and reserves estimatedUSD.
func (g *Guard) Reserve(jobID string, estimatedUSD float64, reqMaxCost *float64) (*Reservation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if estimatedUSD < 0 {
		estimatedUSD = 0
	}

	summary := g.store.SpendSummary()
	reserved := g.totalReservedLocked()
	remDaily := remaining(g.cfg.DailyUSD, summary.DailySpentUSD+reserved)
	remMonthly := remaining(g.cfg.MonthlyUSD, summary.MonthlySpentUSD+reserved)

	if reqMaxCost != nil && *reqMaxCost >= 0 && estimatedUSD > *reqMaxCost+1e-9 {
		_ = g.store.IncrCounter("budget_rejections", 1)
		return nil, &ExceededError{
			LimitType:           "max_cost_usd",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(*reqMaxCost),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("estimated cost $%.4f exceeds request max_cost_usd $%.4f", estimatedUSD, *reqMaxCost),
		}
	}

	if g.cfg.PerJobUSD > 0 && estimatedUSD > g.cfg.PerJobUSD+1e-9 {
		_ = g.store.IncrCounter("budget_rejections", 1)
		return nil, &ExceededError{
			LimitType:           "per_job",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(g.cfg.PerJobUSD),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("estimated cost $%.4f exceeds per-job limit $%.4f", estimatedUSD, g.cfg.PerJobUSD),
		}
	}

	if g.cfg.DailyUSD > 0 && summary.DailySpentUSD+reserved+estimatedUSD > g.cfg.DailyUSD+1e-9 {
		_ = g.store.IncrCounter("budget_rejections", 1)
		return nil, &ExceededError{
			LimitType:           "daily",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(g.cfg.DailyUSD),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("daily budget exceeded: estimated $%.4f, remaining daily budget $%.4f of $%.2f", estimatedUSD, remDaily, g.cfg.DailyUSD),
		}
	}

	if g.cfg.MonthlyUSD > 0 && summary.MonthlySpentUSD+reserved+estimatedUSD > g.cfg.MonthlyUSD+1e-9 {
		_ = g.store.IncrCounter("budget_rejections", 1)
		return nil, &ExceededError{
			LimitType:           "monthly",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(g.cfg.MonthlyUSD),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("monthly budget exceeded: estimated $%.4f, remaining monthly budget $%.4f of $%.2f", estimatedUSD, remMonthly, g.cfg.MonthlyUSD),
		}
	}

	g.reservations[jobID] = estimatedUSD
	return &Reservation{JobID: jobID, AmountUSD: estimatedUSD}, nil
}

// Release frees an in-flight reservation without charging spend (e.g. failed/cancelled job).
func (g *Guard) Release(res *Reservation) {
	if res == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.reservations, res.JobID)
}

// Commit finalizes a reservation and records actual spend in the persistent ledger.
func (g *Guard) Commit(res *Reservation, entry store.SpendEntry) error {
	g.mu.Lock()
	if res != nil {
		delete(g.reservations, res.JobID)
	}
	g.mu.Unlock()
	return g.store.RecordSpend(entry)
}

// Status returns a live snapshot of spend, savings, reservations, and cache efficiency.
func (g *Guard) Status() media.BudgetStatus {
	g.mu.Lock()
	reserved := g.totalReservedLocked()
	g.mu.Unlock()

	s := g.store.SpendSummary()
	hitRate := 0.0
	if totalLookups := s.Counters.CacheHits + s.Counters.CacheMisses; totalLookups > 0 {
		hitRate = round4(float64(s.Counters.CacheHits) / float64(totalLookups))
	}

	return media.BudgetStatus{
		DailyLimitUSD:       round4(g.cfg.DailyUSD),
		MonthlyLimitUSD:     round4(g.cfg.MonthlyUSD),
		PerJobLimitUSD:      round4(g.cfg.PerJobUSD),
		DailySpentUSD:       s.DailySpentUSD,
		MonthlySpentUSD:     s.MonthlySpentUSD,
		TotalSpentUSD:       s.TotalSpentUSD,
		ReservedUSD:         round4(reserved),
		DailyRemainingUSD:   remaining(g.cfg.DailyUSD, s.DailySpentUSD+reserved),
		MonthlyRemainingUSD: remaining(g.cfg.MonthlyUSD, s.MonthlySpentUSD+reserved),
		SavedUSD:            s.SavedUSD,
		CacheHits:           s.Counters.CacheHits,
		CacheMisses:         s.Counters.CacheMisses,
		CacheHitRate:        hitRate,
		TotalJobs:           s.TotalJobs,
		VCRReplays:          s.Counters.VCRReplays,
		DryRunJobs:          s.Counters.DryRunJobs,
		BudgetRejections:    s.Counters.BudgetRejections,
		FallbackRecoveries:  s.Counters.FallbackRecoveries,
	}
}

func (g *Guard) totalReservedLocked() float64 {
	sum := 0.0
	for _, v := range g.reservations {
		sum += v
	}
	return sum
}

func remaining(limit, used float64) float64 {
	if limit <= 0 {
		return -1 // unlimited
	}
	rem := limit - used
	if rem < 0 {
		return 0
	}
	return round4(rem)
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
