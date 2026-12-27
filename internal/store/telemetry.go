package store

import (
	"maps"

	"github.com/xixihhhh/muxgate/internal/media"
)

type SpendSeries struct{ Project, Provider, Model string }
type JobSeries struct {
	Provider string
	Modality media.Modality
	Status   media.JobStatus
}
type Telemetry struct {
	Spend                                map[SpendSeries]float64
	Saved                                map[string]float64
	Jobs                                 map[JobSeries]int64
	LatencyMS                            map[string][]int64
	Lookups                              map[media.Modality]Counters
	Batches, Deliveries, WebhookFailures int
	Frozen                               bool
}

// Avoid cloning complete media requests, batches and webhook payloads on scrapes.
// The exported maps and slices have no aliases to mutable store state.
func (s *Store) Telemetry() Telemetry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap := Telemetry{
		Spend: make(map[SpendSeries]float64), Saved: make(map[string]float64),
		Jobs: make(map[JobSeries]int64), LatencyMS: make(map[string][]int64),
		Lookups: maps.Clone(s.lookups), Batches: len(s.batches), Deliveries: len(s.webhooks), Frozen: s.frozen,
	}
	for _, row := range s.ledger {
		snap.Spend[SpendSeries{row.ProjectID, row.Provider, row.Model}] += row.CostUSD
		snap.Saved[row.ProjectID] += row.SavedUSD
	}
	for _, j := range s.jobs {
		if !j.Status.IsTerminal() {
			continue
		}
		snap.Jobs[JobSeries{j.Provider, j.Modality, j.Status}]++
		if j.CacheHit || j.DryRun || j.VCRReplayed {
			continue
		}
		for _, att := range j.Attempts {
			if att.LatencyMS > 0 && att.Status != "budget_rejected" {
				snap.LatencyMS[att.Provider] = append(snap.LatencyMS[att.Provider], att.LatencyMS)
			}
		}
	}
	for _, delivery := range s.webhooks {
		if delivery.Status == "failed" {
			snap.WebhookFailures++
		}
	}
	return snap
}
