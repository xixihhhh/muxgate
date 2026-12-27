package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

const DefaultProjectID = "default"

// NormalizeProjectID returns DefaultProjectID when raw is empty.
func NormalizeProjectID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultProjectID
	}
	return s
}

// SpendEntry records a single committed USD charge or cache savings event.
type SpendEntry struct {
	Timestamp time.Time `json:"timestamp"`
	ProjectID string    `json:"project_id,omitempty"`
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

type idempotencyKey struct{ project, key string }

var ErrDuplicateKey = errors.New("idempotency key already reserved in this project")

type batchProgress struct {
	ID            string          `json:"id"`
	Item          media.BatchItem `json:"item"`
	Completed     int             `json:"completed"`
	Succeeded     int             `json:"succeeded"`
	Failed        int             `json:"failed"`
	Cached        int             `json:"cached"`
	BudgetTripped bool            `json:"budget_tripped"`
	EstimatedUSD  float64         `json:"estimated_usd"`
	CostUSD       float64         `json:"cost_usd"`
	SavedUSD      float64         `json:"saved_usd"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

type walRecord struct {
	Frozen      bool                   `json:"frozen,omitempty"`
	ProjectKeys []string               `json:"project_keys,omitempty"`
	Progress    *batchProgress         `json:"progress,omitempty"`
	Type        string                 `json:"type"` // "job" | "asset" | "asset_delete" | "spend" | "cache" | "counter" | "project" | "batch" | "webhook"
	Job         *media.Job             `json:"job,omitempty"`
	Asset       *media.Asset           `json:"asset,omitempty"`
	AssetDelete string                 `json:"asset_delete,omitempty"`
	Spend       *SpendEntry            `json:"spend,omitempty"`
	Cache       *cacheEntry            `json:"cache,omitempty"`
	Counter     *counterOp             `json:"counter,omitempty"`
	Project     *media.Project         `json:"project,omitempty"`
	Batch       *media.Batch           `json:"batch,omitempty"`
	Webhook     *media.WebhookDelivery `json:"webhook,omitempty"`
}

type cacheEntry struct {
	Key   string `json:"key"`
	JobID string `json:"job_id"`
}

type counterOp struct {
	Modality  media.Modality `json:"modality,omitempty"`
	ProjectID string         `json:"project_id,omitempty"`
	Name      string         `json:"name"`
	Delta     int64          `json:"delta"`
}

// Store is a pure-Go crash-safe WAL-backed persistent store requiring zero CGO or external DBs.
type Store struct {
	lookups         map[media.Modality]Counters
	frozen          bool
	ledger          []SpendEntry
	mu              sync.RWMutex
	dir             string
	walPath         string
	writer          *os.File
	jobs            map[string]*media.Job
	jobOrder        []string
	cacheIndex      map[string]string // cacheKey -> succeeded jobID
	idempIndex      map[idempotencyKey]string
	assets          map[string]*media.Asset
	projects        map[string]*media.Project
	projectOrder    []string
	batches         map[string]*media.Batch
	batchOrder      []string
	webhooks        map[string]*media.WebhookDelivery
	webhookOrder    []string
	totals          map[string]*spendTotals
	counters        Counters
	projectCounters map[string]*Counters
	nowFunc         func() time.Time
}

// Open initializes or loads a Store from dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir %s: %w", dir, err)
	}
	// Acquire before WAL replay, which can repair a torn last record.
	writer, err := lockWriter(filepath.Join(dir, ".muxgate.lock"))
	if err != nil {
		return nil, fmt.Errorf("cannot lock data directory %q for writing (another MuxGate writer may be running): %w", dir, err)
	}
	s := &Store{
		writer:          writer,
		dir:             dir,
		walPath:         filepath.Join(dir, "state.wal.jsonl"),
		jobs:            make(map[string]*media.Job),
		cacheIndex:      make(map[string]string),
		idempIndex:      make(map[idempotencyKey]string),
		assets:          make(map[string]*media.Asset),
		projects:        make(map[string]*media.Project),
		batches:         make(map[string]*media.Batch),
		webhooks:        make(map[string]*media.WebhookDelivery),
		projectCounters: make(map[string]*Counters),
		totals:          make(map[string]*spendTotals),
		nowFunc:         time.Now,
	}
	if err := s.replayWAL(); err != nil {
		_ = writer.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the writer lock. Subsequent writes fail, even after a
// different process opens the directory.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer == nil {
		return nil
	}
	err := s.writer.Close()
	s.writer = nil
	return err
}

func (s *Store) replayWAL() error {
	f, err := os.OpenFile(s.walPath, os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open wal: %w", err)
	}
	defer f.Close()

	// Each committed record ends with a newline. Remove only a torn last
	// write before appending again. A damaged complete entry must not silently
	// drop an idempotency key or a charge.
	reader := bufio.NewReader(f)
	var offset int64
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			if len(line) != 0 {
				if err := f.Truncate(offset); err != nil {
					return fmt.Errorf("truncate torn WAL: %w", err)
				}
				return f.Sync()
			}
			return nil
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var rec walRecord
			if err := json.Unmarshal(line, &rec); err != nil {
				return fmt.Errorf("invalid WAL record at byte %d: %w", offset, err)
			}
			s.applyRecordLocked(rec)
		}
		offset += int64(len(line))
	}
}

func (s *Store) applyRecordLocked(rec walRecord) {
	switch rec.Type {
	case "freeze":
		s.frozen = rec.Frozen
	case "accepted":
		s.applyRecordLocked(walRecord{Type: "job", Job: rec.Job})
		s.applyRecordLocked(walRecord{Type: "spend", Spend: rec.Spend})
	case "job":
		if rec.Job == nil {
			return
		}
		cp := cloneJob(rec.Job)
		cp.ProjectID = NormalizeProjectID(cp.ProjectID)
		if _, exists := s.jobs[cp.ID]; !exists {
			s.jobOrder = append(s.jobOrder, cp.ID)
			s.totalsLocked(cp.ProjectID).jobs++
			s.totalsLocked("").jobs++
		}
		s.jobs[cp.ID] = cp
		if cp.IdempotencyKey != "" {
			s.idempIndex[idempotencyKey{cp.ProjectID, cp.IdempotencyKey}] = cp.ID
		}
		for i := range cp.Assets {
			a := cp.Assets[i]
			if a.ProjectID == "" {
				a.ProjectID = cp.ProjectID
			}
			if a.Source == "" {
				a.Source = "generated"
			}
			s.assets[a.ID] = &a
		}
	case "asset":
		if rec.Asset == nil {
			return
		}
		cp := *rec.Asset
		cp.ProjectID = NormalizeProjectID(cp.ProjectID)
		if cp.Source == "" {
			cp.Source = "generated"
		}
		s.assets[cp.ID] = &cp
	case "asset_delete":
		if rec.AssetDelete != "" {
			delete(s.assets, rec.AssetDelete)
		}
	case "cache":
		if rec.Cache != nil && rec.Cache.Key != "" && rec.Cache.JobID != "" {
			s.cacheIndex[rec.Cache.Key] = rec.Cache.JobID
		}
	case "spend":
		if rec.Spend != nil {
			cp := *rec.Spend
			cp.ProjectID = NormalizeProjectID(cp.ProjectID)
			cp.Timestamp = cp.Timestamp.UTC()
			s.ledger = append(s.ledger, cp)
			s.totalsLocked(cp.ProjectID).record(cp)
			s.totalsLocked("").record(cp)
		}
	case "counter":
		if rec.Counter != nil {
			applyCounter(&s.counters, rec.Counter.Name, rec.Counter.Delta)
			if rec.Counter.Name == "cache_hits" || rec.Counter.Name == "cache_misses" {
				if s.lookups == nil {
					s.lookups = make(map[media.Modality]Counters)
				}
				m := rec.Counter.Modality
				if m == "" {
					m = "unknown"
				}
				current := s.lookups[m]
				applyCounter(&current, rec.Counter.Name, rec.Counter.Delta)
				s.lookups[m] = current
			}
			pid := NormalizeProjectID(rec.Counter.ProjectID)
			pc := s.projectCounters[pid]
			if pc == nil {
				pc = &Counters{}
				s.projectCounters[pid] = pc
			}
			applyCounter(pc, rec.Counter.Name, rec.Counter.Delta)
		}
	case "project":
		if rec.Project == nil || rec.Project.ID == "" {
			return
		}
		cp := *rec.Project
		cp.KeyDigests = slices.Clone(rec.ProjectKeys)
		if cp.APIKey != "" || cp.APIKeys != nil {
			cp.KeyDigests = projectKeys(&cp)
		}
		cp.APIKey = ""
		cp.APIKeys = nil
		if _, exists := s.projects[cp.ID]; !exists {
			s.projectOrder = append(s.projectOrder, cp.ID)
		}
		s.projects[cp.ID] = &cp
	case "batch_progress":
		if p := rec.Progress; p != nil {
			if b := s.batches[p.ID]; b != nil && p.Item.Index >= 0 && p.Item.Index < len(b.Items) {
				b.Items[p.Item.Index] = p.Item
				b.Completed, b.Succeeded, b.Failed, b.Cached = p.Completed, p.Succeeded, p.Failed, p.Cached
				b.EstimatedUSD, b.CostUSD, b.SavedUSD = p.EstimatedUSD, p.CostUSD, p.SavedUSD
				b.BudgetTripped, b.UpdatedAt = p.BudgetTripped, p.UpdatedAt
			}
		}
	case "batch":
		if rec.Batch == nil || rec.Batch.ID == "" {
			return
		}
		cp := cloneBatch(rec.Batch)
		cp.ProjectID = NormalizeProjectID(cp.ProjectID)
		if _, exists := s.batches[cp.ID]; !exists {
			s.batchOrder = append(s.batchOrder, cp.ID)
		}
		s.batches[cp.ID] = cp
	case "webhook":
		if rec.Webhook == nil || rec.Webhook.ID == "" {
			return
		}
		cp := cloneWebhook(rec.Webhook)
		cp.ProjectID = NormalizeProjectID(cp.ProjectID)
		if _, exists := s.webhooks[cp.ID]; !exists {
			s.webhookOrder = append(s.webhookOrder, cp.ID)
		}
		s.webhooks[cp.ID] = cp
	}
}

func applyCounter(c *Counters, name string, delta int64) {
	switch name {
	case "cache_hits":
		c.CacheHits += delta
	case "cache_misses":
		c.CacheMisses += delta
	case "vcr_replays":
		c.VCRReplays += delta
	case "dry_run_jobs":
		c.DryRunJobs += delta
	case "budget_rejections":
		c.BudgetRejections += delta
	case "fallback_recoveries":
		c.FallbackRecoveries += delta
	}
}

func (s *Store) appendWALLocked(rec walRecord) error {
	if s.writer == nil {
		return os.ErrClosed
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.walPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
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
	return s.saveJob(job, nil)
}

// AcceptJob records provider acceptance and the matching conservative charge
// in one fsynced WAL entry. A restart can observe both facts or neither.
func (s *Store) AcceptJob(job *media.Job, entry SpendEntry) error {
	return s.saveJob(job, &entry)
}

func (s *Store) saveJob(job *media.Job, entry *SpendEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen && s.jobs[job.ID] == nil && entry == nil {
		return ErrFrozen
	}
	cp := cloneJob(job)
	cp.ProjectID = NormalizeProjectID(cp.ProjectID)
	if cp.IdempotencyKey != "" {
		if owner, ok := s.idempIndex[idempotencyKey{cp.ProjectID, cp.IdempotencyKey}]; ok && owner != cp.ID {
			return ErrDuplicateKey
		}
	}
	rec := walRecord{Type: "job", Job: cp}
	if entry != nil {
		if prev := s.jobs[cp.ID]; prev != nil && prev.AcceptedAt != nil {
			return fmt.Errorf("job %s already accepted", cp.ID)
		}
		rec.Type = "accepted"
		rec.Spend = entry
	}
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
	return s.GetProjectJobByIdempotencyKey(DefaultProjectID, key)
}

func (s *Store) GetProjectJobByIdempotencyKey(projectID, key string) (*media.Job, bool) {
	if strings.TrimSpace(key) == "" {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.idempIndex[idempotencyKey{NormalizeProjectID(projectID), key}]
	if !ok {
		return nil, false
	}
	j, ok := s.jobs[id]
	if !ok {
		return nil, false
	}
	return cloneJob(j), true
}

// PendingJobs returns nonterminal records for startup reconciliation.
func (s *Store) PendingJobs() []*media.Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var pending []*media.Job
	for _, j := range s.jobs {
		if !j.Status.IsTerminal() {
			pending = append(pending, cloneJob(j))
		}
	}
	return pending
}

// ListJobs returns jobs ordered newest-first, optionally filtered by status or modality.
func (s *Store) ListJobs(limit int, status media.JobStatus, modality media.Modality) []*media.Job {
	return s.ListJobsFiltered(limit, status, modality, "")
}

// ListJobsFiltered returns jobs ordered newest-first with optional status, modality, and project filters.
func (s *Store) ListJobsFiltered(limit int, status media.JobStatus, modality media.Modality, projectID string) []*media.Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pf := strings.TrimSpace(projectID)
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
		if pf != "" && NormalizeProjectID(j.ProjectID) != pf {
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
	cp.ProjectID = NormalizeProjectID(cp.ProjectID)
	rec := walRecord{Type: "asset", Asset: &cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// DeleteAsset removes an asset from the persistent index.
func (s *Store) DeleteAsset(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.assets[id]; !ok {
		return os.ErrNotExist
	}
	rec := walRecord{Type: "asset_delete", AssetDelete: id}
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
	return s.SearchAssetsFiltered(query, modality, model, "", "", limit)
}

// SearchAssetsFiltered filters assets by query, modality, model, project, and source ("upload"|"generated").
func (s *Store) SearchAssetsFiltered(query string, modality media.Modality, model, projectID, source string, limit int) []media.Asset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	mFilter := strings.ToLower(strings.TrimSpace(model))
	pFilter := strings.TrimSpace(projectID)
	srcFilter := strings.ToLower(strings.TrimSpace(source))
	out := make([]media.Asset, 0, len(s.assets))
	for _, a := range s.assets {
		if modality != "" && a.Modality != modality {
			continue
		}
		if mFilter != "" && !strings.Contains(strings.ToLower(a.Model), mFilter) {
			continue
		}
		if pFilter != "" && NormalizeProjectID(a.ProjectID) != pFilter {
			continue
		}
		if srcFilter != "" && strings.ToLower(a.Source) != srcFilter {
			continue
		}
		if q != "" {
			hay := strings.ToLower(a.Prompt + " " + a.Model + " " + a.Provider + " " + a.ID + " " + a.Filename + " " + a.SHA256)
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

// SaveProject creates or updates a multi-tenant project record.
func (s *Store) SaveProject(p *media.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys, err := s.projectCredentialsLocked(p)
	if err != nil {
		return err
	}
	cp := *p
	cp.APIKey = ""
	cp.APIKeys = nil
	rec := walRecord{Type: "project", Project: &cp, ProjectKeys: keys}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// GetProject fetches a project by ID.
func (s *Store) GetProject(id string) (*media.Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.projects[strings.TrimSpace(id)]
	if !ok {
		return nil, false
	}
	return cloneProject(p), true
}

// GetProjectByAPIKey finds a project matching a non-empty API key.
func (s *Store) GetProjectByAPIKey(key string) (*media.Project, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	digest := keyDigest(key)
	for _, p := range s.projects {
		if matchesKey(p, digest) {
			return cloneProject(p), true
		}
	}
	return nil, false
}

// ListProjects returns all persisted projects in creation order.
func (s *Store) ListProjects() []*media.Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*media.Project, 0, len(s.projectOrder))
	for _, id := range s.projectOrder {
		if p, ok := s.projects[id]; ok {
			out = append(out, cloneProject(p))
		}
	}
	return out
}

// SaveBatchProgress logs one changed item instead of copying the complete
// item array and source manifest after every worker completion.
func (s *Store) SaveBatchProgress(b *media.Batch, index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &batchProgress{
		ID: b.ID, Item: b.Items[index], Completed: b.Completed, Succeeded: b.Succeeded, Failed: b.Failed, Cached: b.Cached,
		BudgetTripped: b.BudgetTripped, EstimatedUSD: b.EstimatedUSD, CostUSD: b.CostUSD, SavedUSD: b.SavedUSD, UpdatedAt: b.UpdatedAt,
	}
	rec := walRecord{Type: "batch_progress", Progress: p}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// SaveBatch persists a batch state transition.
func (s *Store) SaveBatch(b *media.Batch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen && s.batches[b.ID] == nil {
		return ErrFrozen
	}
	cp := cloneBatch(b)
	cp.ProjectID = NormalizeProjectID(cp.ProjectID)
	rec := walRecord{Type: "batch", Batch: cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// GetBatch returns a copy of a batch by ID.
func (s *Store) GetBatch(id string) (*media.Batch, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.batches[id]
	if !ok {
		return nil, false
	}
	return cloneBatch(b), true
}

// ListBatches returns batches ordered newest-first.
func (s *Store) ListBatches(limit int, status media.BatchStatus, projectID string) []*media.Batch {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pf := strings.TrimSpace(projectID)
	out := make([]*media.Batch, 0, len(s.batchOrder))
	for i := len(s.batchOrder) - 1; i >= 0; i-- {
		b := s.batches[s.batchOrder[i]]
		if b == nil {
			continue
		}
		if status != "" && b.Status != status {
			continue
		}
		if pf != "" && NormalizeProjectID(b.ProjectID) != pf {
			continue
		}
		out = append(out, cloneBatch(b))
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// SaveWebhookDelivery persists a webhook delivery attempt/result.
func (s *Store) SaveWebhookDelivery(d *media.WebhookDelivery) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneWebhook(d)
	cp.ProjectID = NormalizeProjectID(cp.ProjectID)
	rec := walRecord{Type: "webhook", Webhook: cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// ListWebhookDeliveries returns webhook deliveries ordered newest-first.
func (s *Store) ListWebhookDeliveries(limit int, event, status, projectID string) []*media.WebhookDelivery {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ef := strings.ToLower(strings.TrimSpace(event))
	sf := strings.ToLower(strings.TrimSpace(status))
	pf := strings.TrimSpace(projectID)
	out := make([]*media.WebhookDelivery, 0, len(s.webhookOrder))
	for i := len(s.webhookOrder) - 1; i >= 0; i-- {
		d := s.webhooks[s.webhookOrder[i]]
		if d == nil {
			continue
		}
		if ef != "" && !strings.Contains(strings.ToLower(d.Event), ef) {
			continue
		}
		if sf != "" && strings.ToLower(d.Status) != sf {
			continue
		}
		if pf != "" && NormalizeProjectID(d.ProjectID) != pf {
			continue
		}
		out = append(out, cloneWebhook(d))
		if limit > 0 && len(out) >= limit {
			break
		}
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
	entry.ProjectID = NormalizeProjectID(entry.ProjectID)
	cp := entry
	rec := walRecord{Type: "spend", Spend: &cp}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// IncrCounter atomically persists a counter increment for the default project.
func (s *Store) IncrCounter(name string, delta int64) error {
	return s.IncrProjectCounter(DefaultProjectID, name, delta)
}

// IncrProjectCounter atomically persists a counter increment attributed to projectID.
func (s *Store) IncrProjectCounter(projectID, name string, delta int64) error {
	return s.addCounter(projectID, name, delta, "")
}
func (s *Store) RecordLookup(projectID string, modality media.Modality, hit bool) error {
	name := "cache_misses"
	if hit {
		name = "cache_hits"
	}
	return s.addCounter(projectID, name, 1, modality)
}
func (s *Store) addCounter(projectID, name string, delta int64, modality media.Modality) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := walRecord{Type: "counter", Counter: &counterOp{
		Modality:  modality,
		ProjectID: NormalizeProjectID(projectID),
		Name:      name,
		Delta:     delta,
	}}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

// Rebuilt from the WAL on startup. One bucket per UTC period keeps
// preflight independent of the number of historical jobs.
type spendTotals struct {
	days, months map[int]float64
	total, saved float64
	jobs         int64
}

func (s *Store) totalsLocked(projectID string) *spendTotals {
	t := s.totals[projectID]
	if t == nil {
		t = &spendTotals{days: make(map[int]float64), months: make(map[int]float64)}
		s.totals[projectID] = t
	}
	return t
}

func period(ts time.Time) (day, month int) {
	y, m, d := ts.UTC().Date()
	month = y*100 + int(m)
	return month*100 + d, month
}

func (t *spendTotals) record(e SpendEntry) {
	day, month := period(e.Timestamp)
	t.days[day] += e.CostUSD
	t.months[month] += e.CostUSD
	t.total += e.CostUSD
	t.saved += e.SavedUSD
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
	return s.SpendSummaryForProject("")
}

// SpendSummaryForProject returns global spend when projectID == "", or isolated per-project spend otherwise.
func (s *Store) SpendSummaryForProject(projectID string) SpendSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pf := strings.TrimSpace(projectID)
	day, month := period(s.nowFunc())
	var daily, monthly, total, saved float64
	var totalJobs int64
	if t := s.totals[pf]; t != nil {
		daily, monthly, total, saved, totalJobs = t.days[day], t.months[month], t.total, t.saved, t.jobs
	}

	var counters Counters
	if pf == "" {
		counters = s.counters
	} else if pc, ok := s.projectCounters[pf]; ok && pc != nil {
		counters = *pc
	}

	return SpendSummary{
		DailySpentUSD:   round4(daily),
		MonthlySpentUSD: round4(monthly),
		TotalSpentUSD:   round4(total),
		SavedUSD:        round4(saved),
		TotalJobs:       totalJobs,
		Counters:        counters,
	}
}

// ProviderStats computes per-provider request count, success rate %, P50/P95 latency, spend, saved USD, and fallback recoveries.
func (s *Store) ProviderStats(providerNames []string, isConfigured func(string) bool, isLocal func(string) bool, modelCounts map[string]int, project string) []media.ProviderStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	type acc struct {
		requests           int64
		succeeded          int64
		failed             int64
		cacheHits          int64
		latencies          []int64
		spendUSD           float64
		savedUSD           float64
		fallbackRecoveries int64
		fallbacksTriggered int64
	}
	byProv := make(map[string]*acc, len(providerNames))
	getAcc := func(name string) *acc {
		a := byProv[name]
		if a == nil {
			a = &acc{}
			byProv[name] = a
		}
		return a
	}
	for _, name := range providerNames {
		getAcc(name)
	}

	for _, j := range s.jobs {
		if j == nil || (project != "" && j.ProjectID != project) {
			continue
		}
		if j.CacheHit {
			a := getAcc(j.Provider)
			a.requests++
			a.succeeded++
			a.cacheHits++
			a.savedUSD += j.SavedUSD
			if j.LatencyMS > 0 {
				a.latencies = append(a.latencies, j.LatencyMS)
			}
			continue
		}
		if len(j.Attempts) > 0 {
			for idx, att := range j.Attempts {
				a := getAcc(att.Provider)
				a.requests++
				if att.LatencyMS > 0 {
					a.latencies = append(a.latencies, att.LatencyMS)
				}
				switch att.Status {
				case "succeeded", "dry-run-ok", "vcr-replayed":
					a.succeeded++
					if idx > 0 {
						a.fallbackRecoveries++
					}
					if att.Status == "succeeded" {
						a.spendUSD += j.CostUSD
					}
					if att.Status == "vcr-replayed" {
						a.savedUSD += j.SavedUSD
					}
				default:
					a.failed++
					if idx < len(j.Attempts)-1 {
						a.fallbacksTriggered++
					}
				}
			}
		} else if j.Status.IsTerminal() && j.Provider != "" {
			a := getAcc(j.Provider)
			a.requests++
			if j.Status == media.StatusSucceeded {
				a.succeeded++
				a.spendUSD += j.CostUSD
				a.savedUSD += j.SavedUSD
				if j.FallbackUsed {
					a.fallbackRecoveries++
				}
			} else {
				a.failed++
			}
			if j.LatencyMS > 0 {
				a.latencies = append(a.latencies, j.LatencyMS)
			}
		}
	}

	names := make([]string, 0, len(byProv))
	for k := range byProv {
		names = append(names, k)
	}
	slices.Sort(names)

	out := make([]media.ProviderStats, 0, len(names))
	for _, name := range names {
		a := byProv[name]
		rate := 0.0
		if a.requests > 0 {
			rate = math.Round((float64(a.succeeded)/float64(a.requests))*10000) / 100
		}
		p50, p95, avg := latencyPercentiles(a.latencies)
		out = append(out, media.ProviderStats{
			Provider:           name,
			Configured:         isConfigured != nil && isConfigured(name),
			Local:              isLocal != nil && isLocal(name),
			ModelsCount:        modelCounts[name],
			Requests:           a.requests,
			Succeeded:          a.succeeded,
			Failed:             a.failed,
			CacheHits:          a.cacheHits,
			SuccessRatePct:     rate,
			P50LatencyMS:       p50,
			P95LatencyMS:       p95,
			AvgLatencyMS:       avg,
			SpendUSD:           round4(a.spendUSD),
			SavedUSD:           round4(a.savedUSD),
			FallbackRecoveries: a.fallbackRecoveries,
			FallbacksTriggered: a.fallbacksTriggered,
		})
	}
	return out
}

func latencyPercentiles(vals []int64) (p50, p95, avg int64) {
	if len(vals) == 0 {
		return 0, 0, 0
	}
	cp := append([]int64(nil), vals...)
	slices.Sort(cp)
	var sum int64
	for _, v := range cp {
		sum += v
	}
	avg = sum / int64(len(cp))
	p50Idx := int(math.Ceil(0.50*float64(len(cp)))) - 1
	p95Idx := int(math.Ceil(0.95*float64(len(cp)))) - 1
	if p50Idx < 0 {
		p50Idx = 0
	}
	if p95Idx < 0 {
		p95Idx = 0
	}
	if p95Idx >= len(cp) {
		p95Idx = len(cp) - 1
	}
	return cp[p50Idx], cp[p95Idx], avg
}

// ActiveJobCount returns count of jobs currently queued, running, or mirroring.
func (s *Store) ActiveJobCount() int {
	queued, inFlight := s.QueueDepth("")
	return queued + inFlight
}

// QueueDepth takes both counts from the same snapshot.
func (s *Store) QueueDepth(project string) (queued, inFlight int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, j := range s.jobs {
		if project != "" && j.ProjectID != project {
			continue
		}
		switch j.Status {
		case media.StatusQueued:
			queued++
		case media.StatusRunning, media.StatusMirroring:
			inFlight++
		}
	}
	return
}

func cloneJob(j *media.Job) *media.Job {
	if j == nil {
		return nil
	}
	cp := *j
	if j.CompletedAt != nil {
		t := *j.CompletedAt
		cp.CompletedAt = &t
	}
	if j.AcceptedAt != nil {
		t := *j.AcceptedAt
		cp.AcceptedAt = &t
	}
	if j.Request.MaxCostUSD != nil {
		n := *j.Request.MaxCostUSD
		cp.Request.MaxCostUSD = &n
	}
	if j.Request.Seed != nil {
		n := *j.Request.Seed
		cp.Request.Seed = &n
	}
	if j.Request.ExtraParams != nil {
		if data, err := json.Marshal(j.Request.ExtraParams); err == nil {
			cp.Request.ExtraParams = nil
			_ = json.Unmarshal(data, &cp.Request.ExtraParams)
		}
	}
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
	if j.Request.ReferenceAssetIDs != nil {
		cp.Request.ReferenceAssetIDs = append([]string(nil), j.Request.ReferenceAssetIDs...)
	}
	if j.Request.FallbackModels != nil {
		cp.Request.FallbackModels = append([]string(nil), j.Request.FallbackModels...)
	}
	return &cp
}

func cloneBatch(b *media.Batch) *media.Batch {
	if b == nil {
		return nil
	}
	raw, err := json.Marshal(b)
	if err != nil {
		cp := *b
		return &cp
	}
	var cp media.Batch
	if err := json.Unmarshal(raw, &cp); err != nil {
		c := *b
		return &c
	}
	return &cp
}

func cloneWebhook(d *media.WebhookDelivery) *media.WebhookDelivery {
	if d == nil {
		return nil
	}
	cp := *d
	if d.DeliveredAt != nil {
		t := *d.DeliveredAt
		cp.DeliveredAt = &t
	}
	return &cp
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
