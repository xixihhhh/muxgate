package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

var ErrIdempotencyConflict = errors.New("idempotency key is already bound to a different request in this project")

type admissionKey struct{ project, key string }

// Serialize only the check/create step for the same business key. Once the
// queued job is durable, followers read its snapshot or wait for its result.
func (e *Engine) enter(ctx context.Context, k admissionKey) (func(), error) {
	for {
		e.mu.Lock()
		current, busy := e.admissions[k]
		if !busy {
			ch := make(chan struct{})
			e.admissions[k] = ch
			e.mu.Unlock()
			return sync.OnceFunc(func() {
				e.mu.Lock()
				delete(e.admissions, k)
				close(ch)
				e.mu.Unlock()
			}), nil
		}
		e.mu.Unlock()
		select {
		case <-current:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (e *Engine) effectiveMode(r media.JobRequest) media.Mode {
	if r.ModeOverride != "" {
		return r.ModeOverride
	}
	return e.cfg.Mode
}

// Each worker owns a hold. Its value and the shared committed+in-flight
// total change together, including when a pre-acceptance fallback costs more.
type batchLedger struct {
	mu   sync.Mutex
	cap  *float64
	used float64
}
type batchHold struct {
	ledger *batchLedger
	amount float64
}

func (h *batchHold) replace(pid string, amount float64) error {
	if h == nil {
		return nil
	}
	l := h.ledger
	l.mu.Lock()
	defer l.mu.Unlock()
	next := round4(l.used - h.amount + amount)
	if l.cap != nil && next > *l.cap+1e-9 {
		return &budget.ExceededError{ProjectID: pid, LimitType: "batch_max_cost_usd", EstimatedUSD: amount, LimitUSD: *l.cap,
			Message: fmt.Sprintf("batch max_cost_usd $%.4f exceeded by candidate costing $%.4f", *l.cap, amount)}
	}
	l.used = next
	h.amount = amount
	return nil
}

func (e *Engine) fundCandidate(jobID, pid string, cost float64, maxCost *float64, h *batchHold) (*budget.Reservation, error) {
	if err := h.replace(pid, cost); err != nil {
		_ = e.store.IncrProjectCounter(pid, "budget_rejections", 1)
		return nil, err
	}
	return e.budget.ReserveForProject(jobID, pid, cost, maxCost)
}

// A restarted single-writer gateway cannot assume a running submission was
// rejected. Do not resubmit it. Retain the accepted charge, or account for
// the maximum exposure if the process died during Submit itself.
func (e *Engine) recoverInterrupted() error {
	for _, j := range e.store.PendingJobs() {
		now := time.Now().UTC()
		uncertain := j.Status != media.StatusQueued && j.AcceptedAt == nil
		j.Status = media.StatusFailed
		j.CompletedAt = &now
		j.UpdatedAt = now
		j.ErrorCode = "interrupted"
		j.Error = "gateway restarted; check provider status before submitting a new order"
		if uncertain {
			j.ErrorCode = "submission_unknown"
			j.CostUSD = j.EstimatedUSD
			if err := e.store.AcceptJob(j, store.SpendEntry{Timestamp: now, ProjectID: j.ProjectID, JobID: j.ID, Model: j.Model, Provider: j.Provider, CostUSD: j.CostUSD}); err != nil {
				return err
			}
		} else if err := e.store.SaveJob(j); err != nil {
			return err
		}
	}
	return nil
}
