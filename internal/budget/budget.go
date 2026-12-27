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
	// Fallback replaces the current job's hold atomically. Restore the
	// original hold if the new candidate cannot be funded.
	previous, replacing := g.reservations[jobID]
	if replacing {
		if previous.projectID != store.NormalizeProjectID(projectID) {
			return nil, fmt.Errorf("reservation project mismatch")
		}
		delete(g.reservations, jobID)
	}
	pid, err := g.checkLimitsLocked(projectID, estimatedUSD, reqMaxCost)
	if err != nil {
		if replacing {
			g.reservations[jobID] = previous
		}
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

	// Project quotas can restrict the global ceilings, never increase them.
	global := g.store.SpendSummary()
	held := g.totalReservedLocked()
	for _, limit := range []struct {
		name      string
		cap, used float64
	}{
		{"global_per_job", g.cfg.PerJobUSD, 0},
		{"global_daily", g.cfg.DailyUSD, global.DailySpentUSD + held},
		{"global_monthly", g.cfg.MonthlyUSD, global.MonthlySpentUSD + held},
	} {
		if limit.cap > 0 && limit.used+estimatedUSD > limit.cap+1e-9 {
			_ = g.store.IncrProjectCounter(pid, "budget_rejections", 1)
			return pid, &ExceededError{ProjectID: pid, LimitType: limit.name, EstimatedUSD: round4(estimatedUSD), LimitUSD: limit.cap,
				RemainingDailyUSD:   remaining(g.cfg.DailyUSD, global.DailySpentUSD+held),
				RemainingMonthlyUSD: remaining(g.cfg.MonthlyUSD, global.MonthlySpentUSD+held),
				Message:             fmt.Sprintf("%s budget exceeded: estimated $%.4f, remaining $%.4f", limit.name, estimatedUSD, remaining(limit.cap, limit.used))}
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
	return g.commit(res, entry, nil)
}

// Accept durably converts the in-flight hold into spend before polling or
// mirroring. A failed write keeps the hold in place to fail closed.
func (g *Guard) Accept(res *Reservation, job *media.Job) error {
	entry := store.SpendEntry{Timestamp: job.UpdatedAt, ProjectID: job.ProjectID, JobID: job.ID, Provider: job.Provider, Model: job.Model, CostUSD: job.CostUSD}
	return g.commit(res, entry, job)
}

func (g *Guard) commit(res *Reservation, entry store.SpendEntry, job *media.Job) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if res == nil {
		return fmt.Errorf("missing budget reservation")
	}
	held, ok := g.reservations[res.JobID]
	if !ok || entry.JobID != res.JobID || (entry.ProjectID != "" && entry.ProjectID != held.projectID) ||
		held.projectID != res.ProjectID || held.amountUSD != res.AmountUSD || entry.CostUSD > held.amountUSD+1e-9 || entry.CostUSD < 0 {
		return fmt.Errorf("invalid or exhausted reservation for job %s", res.JobID)
	}
	entry.ProjectID = held.projectID
	var err error
	if job != nil {
		err = g.store.AcceptJob(job, entry)
	} else {
		err = g.store.RecordSpend(entry)
	}
	if err == nil {
		delete(g.reservations, res.JobID)
	}
	return err
}

// Status returns a global live snapshot of spend, savings, reservations, and cache efficiency.
func (g *Guard) Status() media.BudgetStatus {
	return g.StatusForProject("")
}

// StatusForProject returns global budget status when projectID == "", or isolated project status otherwise.
func (g *Guard) StatusForProject(projectID string) media.BudgetStatus {
	pf := strings.TrimSpace(projectID)

	g.mu.Lock()
	defer g.mu.Unlock()
	var reserved float64
	if pf == "" {
		reserved = g.totalReservedLocked()
	} else {
		reserved = g.reservedForProjectLocked(pf)
	}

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
