package budget

import (
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

// ExceededError is returned whenever a hard USD budget limit prevents an upstream API call.
type ExceededError struct {
	ProjectID           string  `json:"project_id,omitempty"`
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

// Reservation represents an in-flight USD budget hold scoped to a project.
type Reservation struct {
	JobID     string
	ProjectID string
	AmountUSD float64
}

type resEntry struct {
	projectID string
	amountUSD float64
}

// Guard enforces hard USD spending limits globally and per-project across concurrent jobs.
type Guard struct {
	mu           sync.Mutex
	cfg          config.BudgetConfig
	store        *store.Store
	reservations map[string]resEntry
}

func NewGuard(cfg config.BudgetConfig, st *store.Store) *Guard {
	return &Guard{
		cfg:          cfg,
		store:        st,
		reservations: make(map[string]resEntry),
	}
}

func (g *Guard) limitsForProject(projectID string) (daily, monthly, perJob float64) {
	pid := store.NormalizeProjectID(projectID)
	if proj, ok := g.store.GetProject(pid); ok {
		daily = proj.DailyLimitUSD
		monthly = proj.MonthlyLimitUSD
		perJob = proj.PerJobLimitUSD
		if perJob <= 0 {
			perJob = g.cfg.PerJobUSD
		}
		return daily, monthly, perJob
	}
	return g.cfg.DailyUSD, g.cfg.MonthlyUSD, g.cfg.PerJobUSD
}

// Reserve atomically verifies limits for the default project and reserves estimatedUSD.
func (g *Guard) Reserve(jobID string, estimatedUSD float64, reqMaxCost *float64) (*Reservation, error) {
	return g.ReserveForProject(jobID, store.DefaultProjectID, estimatedUSD, reqMaxCost)
}

// CheckForProject verifies per-job, max_cost_usd, daily, and monthly caps isolated to projectID
// without adding an in-flight reservation (used by dry-run mode so project budget guardrails stay active).
func (g *Guard) CheckForProject(projectID string, estimatedUSD float64, reqMaxCost *float64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, err := g.checkLimitsLocked(projectID, estimatedUSD, reqMaxCost)
	return err
}

// ReserveForProject atomically verifies per-job, max_cost_usd, daily, and monthly caps
// isolated to projectID and reserves estimatedUSD.
func (g *Guard) ReserveForProject(jobID, projectID string, estimatedUSD float64, reqMaxCost *float64) (*Reservation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if estimatedUSD < 0 {
		estimatedUSD = 0
	}
	pid, err := g.checkLimitsLocked(projectID, estimatedUSD, reqMaxCost)
	if err != nil {
		return nil, err
	}

	g.reservations[jobID] = resEntry{projectID: pid, amountUSD: estimatedUSD}
	return &Reservation{JobID: jobID, ProjectID: pid, AmountUSD: estimatedUSD}, nil
}

func (g *Guard) checkLimitsLocked(projectID string, estimatedUSD float64, reqMaxCost *float64) (string, error) {
	if estimatedUSD < 0 {
		estimatedUSD = 0
	}
	pid := store.NormalizeProjectID(projectID)
	dailyCap, monthlyCap, perJobCap := g.limitsForProject(pid)

	summary := g.store.SpendSummaryForProject(pid)
	reserved := g.reservedForProjectLocked(pid)
	remDaily := remaining(dailyCap, summary.DailySpentUSD+reserved)
	remMonthly := remaining(monthlyCap, summary.MonthlySpentUSD+reserved)

	if reqMaxCost != nil && *reqMaxCost >= 0 && estimatedUSD > *reqMaxCost+1e-9 {
		_ = g.store.IncrProjectCounter(pid, "budget_rejections", 1)
		return pid, &ExceededError{
			ProjectID:           pid,
			LimitType:           "max_cost_usd",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(*reqMaxCost),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("estimated cost $%.4f exceeds request max_cost_usd $%.4f", estimatedUSD, *reqMaxCost),
		}
	}

	if perJobCap > 0 && estimatedUSD > perJobCap+1e-9 {
		_ = g.store.IncrProjectCounter(pid, "budget_rejections", 1)
		return pid, &ExceededError{
			ProjectID:           pid,
			LimitType:           "per_job",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(perJobCap),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("estimated cost $%.4f exceeds per-job limit $%.4f (project %s)", estimatedUSD, perJobCap, pid),
		}
	}

	if dailyCap > 0 && summary.DailySpentUSD+reserved+estimatedUSD > dailyCap+1e-9 {
		_ = g.store.IncrProjectCounter(pid, "budget_rejections", 1)
		return pid, &ExceededError{
			ProjectID:           pid,
			LimitType:           "daily",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(dailyCap),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("daily budget exceeded for project %s: estimated $%.4f, remaining daily budget $%.4f of $%.2f", pid, estimatedUSD, remDaily, dailyCap),
		}
	}

	if monthlyCap > 0 && summary.MonthlySpentUSD+reserved+estimatedUSD > monthlyCap+1e-9 {
		_ = g.store.IncrProjectCounter(pid, "budget_rejections", 1)
		return pid, &ExceededError{
			ProjectID:           pid,
			LimitType:           "monthly",
			EstimatedUSD:        round4(estimatedUSD),
			LimitUSD:            round4(monthlyCap),
			RemainingDailyUSD:   remDaily,
			RemainingMonthlyUSD: remMonthly,
			Message:             fmt.Sprintf("monthly budget exceeded for project %s: estimated $%.4f, remaining monthly budget $%.4f of $%.2f", pid, estimatedUSD, remMonthly, monthlyCap),
		}
	}

	return pid, nil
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
		if entry.ProjectID == "" {
			entry.ProjectID = res.ProjectID
		}
	}
	g.mu.Unlock()
	return g.store.RecordSpend(entry)
}

// Status returns a global live snapshot of spend, savings, reservations, and cache efficiency.
func (g *Guard) Status() media.BudgetStatus {
	return g.StatusForProject("")
}

// StatusForProject returns global budget status when projectID == "", or isolated project status otherwise.
func (g *Guard) StatusForProject(projectID string) media.BudgetStatus {
	pf := strings.TrimSpace(projectID)

	g.mu.Lock()
	var reserved float64
	if pf == "" {
		reserved = g.totalReservedLocked()
	} else {
		reserved = g.reservedForProjectLocked(pf)
	}
	g.mu.Unlock()

	var dailyCap, monthlyCap, perJobCap float64
	if pf == "" {
		dailyCap, monthlyCap, perJobCap = g.cfg.DailyUSD, g.cfg.MonthlyUSD, g.cfg.PerJobUSD
	} else {
		dailyCap, monthlyCap, perJobCap = g.limitsForProject(pf)
	}

	s := g.store.SpendSummaryForProject(pf)
	hitRate := 0.0
	if totalLookups := s.Counters.CacheHits + s.Counters.CacheMisses; totalLookups > 0 {
		hitRate = round4(float64(s.Counters.CacheHits) / float64(totalLookups))
	}

	return media.BudgetStatus{
		ProjectID:           pf,
		DailyLimitUSD:       round4(dailyCap),
		MonthlyLimitUSD:     round4(monthlyCap),
		PerJobLimitUSD:      round4(perJobCap),
		DailySpentUSD:       s.DailySpentUSD,
		MonthlySpentUSD:     s.MonthlySpentUSD,
		TotalSpentUSD:       s.TotalSpentUSD,
		ReservedUSD:         round4(reserved),
		DailyRemainingUSD:   remaining(dailyCap, s.DailySpentUSD+reserved),
		MonthlyRemainingUSD: remaining(monthlyCap, s.MonthlySpentUSD+reserved),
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
		sum += v.amountUSD
	}
	return sum
}

func (g *Guard) reservedForProjectLocked(projectID string) float64 {
	pid := store.NormalizeProjectID(projectID)
	sum := 0.0
	for _, v := range g.reservations {
		if v.projectID == pid {
			sum += v.amountUSD
		}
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
