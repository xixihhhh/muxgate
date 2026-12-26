package budget

import (
	"errors"
	"testing"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/store"
)

func TestBudgetGuardReserveCommitRelease(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
