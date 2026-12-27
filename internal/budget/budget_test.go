package budget

import (
	"errors"
	"testing"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

func TestBudgetGuardReserveCommitRelease(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	g := NewGuard(config.BudgetConfig{DailyUSD: 2.0, MonthlyUSD: 10.0, PerJobUSD: 1.5}, st)

	// Per-job limit breach
	_, err = g.Reserve("j1", 1.8, nil)
	var be *ExceededError
	if !errors.As(err, &be) || be.LimitType != "per_job" {
		t.Fatalf("expected per_job breach, got %v", err)
	}

	// Reserve 1.2, then second concurrent 1.0 breaches daily cap 2.0
	r1, err := g.Reserve("j2", 1.2, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = g.Reserve("j3", 1.0, nil)
	if !errors.As(err, &be) || be.LimitType != "daily" {
		t.Fatalf("expected daily breach while r1 reserved, got %v", err)
	}

	// Release r1 frees capacity
	g.Release(r1)
	r2, err := g.Reserve("j3", 1.0, nil)
	if err != nil {
		t.Fatalf("expected reserve after release to succeed: %v", err)
	}
	if err := g.Commit(r2, store.SpendEntry{JobID: "j3", Provider: "seedance", Model: "seedance-2.5", CostUSD: 1.0}); err != nil {
		t.Fatal(err)
	}
	if status := g.Status(); status.DailySpentUSD != 1.0 || status.DailyRemainingUSD != 1.0 {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestPerProjectBudgetIsolation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_ = st.SaveProject(&media.Project{ID: "alpha", Name: "Alpha Studio", DailyLimitUSD: 1.0, MonthlyLimitUSD: 5.0, PerJobLimitUSD: 1.0})
	_ = st.SaveProject(&media.Project{ID: "beta", Name: "Beta Ads", DailyLimitUSD: 3.0, MonthlyLimitUSD: 10.0, PerJobLimitUSD: 2.0})

	g := NewGuard(config.BudgetConfig{DailyUSD: 50.0, MonthlyUSD: 500.0, PerJobUSD: 10.0}, st)

	// Exhaust alpha's $1.00 daily cap
	rA, err := g.ReserveForProject("ja1", "alpha", 0.9, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(rA, store.SpendEntry{ProjectID: "alpha", JobID: "ja1", Provider: "seedance", Model: "seedance-2.5", CostUSD: 0.9}); err != nil {
		t.Fatal(err)
	}
	_, err = g.ReserveForProject("ja2", "alpha", 0.2, nil)
	var be *ExceededError
	if !errors.As(err, &be) || be.LimitType != "daily" || be.ProjectID != "alpha" {
		t.Fatalf("expected alpha daily breach, got %v", err)
	}

	// Beta MUST remain completely isolated and succeed!
	rB, err := g.ReserveForProject("jb1", "beta", 1.5, nil)
	if err != nil {
		t.Fatalf("beta should be isolated from alpha: %v", err)
	}
	if err := g.Commit(rB, store.SpendEntry{ProjectID: "beta", JobID: "jb1", Provider: "kling", Model: "kling-3.0", CostUSD: 1.5, SavedUSD: 0.5}); err != nil {
		t.Fatal(err)
	}

	stAlpha := g.StatusForProject("alpha")
	stBeta := g.StatusForProject("beta")
	stGlobal := g.Status()
	if stAlpha.DailySpentUSD != 0.9 || stAlpha.BudgetRejections != 1 {
		t.Fatalf("unexpected alpha status: %+v", stAlpha)
	}
	if stBeta.DailySpentUSD != 1.5 || stBeta.SavedUSD != 0.5 || stBeta.DailyRemainingUSD != 1.5 {
		t.Fatalf("unexpected beta status: %+v", stBeta)
	}
	if stGlobal.DailySpentUSD != 2.4 || stGlobal.SavedUSD != 0.5 {
		t.Fatalf("unexpected global status: %+v", stGlobal)
	}
}

func TestCheckForProjectEnforcesAllCapsWithoutReservation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_ = st.SaveProject(&media.Project{ID: "dry-proj", Name: "Dry Project", DailyLimitUSD: 0.05, MonthlyLimitUSD: 1.0, PerJobLimitUSD: 0.04})
	g := NewGuard(config.BudgetConfig{DailyUSD: 50.0, MonthlyUSD: 500.0, PerJobUSD: 10.0}, st)

	if err := g.CheckForProject("dry-proj", 0.03, nil); err != nil {
		t.Fatalf("expected 0.03 within limits, got %v", err)
	}
	if status := g.StatusForProject("dry-proj"); status.ReservedUSD != 0 {
		t.Fatalf("CheckForProject must not hold reservation, got %.4f", status.ReservedUSD)
	}

	var be *ExceededError
	if err := g.CheckForProject("dry-proj", 0.045, nil); !errors.As(err, &be) || be.LimitType != "per_job" {
		t.Fatalf("expected per_job rejection, got %v", err)
	}
	maxCap := 0.02
	if err := g.CheckForProject("dry-proj", 0.03, &maxCap); !errors.As(err, &be) || be.LimitType != "max_cost_usd" {
		t.Fatalf("expected max_cost_usd rejection, got %v", err)
	}
}
