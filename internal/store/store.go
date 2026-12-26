package store

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

// SpendEntry records a single committed USD charge or cache savings event.
type SpendEntry struct {
	Timestamp time.Time `json:"timestamp"`
	JobID     string    `json:"job_id"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	CostUSD   float64   `json:"cost_usd"`
	SavedUSD  float64   `json:"saved_usd"`
	CacheHit  bool      `json:"cache_hit"`
	VCRReplay bool      `json:"vcr_replay"`
	DryRun    bool      `json:"dry_run"`
}

// Counters tracks lifetime gateway telemetry persisted across restarts.
type Counters struct {
	CacheHits          int64 `json:"cache_hits"`
	CacheMisses        int64 `json:"cache_misses"`
	VCRReplays         int64 `json:"vcr_replays"`
	DryRunJobs         int64 `json:"dry_run_jobs"`
	BudgetRejections   int64 `json:"budget_rejections"`
	FallbackRecoveries int64 `json:"fallback_recoveries"`
}

type walRecord struct {
	Type    string       `json:"type"` // "job" | "asset" | "spend" | "cache" | "counter"
	Job     *media.Job   `json:"job,omitempty"`
	Asset   *media.Asset `json:"asset,omitempty"`
	Spend   *SpendEntry  `json:"spend,omitempty"`
	Cache   *cacheEntry  `json:"cache,omitempty"`
	Counter *counterOp   `json:"counter,omitempty"`
}

type cacheEntry struct {
	Key   string `json:"key"`
	JobID string `json:"job_id"`
}

type counterOp struct {
	Name  string `json:"name"`
	Delta int64  `json:"delta"`
}

// Store is a pure-Go crash-safe WAL-backed persistent store requiring zero CGO or external DBs.
type Store struct {
	mu             sync.RWMutex
	dir            string
	walPath        string
	jobs           map[string]*media.Job
	jobOrder       []string
	cacheIndex     map[string]string // cacheKey -> succeeded jobID
	idempIndex     map[string]string // idempotencyKey -> jobID
	assets         map[string]*media.Asset
	ledger         []SpendEntry
	counters       Counters
	nowFunc        func() time.Time
}

// Open initializes or loads a Store from dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir %s: %w", dir, err)
	}
	s := &Store{
		dir:        dir,
		walPath:    filepath.Join(dir, "state.wal.jsonl"),
		jobs:       make(map[string]*media.Job),
		cacheIndex: make(map[string]string),
		idempIndex: make(map[string]string),
		assets:     make(map[string]*media.Asset),
		nowFunc:    time.Now,
	}
	if err := s.replayWAL(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) replayWAL() error {
	f, err := os.Open(s.walPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open wal: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec walRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// Ignore partially flushed trailing line on abrupt crash
			continue
		}
		s.applyRecordLocked(rec)
	}
	return scanner.Err()
}

func (s *Store) applyRecordLocked(rec walRecord) {
	switch rec.Type {
	case "job":
		if rec.Job == nil {
			return
		}
		cp := cloneJob(rec.Job)
		if _, exists := s.jobs[cp.ID]; !exists {
			s.jobOrder = append(s.jobOrder, cp.ID)
		}
		s.jobs[cp.ID] = cp
		if cp.IdempotencyKey != "" {
			s.idempIndex[cp.IdempotencyKey] = cp.ID
		}
		for i := range cp.Assets {
			a := cp.Assets[i]
			s.assets[a.ID] = &a
		}
	case "asset":
		if rec.Asset == nil {
			return
		}
		cp := *rec.Asset
		s.assets[cp.ID] = &cp
	case "cache":
		if rec.Cache != nil && rec.Cache.Key != "" && rec.Cache.JobID != "" {
			s.cacheIndex[rec.Cache.Key] = rec.Cache.JobID
		}
	case "spend":
		if rec.Spend != nil {
			s.ledger = append(s.ledger, *rec.Spend)
		}
	case "counter":
		if rec.Counter != nil {
			switch rec.Counter.Name {
			case "cache_hits":
				s.counters.CacheHits += rec.Counter.Delta
			case "cache_misses":
				s.counters.CacheMisses += rec.Counter.Delta
			case "vcr_replays":
				s.counters.VCRReplays += rec.Counter.Delta
			case "dry_run_jobs":
				s.counters.DryRunJobs += rec.Counter.Delta
			case "budget_rejections":
				s.counters.BudgetRejections += rec.Counter.Delta
			case "fallback_recoveries":
				s.counters.FallbackRecoveries += rec.Counter.Delta
			}
		}
	}
}

func (s *Store) appendWALLocked(rec walRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.walPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("append wal: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// SaveJob persists a job creation or state transition.
func (s *Store) SaveJob(job *media.Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneJob(job)
	rec := walRecord{Type: "job", Job: cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// GetJob fetches a copy of a job by ID.
func (s *Store) GetJob(id string) (*media.Job, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	j, ok := s.jobs[id]
	if !ok {
		return nil, false
	}
	return cloneJob(j), true
}

// GetJobByIdempotencyKey finds an existing job for an idempotency key.
func (s *Store) GetJobByIdempotencyKey(key string) (*media.Job, bool) {
	if strings.TrimSpace(key) == "" {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.idempIndex[key]
	if !ok {
		return nil, false
	}
	j, ok := s.jobs[id]
	if !ok {
		return nil, false
	}
	return cloneJob(j), true
}

// ListJobs returns jobs ordered newest-first, optionally filtered by status or modality.
func (s *Store) ListJobs(limit int, status media.JobStatus, modality media.Modality) []*media.Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*media.Job, 0, len(s.jobOrder))
	for i := len(s.jobOrder) - 1; i >= 0; i-- {
		j := s.jobs[s.jobOrder[i]]
		if j == nil {
			continue
		}
		if status != "" && j.Status != status {
			continue
		}
		if modality != "" && j.Modality != modality {
			continue
		}
		out = append(out, cloneJob(j))
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// PutCache binds a deterministic cache key to a completed job ID.
func (s *Store) PutCache(cacheKey, jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := walRecord{Type: "cache", Cache: &cacheEntry{Key: cacheKey, JobID: jobID}}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// LookupCache retrieves the cached succeeded job for cacheKey if its assets still exist.
func (s *Store) LookupCache(cacheKey string) (*media.Job, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	jobID, ok := s.cacheIndex[cacheKey]
	if !ok {
		return nil, false
	}
	j, ok := s.jobs[jobID]
	if !ok || j.Status != media.StatusSucceeded || len(j.Assets) == 0 {
		return nil, false
	}
	return cloneJob(j), true
}

// SaveAsset indexes a stored asset.
func (s *Store) SaveAsset(asset media.Asset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := asset
	rec := walRecord{Type: "asset", Asset: &cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// GetAsset returns an asset by ID.
func (s *Store) GetAsset(id string) (*media.Asset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.assets[id]
	if !ok {
		return nil, false
	}
	cp := *a
	return &cp, true
}

// SearchAssets filters assets by query (prompt/model/provider), modality, or model.
func (s *Store) SearchAssets(query string, modality media.Modality, model string, limit int) []media.Asset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	mFilter := strings.ToLower(strings.TrimSpace(model))
	out := make([]media.Asset, 0, len(s.assets))
	for _, a := range s.assets {
		if modality != "" && a.Modality != modality {
			continue
		}
		if mFilter != "" && !strings.Contains(strings.ToLower(a.Model), mFilter) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(a.Prompt + " " + a.Model + " " + a.Provider + " " + a.ID)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b media.Asset) int {
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.Before(b.CreatedAt) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// RecordSpend appends a ledger event (cost or cache savings).
func (s *Store) RecordSpend(entry SpendEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.Timestamp.IsZero() {
		entry.Timestamp = s.nowFunc().UTC()
	}
	cp := entry
	rec := walRecord{Type: "spend", Spend: &cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// IncrCounter atomically persists a counter increment.
func (s *Store) IncrCounter(name string, delta int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := walRecord{Type: "counter", Counter: &counterOp{Name: name, Delta: delta}}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// SpendSummary returns aggregated spend & savings numbers as of now.
type SpendSummary struct {
	DailySpentUSD   float64
	MonthlySpentUSD float64
	TotalSpentUSD   float64
	SavedUSD        float64
	TotalJobs       int64
	Counters        Counters
}

func (s *Store) SpendSummary() SpendSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.nowFunc().UTC()
	y, m, d := now.Date()
	var daily, monthly, total, saved float64
	for _, e := range s.ledger {
		ts := e.Timestamp.UTC()
		ey, em, ed := ts.Date()
		total += e.CostUSD
		saved += e.SavedUSD
		if ey == y && em == m {
			monthly += e.CostUSD
			if ed == d {
				daily += e.CostUSD
			}
		}
	}
	return SpendSummary{
		DailySpentUSD:   round4(daily),
		MonthlySpentUSD: round4(monthly),
		TotalSpentUSD:   round4(total),
		SavedUSD:        round4(saved),
		TotalJobs:       int64(len(s.jobs)),
		Counters:        s.counters,
	}
}

// ActiveJobCount returns count of jobs currently queued, running, or mirroring.
func (s *Store) ActiveJobCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, j := range s.jobs {
		if !j.Status.IsTerminal() {
			n++
		}
	}
	return n
}

func cloneJob(j *media.Job) *media.Job {
	if j == nil {
		return nil
	}
	cp := *j
	if j.Assets != nil {
		cp.Assets = make([]media.Asset, len(j.Assets))
		copy(cp.Assets, j.Assets)
	}
	if j.Attempts != nil {
		cp.Attempts = make([]media.Attempt, len(j.Attempts))
		copy(cp.Attempts, j.Attempts)
	}
	if j.Request.ReferenceURLs != nil {
		cp.Request.ReferenceURLs = append([]string(nil), j.Request.ReferenceURLs...)
	}
	if j.Request.FallbackModels != nil {
		cp.Request.FallbackModels = append([]string(nil), j.Request.FallbackModels...)
	}
	return &cp
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
