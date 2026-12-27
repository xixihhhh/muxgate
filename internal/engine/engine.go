package engine

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/events"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
	"github.com/xixihhhh/muxgate/internal/webhook"
)

// ErrCacheMissOnly is returned when cache="only" has no cached artifact.
var ErrCacheMissOnly = errors.New("cache miss with cache=only policy")

// Engine orchestrates caching, budget guards, multi-project isolation, batches,
// VCR/dry-run modes, provider fallback chains, auto-mirroring, SSE streaming, and HMAC webhooks.
type Engine struct {
	cfg        *config.Config
	catalog    *catalog.Catalog
	store      *store.Store
	vault      *vault.Vault
	budget     *budget.Guard
	vcr        *vcr.Recorder
	registry   *provider.Registry
	events     *events.Hub
	webhooks   *webhook.Dispatcher
	httpClient *http.Client

	mu           sync.Mutex
	admissions   map[admissionKey]chan struct{}
	recoveryErr  error
	cancels      map[string]context.CancelFunc
	waiters      map[string][]chan *media.Job
	batchWaiters map[string][]chan *media.Batch
	sem          chan struct{}
	closed       bool
}

// New creates and initializes an Engine with all pillars wired together.
func New(cfg *config.Config, cat *catalog.Catalog, st *store.Store, v *vault.Vault, rec *vcr.Recorder, reg *provider.Registry) *Engine {
	workers := cfg.Server.Workers
	if workers <= 0 {
		workers = 4
	}
	hub := events.NewHub()
	disp := webhook.NewDispatcher(cfg.Webhook, st, hub)
	e := &Engine{
		admissions:   make(map[admissionKey]chan struct{}),
		cfg:          cfg,
		catalog:      cat,
		store:        st,
		vault:        v,
		budget:       budget.NewGuard(cfg.Budget, st),
		vcr:          rec,
		registry:     reg,
		events:       hub,
		webhooks:     disp,
		httpClient:   &http.Client{Timeout: 15 * time.Second},
		cancels:      make(map[string]context.CancelFunc),
		waiters:      make(map[string][]chan *media.Job),
		batchWaiters: make(map[string][]chan *media.Batch),
		sem:          make(chan struct{}, workers),
	}
	e.recoveryErr = e.recoverInterrupted()
	return e
}

func (e *Engine) Config() *config.Config        { return e.cfg }
func (e *Engine) Catalog() *catalog.Catalog     { return e.catalog }
func (e *Engine) Store() *store.Store           { return e.store }
func (e *Engine) Vault() *vault.Vault           { return e.vault }
func (e *Engine) Budget() *budget.Guard         { return e.budget }
func (e *Engine) VCR() *vcr.Recorder            { return e.vcr }
func (e *Engine) Registry() *provider.Registry  { return e.registry }
func (e *Engine) Events() *events.Hub           { return e.events }
func (e *Engine) Webhooks() *webhook.Dispatcher { return e.webhooks }

// Estimate runs a pre-flight cost estimate against the declarative pricing catalog.
func (e *Engine) Estimate(req media.EstimateRequest) (*media.EstimateResponse, error) {
	if strings.TrimSpace(req.Model) == "" {
		req.Model = e.defaultModel(req.Modality)
	}
	resp, err := e.catalog.Estimate(req, e.registry.IsConfigured)
	if err != nil {
		return nil, err
	}
	fix := func(item *media.EstimateItem) { item.Configured = e.ModelConfigured(item.Provider, item.Modality) }
	fix(&resp.Primary)
	for i := range resp.Comparisons {
		fix(&resp.Comparisons[i])
	}
	return resp, nil
}

// OpenAI Images and Speech can be configured while its legacy Videos API is unavailable.
func (e *Engine) ModelConfigured(name string, modality media.Modality) bool {
	if name == "openai" && modality == media.ModalityVideo && provider.IsRetiredVideoEndpoint(e.cfg.Providers[name].BaseURL) {
		return false
	}
	return e.registry.IsConfigured(name)
}

// UpsertProject creates or updates a multi-tenant project with isolated USD quotas.
func (e *Engine) UpsertProject(req media.Project) (*media.Project, error) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		return nil, fmt.Errorf("project id is required")
	}
	if strings.ContainsAny(id, " /\\\t\n") {
		return nil, fmt.Errorf("project id must not contain spaces or slashes")
	}
	for _, token := range append([]string{req.APIKey}, req.APIKeys...) {
		if e.cfg.Server.IsAdmin(strings.TrimSpace(token)) {
			return nil, errors.New("an admin key cannot also identify a project")
		}
	}
	if req.DailyLimitUSD < 0 || req.MonthlyLimitUSD < 0 || req.PerJobLimitUSD < 0 {
		return nil, fmt.Errorf("project budget limits must be non-negative")
	}
	now := time.Now().UTC()
	existing, exists := e.store.GetProject(id)
	proj := req
	proj.ID = id
	if strings.TrimSpace(proj.Name) == "" {
		if exists && existing.Name != "" {
			proj.Name = existing.Name
		} else {
			proj.Name = id
		}
	}
	if exists {
		proj.CreatedAt = existing.CreatedAt
		if proj.WebhookSecret == "" {
			proj.WebhookSecret = existing.WebhookSecret
		}
	} else {
		proj.CreatedAt = now
	}
	proj.UpdatedAt = now
	if err := e.store.SaveProject(&proj); err != nil {
		return nil, err
	}
	e.events.Publish("project.created", proj.ID, map[string]any{
		"id":                proj.ID,
		"name":              proj.Name,
		"daily_limit_usd":   proj.DailyLimitUSD,
		"monthly_limit_usd": proj.MonthlyLimitUSD,
		"per_job_limit_usd": proj.PerJobLimitUSD,
	})
	saved, _ := e.store.GetProject(id)
	return saved, nil
}

// ListProjectSummaries returns the implicit default project plus all configured projects with live budgets.
func (e *Engine) ListProjectSummaries() []media.ProjectSummary {
	projects := e.store.ListProjects()
	hasDefault := false
	for _, p := range projects {
		if p.ID == store.DefaultProjectID {
			hasDefault = true
			break
		}
	}
	out := make([]media.ProjectSummary, 0, len(projects)+1)
	if !hasDefault {
		out = append(out, media.ProjectSummary{
			ID:              store.DefaultProjectID,
			Name:            "Default Workspace",
			DailyLimitUSD:   e.cfg.Budget.DailyUSD,
			MonthlyLimitUSD: e.cfg.Budget.MonthlyUSD,
			PerJobLimitUSD:  e.cfg.Budget.PerJobUSD,
			HasAPIKey:       e.cfg.Server.RequiresKey(),
			WebhookURL:      e.cfg.Webhook.URL,
			Budget:          e.budget.StatusForProject(store.DefaultProjectID),
		})
	}
	for _, p := range projects {
		out = append(out, media.ProjectSummary{
			ID:              p.ID,
			Name:            p.Name,
			DailyLimitUSD:   p.DailyLimitUSD,
			MonthlyLimitUSD: p.MonthlyLimitUSD,
			PerJobLimitUSD:  p.PerJobLimitUSD,
			HasAPIKey:       p.HasKey(),
			WebhookURL:      p.WebhookURL,
			CreatedAt:       p.CreatedAt,
			UpdatedAt:       p.UpdatedAt,
			Budget:          e.budget.StatusForProject(p.ID),
		})
	}
	return out
}

// UploadAsset stores a content-addressed reference asset (`asset_<sha256>`) and indexes it in the Store.
func (e *Engine) UploadAsset(ctx context.Context, data []byte, modality media.Modality, contentType, filename, projectID, prompt string) (media.Asset, bool, error) {
	pid := store.NormalizeProjectID(projectID)
	asset, dedup, err := e.vault.StoreUpload(ctx, data, modality, contentType, filename, pid, prompt)
	if err != nil {
		return media.Asset{}, false, err
	}
	if err := e.store.SaveAsset(asset); err != nil {
		return media.Asset{}, false, err
	}
	e.events.Publish("asset.uploaded", pid, map[string]any{
		"id":           asset.ID,
		"sha256":       asset.SHA256,
		"modality":     asset.Modality,
		"size_bytes":   asset.SizeBytes,
		"deduplicated": dedup,
		"url":          asset.URL,
	})
	return asset, dedup, nil
}

// DeleteAsset purges a vault asset from disk and removes it from the persistent Store index.
func (e *Engine) DeleteAsset(assetID string) error {
	meta, exists := e.store.GetAsset(assetID)
	pid := store.DefaultProjectID
	if exists {
		pid = store.NormalizeProjectID(meta.ProjectID)
	}
	diskErr := e.vault.Delete(assetID)
	storeErr := e.store.DeleteAsset(assetID)
	if !exists && diskErr != nil {
		return fmt.Errorf("asset %q not found", assetID)
	}
	if storeErr != nil && !exists {
		return storeErr
	}
	e.events.Publish("asset.deleted", pid, map[string]any{
		"id": assetID,
	})
	return nil
}

// ProviderStats returns per-provider telemetry (requests, success rate %, P50/P95 latency, spend, fallbacks).
func (e *Engine) ProviderStats() []media.ProviderStats {
	return e.ProviderStatsForProject("")
}

func (e *Engine) ProviderStatsForProject(project string) []media.ProviderStats {
	health := e.registry.HealthList()
	names := make([]string, 0, len(health))
	localMap := make(map[string]bool, len(health))
	for _, h := range health {
		names = append(names, h.Name)
		localMap[h.Name] = h.Local
	}
	models := e.catalog.List("")
	counts := make(map[string]int)
	for _, m := range models {
		counts[m.Provider]++
	}
	return e.store.ProviderStats(names, e.registry.IsConfigured, func(p string) bool { return localMap[p] }, counts, project)
}

// Submit creates and schedules (or immediately satisfies via cache/dry-run/vcr) a media job.
func (e *Engine) Submit(ctx context.Context, req media.JobRequest) (*media.Job, error) {
	return e.submitInternal(ctx, req, "", nil)
}

func (e *Engine) submitInternal(ctx context.Context, req media.JobRequest, batchID string, hold *batchHold) (*media.Job, error) {
	if e.store.Frozen() {
		return nil, store.ErrFrozen
	}
	if e.recoveryErr != nil {
		return nil, fmt.Errorf("reconcile interrupted jobs: %w", e.recoveryErr)
	}
	if req.MaxCostUSD != nil && (*req.MaxCostUSD < 0 || math.IsNaN(*req.MaxCostUSD) || math.IsInf(*req.MaxCostUSD, 0)) {
		return nil, fmt.Errorf("max_cost_usd must be finite and non-negative")
	}
	start := time.Now()
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	if strings.TrimSpace(req.Model) == "" {
		req.Model = e.defaultModel(req.Modality)
	}
	spec, ok := e.catalog.Resolve(req.Model)
	if !ok {
		return nil, fmt.Errorf("unknown model %q", req.Model)
	}
	req.Model = spec.ID
	if req.Modality == "" {
		req.Modality = spec.Modality
	}
	if req.DurationSec <= 0 && spec.DefaultDurationSec > 0 {
		req.DurationSec = spec.DefaultDurationSec
	}
	if req.Cache == "" {
		req.Cache = media.CacheDefault
	}
	projectID := store.NormalizeProjectID(req.ProjectID)
	req.ProjectID = projectID

	mode := e.effectiveMode(req)
	switch mode {
	case media.ModeDryRun, media.ModeLive, media.ModeVCR:
	default:
		return nil, fmt.Errorf("invalid mode %q", mode)
	}
	req.ModeOverride = mode
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	cacheKey := media.ComputeCacheKey(spec.Provider, req)
	var release func()
	if req.IdempotencyKey != "" {
		var err error
		release, err = e.enter(ctx, admissionKey{projectID, req.IdempotencyKey})
		if err != nil {
			return nil, err
		}
		defer release()
		if existing, found := e.store.GetProjectJobByIdempotencyKey(projectID, req.IdempotencyKey); found {
			// Recompute from the original request so keys from pre-v0.4 WALs
			// still work after the mode/project cache namespace migration.
			previous := existing.Request
			previous.ProjectID = existing.ProjectID
			previous.ModeOverride = existing.Mode
			if cacheKey != media.ComputeCacheKey(spec.Provider, previous) {
				return nil, ErrIdempotencyConflict
			}
			release()
			if req.Wait && !existing.Status.IsTerminal() {
				return e.WaitJob(ctx, existing.ID)
			}
			return existing, nil
		}
	}

	estResp, err := e.catalog.Estimate(media.EstimateRequest{
		Model:       spec.ID,
		Modality:    spec.Modality,
		Prompt:      req.Prompt,
		DurationSec: req.DurationSec,
		Resolution:  req.Resolution,
		AspectRatio: req.AspectRatio,
		Audio:       req.Audio,
		Count:       req.Count,
	}, e.registry.IsConfigured)
	if err != nil {
		return nil, err
	}
	estimatedUSD := estResp.Primary.EstimatedUSD

	// 2. Content-Addressed Deduplication Cache check
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
		if cached, hit := e.store.LookupCache(cacheKey); hit {
			if e.assetsExist(cached.Assets) {
				now := time.Now().UTC()
				whURL, whSecret := e.resolveWebhook(req.WebhookURL, req.WebhookSecret, projectID)
				job := &media.Job{
					ID:             newJobID(),
					ProjectID:      projectID,
					BatchID:        batchID,
					Status:         media.StatusSucceeded,
					Mode:           mode,
					Provider:       cached.Provider,
					Model:          cached.Model,
					RequestedModel: spec.ID,
					Modality:       spec.Modality,
					CacheKey:       cacheKey,
					IdempotencyKey: req.IdempotencyKey,
					CacheHit:       true,
					DryRun:         mode == media.ModeDryRun,
					Request:        req,
					EstimatedUSD:   estimatedUSD,
					CostUSD:        0,
					SavedUSD:       estimatedUSD,
					Assets:         cached.Assets,
					WebhookURL:     whURL,
					CreatedAt:      now,
					UpdatedAt:      now,
					CompletedAt:    &now,
					LatencyMS:      max(time.Since(start).Milliseconds(), 1),
				}
				if err := e.store.SaveJob(job); err != nil {
					return nil, err
				}
				_ = e.store.RecordLookup(projectID, spec.Modality, true)
				_ = e.store.RecordSpend(store.SpendEntry{
					Timestamp: now,
					ProjectID: projectID,
					JobID:     job.ID,
					Provider:  job.Provider,
					Model:     job.Model,
					CostUSD:   0,
					SavedUSD:  estimatedUSD,
					CacheHit:  true,
					DryRun:    job.DryRun,
				})
				e.events.Publish("job.succeeded", projectID, job)
				e.notifyJobWebhook(job, whURL, whSecret)
				return job, nil
			}
		}
	}
	if req.Cache == media.CacheOnly {
		return nil, ErrCacheMissOnly
	}

	// 3. Dry-Run fast path: $0.00 live spend, deterministic valid artifact, project/global/request budget caps still enforced
	if mode == media.ModeDryRun {
		if err := hold.replace(projectID, estimatedUSD); err != nil {
			_ = e.store.IncrProjectCounter(projectID, "budget_rejections", 1)
			e.events.Publish("budget.rejected", projectID, err)
			return nil, err
		}
		if err := e.budget.CheckForProject(projectID, estimatedUSD, req.MaxCostUSD); err != nil {
			var be *budget.ExceededError
			if errors.As(err, &be) {
				e.events.Publish("budget.rejected", projectID, be)
			}
			return nil, err
		}
		if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
			_ = e.store.RecordLookup(projectID, spec.Modality, false)
		}
		return e.executeDryRun(ctx, spec, req, projectID, batchID, cacheKey, estimatedUSD, start)
	}

	// 4. VCR replay fast path (offline zero-cost replay if cassette exists)
	if mode == media.ModeVCR {
		if cassette, data, found, err := e.vcr.Load(cacheKey); err == nil && found {
			return e.executeVCRReplay(ctx, spec, req, projectID, batchID, cacheKey, estimatedUSD, cassette, data, start)
		} else if err != nil {
			return nil, err
		} else if !e.vcr.RecordEnabled() {
			return nil, fmt.Errorf("vcr cassette not found for cache key %s and recording is disabled", cacheKey[:12])
		}
	}

	// 5. Hard USD Budget Circuit Breaker pre-flight reservation (before calling any paid vendor!)
	jobID := newJobID()
	res, err := e.fundCandidate(jobID, projectID, estimatedUSD, req.MaxCostUSD, hold)
	if err != nil {
		var be *budget.ExceededError
		if errors.As(err, &be) {
			e.events.Publish("budget.rejected", projectID, be)
		}
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
		_ = e.store.RecordLookup(projectID, spec.Modality, false)
	}

	now := time.Now().UTC()
	whURL, whSecret := e.resolveWebhook(req.WebhookURL, req.WebhookSecret, projectID)
	job := &media.Job{
		ID:             jobID,
		ProjectID:      projectID,
		BatchID:        batchID,
		Status:         media.StatusQueued,
		Mode:           mode,
		Provider:       spec.Provider,
		Model:          spec.ID,
		RequestedModel: spec.ID,
		Modality:       spec.Modality,
		CacheKey:       cacheKey,
		IdempotencyKey: req.IdempotencyKey,
		Request:        req,
		EstimatedUSD:   estimatedUSD,
		WebhookURL:     whURL,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := e.store.SaveJob(job); err != nil {
		e.budget.Release(res)
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(context.Background(), e.cfg.JobTimeoutDuration())
	e.mu.Lock()
	e.cancels[jobID] = cancel
	e.mu.Unlock()
	e.events.Publish("job.created", projectID, job)

	go e.runAsyncJob(runCtx, cancel, job, spec, res, mode, whURL, whSecret, start, hold)
	if release != nil {
		release()
	}

	if req.Wait {
		return e.WaitJob(ctx, jobID)
	}
	if snap, ok := e.store.GetJob(jobID); ok {
		return snap, nil
	}
	return nil, fmt.Errorf("missing durable job %s", jobID)
}

func (e *Engine) executeDryRun(ctx context.Context, spec catalog.ModelSpec, req media.JobRequest, projectID, batchID, cacheKey string, estimatedUSD float64, start time.Time) (*media.Job, error) {
	count := req.Count
	if count <= 0 || spec.Modality != media.ModalityImage {
		count = 1
	}
	assets := make([]media.Asset, 0, count)
	for i := 0; i < count; i++ {
		itemKey := cacheKey
		if count > 1 {
			itemKey = fmt.Sprintf("%s#%d", cacheKey, i)
		}
		data, ct, ext := media.GenerateSyntheticMedia(spec.Modality, itemKey, spec.ID, req.Prompt)
		asset, err := e.vault.StoreBytes(ctx, data, spec.Modality, ct, ext, "dry-run://synthetic", spec.Provider, spec.ID, req.Prompt)
		if err != nil {
			return nil, err
		}
		asset.ProjectID = projectID
		_ = e.store.SaveAsset(asset)
		assets = append(assets, asset)
	}

	now := time.Now().UTC()
	whURL, whSecret := e.resolveWebhook(req.WebhookURL, req.WebhookSecret, projectID)
	lat := max(time.Since(start).Milliseconds(), 1)
	job := &media.Job{
		ID:             newJobID(),
		ProjectID:      projectID,
		BatchID:        batchID,
		Status:         media.StatusSucceeded,
		Mode:           media.ModeDryRun,
		Provider:       spec.Provider,
		Model:          spec.ID,
		RequestedModel: spec.ID,
		Modality:       spec.Modality,
		CacheKey:       cacheKey,
		IdempotencyKey: req.IdempotencyKey,
		DryRun:         true,
		Request:        req,
		EstimatedUSD:   estimatedUSD,
		CostUSD:        0,
		SavedUSD:       0,
		Assets:         assets,
		Attempts: []media.Attempt{{
			Provider:     spec.Provider,
			Model:        spec.ID,
			Status:       "dry-run-ok",
			EstimatedUSD: estimatedUSD,
			LatencyMS:    lat,
		}},
		WebhookURL:  whURL,
		CreatedAt:   now,
		UpdatedAt:   now,
		CompletedAt: &now,
		LatencyMS:   lat,
	}
	if err := e.store.SaveJob(job); err != nil {
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass {
		_ = e.store.PutCache(cacheKey, job.ID)
	}
	_ = e.store.IncrProjectCounter(projectID, "dry_run_jobs", 1)
	_ = e.store.RecordSpend(store.SpendEntry{
		Timestamp: now,
		ProjectID: projectID,
		JobID:     job.ID,
		Provider:  spec.Provider,
		Model:     spec.ID,
		CostUSD:   0,
		SavedUSD:  0,
		DryRun:    true,
	})
	e.events.Publish("job.succeeded", projectID, job)
	e.notifyJobWebhook(job, whURL, whSecret)
	return job, nil
}

func (e *Engine) executeVCRReplay(ctx context.Context, spec catalog.ModelSpec, req media.JobRequest, projectID, batchID, cacheKey string, estimatedUSD float64, cassette *vcr.Cassette, data []byte, start time.Time) (*media.Job, error) {
	asset, err := e.vault.StoreBytes(ctx, data, spec.Modality, cassette.ContentType, cassette.Extension, cassette.SourceURL, cassette.Provider, cassette.Model, req.Prompt)
	if err != nil {
		return nil, err
	}
	asset.ProjectID = projectID
	if err := e.store.SaveAsset(asset); err != nil {
		return nil, err
	}
	assets := []media.Asset{asset}
	for _, extra := range cassette.Additional {
		a, err := e.vault.StoreBytes(ctx, extra.Data, spec.Modality, extra.ContentType, extra.Extension, extra.SourceURL, cassette.Provider, cassette.Model, req.Prompt)
		if err != nil {
			return nil, err
		}
		a.ProjectID = projectID
		if err := e.store.SaveAsset(a); err != nil {
			return nil, err
		}
		assets = append(assets, a)
	}

	now := time.Now().UTC()
	whURL, whSecret := e.resolveWebhook(req.WebhookURL, req.WebhookSecret, projectID)
	lat := max(time.Since(start).Milliseconds(), 1)
	job := &media.Job{
		ID:             newJobID(),
		ProjectID:      projectID,
		BatchID:        batchID,
		Status:         media.StatusSucceeded,
		Mode:           media.ModeVCR,
		Provider:       cassette.Provider,
		Model:          cassette.Model,
		RequestedModel: spec.ID,
		Modality:       spec.Modality,
		CacheKey:       cacheKey,
		IdempotencyKey: req.IdempotencyKey,
		RemoteTaskID:   cassette.RemoteTaskID,
		VCRReplayed:    true,
		Request:        req,
		EstimatedUSD:   estimatedUSD,
		CostUSD:        0,
		SavedUSD:       estimatedUSD,
		Assets:         assets,
		Attempts: []media.Attempt{{
			Provider:     cassette.Provider,
			Model:        cassette.Model,
			RemoteTaskID: cassette.RemoteTaskID,
			Status:       "vcr-replayed",
			EstimatedUSD: estimatedUSD,
			LatencyMS:    lat,
		}},
		WebhookURL:  whURL,
		CreatedAt:   now,
		UpdatedAt:   now,
		CompletedAt: &now,
		LatencyMS:   lat,
	}
	if err := e.store.SaveJob(job); err != nil {
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass {
		_ = e.store.PutCache(cacheKey, job.ID)
	}
	_ = e.store.IncrProjectCounter(projectID, "vcr_replays", 1)
	_ = e.store.RecordSpend(store.SpendEntry{
		Timestamp: now,
		ProjectID: projectID,
		JobID:     job.ID,
		Provider:  job.Provider,
		Model:     job.Model,
		CostUSD:   0,
		SavedUSD:  estimatedUSD,
		VCRReplay: true,
	})
	e.events.Publish("job.succeeded", projectID, job)
	e.notifyJobWebhook(job, whURL, whSecret)
	return job, nil
}

func (e *Engine) runAsyncJob(ctx context.Context, cancel context.CancelFunc, job *media.Job, primary catalog.ModelSpec, initialRes *budget.Reservation, mode media.Mode, whURL, whSecret string, start time.Time, hold *batchHold) {
	defer cancel()
	defer func() {
		e.mu.Lock()
		delete(e.cancels, job.ID)
		e.mu.Unlock()
	}()

	// Acquire worker slot
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		e.budget.Release(initialRes)
		e.finishCancelled(job, start)
		return
	}

	candidates := e.buildCandidateChain(primary, job.Request)
	activeRes := initialRes

	var lastErr error
	for idx, cand := range candidates {
		if ctx.Err() != nil {
			e.budget.Release(activeRes)
			e.finishCancelled(job, start)
			return
		}
		if e.store.Frozen() {
			lastErr = store.ErrFrozen
			job.ErrorCode = "service_frozen"
			break
		}
		attemptStart := time.Now()
		// Re-estimate and adjust reservation if trying a fallback model
		candEst := job.EstimatedUSD
		if idx > 0 {
			if er, err := e.catalog.Estimate(media.EstimateRequest{
				Model:       cand.ID,
				Modality:    cand.Modality,
				Prompt:      job.Request.Prompt,
				DurationSec: job.Request.DurationSec,
				Resolution:  job.Request.Resolution,
				AspectRatio: job.Request.AspectRatio,
				Audio:       job.Request.Audio,
				Count:       job.Request.Count,
			}, e.registry.IsConfigured); err == nil {
				candEst = er.Primary.EstimatedUSD
			} else {
				lastErr = err
				continue
			}
			nextRes, err := e.fundCandidate(job.ID, job.ProjectID, candEst, job.Request.MaxCostUSD, hold)
			if err != nil {
				job.Attempts = append(job.Attempts, media.Attempt{
					Provider:     cand.Provider,
					Model:        cand.ID,
					Status:       "budget_rejected",
					Error:        err.Error(),
					EstimatedUSD: candEst,
					LatencyMS:    max(time.Since(attemptStart).Milliseconds(), 1),
				})
				lastErr = err
				e.events.Publish("budget.rejected", job.ProjectID, err)
				continue
			}
			activeRes = nextRes
		}

		p, ok := e.registry.Get(cand.Provider)
		if !ok {
			lastErr = fmt.Errorf("provider %q not registered", cand.Provider)
			job.Attempts = append(job.Attempts, media.Attempt{
				Provider:     cand.Provider,
				Model:        cand.ID,
				Status:       "failed",
				Error:        lastErr.Error(),
				EstimatedUSD: candEst,
				LatencyMS:    max(time.Since(attemptStart).Milliseconds(), 1),
			})
			continue
		}

		if cand.Modality != primary.Modality {
			lastErr = fmt.Errorf("fallback modality mismatch")
			continue
		}
		job.Status = media.StatusRunning
		job.Provider = cand.Provider
		job.Model = cand.ID
		job.EstimatedUSD = candEst
		job.UpdatedAt = time.Now().UTC()
		if err := e.store.SaveJob(job); err != nil {
			lastErr = err
			break
		}
		e.events.Publish("job.updated", job.ProjectID, job)

		provReq := &provider.ProviderRequest{
			JobID:    job.ID,
			CacheKey: job.CacheKey,
			Model:    cand,
			Request:  job.Request,
		}

		resBytes, resBlobs, contentType, ext, sourceURL, remoteTaskID, mediaURLs, dlHeaders, err := e.invokeProvider(ctx, p, provReq, func(taskID string) error {
			now := time.Now().UTC()
			job.AcceptedAt = &now
			job.UpdatedAt = now
			job.RemoteTaskID = taskID
			job.FallbackUsed = idx > 0
			job.CostUSD = candEst
			// Once accepted, a poll/download failure is not a rejection.
			// Persist the ID and charge before making any further request.
			err := e.budget.Accept(activeRes, job)
			activeRes = nil // a write failure must keep the original hold
			if err != nil {
				job.ErrorCode = "acceptance_persistence_error"
				return fmt.Errorf("persist accepted job: %w", err)
			}
			e.events.Publish("job.updated", job.ProjectID, job)
			return nil
		})
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
				e.budget.Release(activeRes)
				e.finishCancelled(job, start)
				return
			}
			lastErr = err
			job.Attempts = append(job.Attempts, media.Attempt{
				Provider:     cand.Provider,
				Model:        cand.ID,
				RemoteTaskID: remoteTaskID,
				Status:       "failed",
				Error:        err.Error(),
				EstimatedUSD: candEst,
				LatencyMS:    max(time.Since(attemptStart).Milliseconds(), 1),
			})
			if errors.Is(err, store.ErrFrozen) {
				job.ErrorCode = "service_frozen"
				break
			}
			if errors.Is(err, provider.ErrInvalidVideoInput) {
				job.ErrorCode = "invalid_video_input"
				break
			}
			if job.AcceptedAt != nil || errors.Is(err, provider.ErrRetiredVideo) {
				break
			}
			if ctx.Err() != nil {
				break
			}
			continue
		}

		// Transition to mirroring into Auto-Mirror Vault
		job.Status = media.StatusMirroring
		job.RemoteTaskID = remoteTaskID
		job.UpdatedAt = time.Now().UTC()
		_ = e.store.SaveJob(job)
		e.events.Publish("job.updated", job.ProjectID, job)

		assets, primaryRaw, primaryCT, primaryExt, primarySrc, mirrorErr := e.mirrorOutputs(ctx, resBytes, resBlobs, contentType, ext, sourceURL, mediaURLs, dlHeaders, cand, job.ProjectID, job.Request.Prompt)
		if mirrorErr != nil {
			lastErr = mirrorErr
			job.Attempts = append(job.Attempts, media.Attempt{
				Provider:     cand.Provider,
				Model:        cand.ID,
				RemoteTaskID: remoteTaskID,
				Status:       "mirror_failed",
				Error:        mirrorErr.Error(),
				EstimatedUSD: candEst,
				LatencyMS:    max(time.Since(attemptStart).Milliseconds(), 1),
			})
			job.ErrorCode = "mirror_failed"
			break
		}

		// Record VCR cassette when in VCR mode
		if mode == media.ModeVCR && e.vcr.RecordEnabled() && len(primaryRaw) > 0 {
			recording := vcr.Cassette{
				CacheKey:     job.CacheKey,
				Provider:     cand.Provider,
				Model:        cand.ID,
				Modality:     cand.Modality,
				Prompt:       job.Request.Prompt,
				RemoteTaskID: remoteTaskID,
				SourceURL:    primarySrc,
				ContentType:  primaryCT,
				Extension:    primaryExt,
				EstimatedUSD: candEst,
			}
			var recordingErr error
			for _, a := range assets[1:] {
				data, err := os.ReadFile(a.LocalPath)
				if err != nil {
					recordingErr = err
					break
				}
				recording.Additional = append(recording.Additional, vcr.Artifact{ContentType: a.ContentType, Extension: a.Extension, SourceURL: a.SourceURL, Data: data})
			}
			if recordingErr == nil {
				recordingErr = e.vcr.Save(recording, primaryRaw)
			}
			if recordingErr != nil {
				e.events.Publish("vcr.record_failed", job.ProjectID, map[string]any{"job_id": job.ID, "error": recordingErr.Error()})
			}
		}

		now := time.Now().UTC()
		job.Status = media.StatusSucceeded
		job.Provider = cand.Provider
		job.Model = cand.ID
		job.FallbackUsed = idx > 0
		job.EstimatedUSD = candEst
		job.CostUSD = candEst
		job.Assets = assets
		job.Attempts = append(job.Attempts, media.Attempt{
			Provider:     cand.Provider,
			Model:        cand.ID,
			RemoteTaskID: remoteTaskID,
			Status:       "succeeded",
			EstimatedUSD: candEst,
			LatencyMS:    max(time.Since(attemptStart).Milliseconds(), 1),
		})
		job.UpdatedAt = now
		job.CompletedAt = &now
		job.LatencyMS = max(time.Since(start).Milliseconds(), 1)

		_ = e.store.SaveJob(job)
		if !job.FallbackUsed && e.cfg.Cache.Enabled && job.Request.Cache != media.CacheBypass {
			_ = e.store.PutCache(job.CacheKey, job.ID)
		}
		if job.FallbackUsed {
			_ = e.store.IncrProjectCounter(job.ProjectID, "fallback_recoveries", 1)
		}
		e.events.Publish("job.succeeded", job.ProjectID, job)
		e.broadcastDone(job)
		e.notifyJobWebhook(job, whURL, whSecret)
		return
	}

	// All candidates failed -> release budget reservation
	e.budget.Release(activeRes)
	now := time.Now().UTC()
	job.Status = media.StatusFailed
	if lastErr != nil {
		job.Error = lastErr.Error()
		var be *budget.ExceededError
		if errors.As(lastErr, &be) {
			job.ErrorCode = "budget_exceeded"
		} else if job.ErrorCode == "" {
			if job.AcceptedAt != nil {
				job.ErrorCode = "poll_failed"
			} else {
				job.ErrorCode = "provider_error"
			}
		}
	}
	job.UpdatedAt = now
	job.CompletedAt = &now
	job.LatencyMS = max(time.Since(start).Milliseconds(), 1)
	_ = e.store.SaveJob(job)
	e.events.Publish("job.failed", job.ProjectID, job)
	e.broadcastDone(job)
	e.notifyJobWebhook(job, whURL, whSecret)
}

func (e *Engine) invokeProvider(ctx context.Context, p provider.Provider, req *provider.ProviderRequest, accepted func(string) error) (
	raw []byte, blobs []provider.MediaBlob, contentType, ext, sourceURL, taskID string, mediaURLs []string, dlHeaders map[string]string, err error,
) {
	if err := e.resolveInputAssets(&req.Request, p.Name()); err != nil {
		return nil, nil, "", "", "", "", nil, nil, err
	}
	if e.store.Frozen() {
		return nil, nil, "", "", "", "", nil, nil, store.ErrFrozen
	}
	sub, err := p.Submit(ctx, req)
	if err != nil {
		return nil, nil, "", "", "", "", nil, nil, err
	}
	if sub == nil {
		return nil, nil, "", "", "", "", nil, nil, errors.New("provider returned an empty submission")
	}
	if err := accepted(sub.TaskID); err != nil {
		return nil, nil, "", "", "", sub.TaskID, nil, nil, err
	}
	if sub.Done {
		return sub.MediaBytes, sub.MediaBlobs, sub.ContentType, sub.Extension, "", sub.TaskID, sub.MediaURLs, sub.DownloadHeaders, nil
	}

	// Cancel even if the context ended during Poll rather than while idle.
	defer func() {
		if ctx.Err() != nil && err != nil {
			stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_ = p.Cancel(stopCtx, sub)
		}
	}()
	failures := 0
	pollInterval := e.cfg.PollIntervalDuration()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		pr, err := p.Poll(ctx, sub, req)
		if err == nil && pr == nil {
			err = errors.New("provider returned an empty poll result")
		}
		if err != nil {
			var upstream *provider.HTTPError
			if !errors.As(err, &upstream) || !upstream.Retryable() || failures >= 3 {
				return nil, nil, "", "", "", sub.TaskID, nil, nil, err
			}
			failures++
			select {
			case <-ctx.Done():
				return nil, nil, "", "", "", sub.TaskID, nil, nil, ctx.Err()
			case <-time.After(max(upstream.RetryAfter, pollInterval*time.Duration(1<<(failures-1)))):
				continue
			}
		}
		failures = 0
		switch pr.State {
		case media.StatusSucceeded:
			return pr.MediaBytes, pr.MediaBlobs, pr.ContentType, pr.Extension, "", sub.TaskID, pr.MediaURLs, pr.DownloadHeaders, nil
		case media.StatusFailed:
			msg := pr.Error
			if msg == "" {
				msg = "upstream task failed"
			}
			return nil, nil, "", "", "", sub.TaskID, nil, nil, errors.New(msg)
		case media.StatusCancelled:
			return nil, nil, "", "", "", sub.TaskID, nil, nil, context.Canceled
		}
		select {
		case <-ctx.Done():
			return nil, nil, "", "", "", sub.TaskID, nil, nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (e *Engine) mirrorOutputs(ctx context.Context, raw []byte, blobs []provider.MediaBlob, contentType, ext, sourceURL string, mediaURLs []string, dlHeaders map[string]string, spec catalog.ModelSpec, projectID, prompt string) (
	[]media.Asset, []byte, string, string, string, error,
) {
	var assets []media.Asset
	var firstRaw []byte
	var firstCT, firstExt, firstSrc string

	if len(blobs) > 0 {
		for _, blob := range blobs {
			if len(blob.Bytes) == 0 {
				continue
			}
			ct := blob.ContentType
			if ct == "" {
				ct = contentType
			}
			bExt := blob.Extension
			if bExt == "" {
				bExt = ext
			}
			a, err := e.vault.StoreBytes(ctx, blob.Bytes, spec.Modality, ct, bExt, sourceURL, spec.Provider, spec.ID, prompt)
			if err != nil {
				return nil, nil, "", "", "", err
			}
			a.ProjectID = projectID
			_ = e.store.SaveAsset(a)
			assets = append(assets, a)
			if len(firstRaw) == 0 {
				firstRaw, firstCT, firstExt, firstSrc = blob.Bytes, a.ContentType, a.Extension, sourceURL
			}
		}
	} else if len(raw) > 0 {
		a, err := e.vault.StoreBytes(ctx, raw, spec.Modality, contentType, ext, sourceURL, spec.Provider, spec.ID, prompt)
		if err != nil {
			return nil, nil, "", "", "", err
		}
		a.ProjectID = projectID
		_ = e.store.SaveAsset(a)
		assets = append(assets, a)
		firstRaw, firstCT, firstExt, firstSrc = raw, a.ContentType, a.Extension, sourceURL
	}
	for _, u := range mediaURLs {
		a, dlBytes, err := e.vault.MirrorURL(ctx, u, dlHeaders, spec.Modality, spec.Provider, spec.ID, prompt)
		if err != nil {
			return nil, nil, "", "", "", err
		}
		a.ProjectID = projectID
		_ = e.store.SaveAsset(a)
		assets = append(assets, a)
		if len(firstRaw) == 0 {
			firstRaw, firstCT, firstExt, firstSrc = dlBytes, a.ContentType, a.Extension, u
		}
	}
	if len(assets) == 0 {
		return nil, nil, "", "", "", fmt.Errorf("provider returned no media artifacts")
	}
	return assets, firstRaw, firstCT, firstExt, firstSrc, nil
}

func (e *Engine) buildCandidateChain(primary catalog.ModelSpec, req media.JobRequest) []catalog.ModelSpec {
	out := []catalog.ModelSpec{primary}
	seen := map[string]bool{strings.ToLower(primary.ID): true}

	fallbacks := req.FallbackModels
	if len(fallbacks) == 0 {
		fallbacks = e.cfg.FallbackModelsFor(primary.Modality)
	}
	for _, name := range fallbacks {
		spec, ok := e.catalog.Resolve(name)
		if !ok {
			continue
		}
		key := strings.ToLower(spec.ID)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, spec)
	}
	return out
}

// CancelJob cancels an in-flight job and transitions it to cancelled.
func (e *Engine) CancelJob(jobID string) (*media.Job, error) {
	j, ok := e.store.GetJob(jobID)
	if !ok {
		return nil, fmt.Errorf("job %q not found", jobID)
	}
	if j.Status.IsTerminal() {
		return j, nil
	}
	e.mu.Lock()
	cancel, exists := e.cancels[jobID]
	e.mu.Unlock()
	if !exists {
		if current, ok := e.store.GetJob(jobID); ok && current.Status.IsTerminal() {
			return current, nil
		}
		return nil, fmt.Errorf("job %s has no active worker", jobID)
	}
	// The worker alone owns the terminal transition. A caller's earlier
	// snapshot could overwrite an already accepted remote ID and charge.
	cancel()
	ctx, stop := context.WithTimeout(context.Background(), e.cfg.JobTimeoutDuration())
	defer stop()
	return e.WaitJob(ctx, jobID)
}

// WaitJob blocks until jobID reaches a terminal state or ctx is cancelled.
func (e *Engine) WaitJob(ctx context.Context, jobID string) (*media.Job, error) {
	if j, ok := e.store.GetJob(jobID); ok && j.Status.IsTerminal() {
		return j, nil
	}
	ch := make(chan *media.Job, 1)
	e.mu.Lock()
	if j, ok := e.store.GetJob(jobID); ok && j.Status.IsTerminal() {
		e.mu.Unlock()
		return j, nil
	}
	e.waiters[jobID] = append(e.waiters[jobID], ch)
	e.mu.Unlock()

	select {
	case j := <-ch:
		return j, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *Engine) finishCancelled(job *media.Job, start time.Time) {
	now := time.Now().UTC()
	job.Status = media.StatusCancelled
	job.UpdatedAt = now
	job.CompletedAt = &now
	job.LatencyMS = max(time.Since(start).Milliseconds(), 1)
	_ = e.store.SaveJob(job)
	e.events.Publish("job.cancelled", job.ProjectID, job)
	e.broadcastDone(job)
}

func (e *Engine) broadcastDone(job *media.Job) {
	e.mu.Lock()
	waiters := e.waiters[job.ID]
	delete(e.waiters, job.ID)
	e.mu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- job:
		default:
		}
	}
}

func (e *Engine) resolveWebhook(reqURL, reqSecret, projectID string) (string, string) {
	url := strings.TrimSpace(reqURL)
	secret := strings.TrimSpace(reqSecret)
	if proj, ok := e.store.GetProject(projectID); ok {
		if url == "" {
			url = strings.TrimSpace(proj.WebhookURL)
		}
		if secret == "" {
			secret = strings.TrimSpace(proj.WebhookSecret)
		}
	}
	if url == "" {
		url = strings.TrimSpace(e.cfg.Webhook.URL)
	}
	if secret == "" {
		secret = strings.TrimSpace(e.cfg.Webhook.Secret)
	}
	return url, secret
}

func (e *Engine) notifyJobWebhook(job *media.Job, whURL, whSecret string) {
	if strings.TrimSpace(whURL) == "" {
		return
	}
	jobID := job.ID
	jobSnapshot := *job
	e.webhooks.DispatchAsync(webhook.DispatchRequest{
		Event:     "media.job." + string(job.Status),
		TargetURL: whURL,
		Secret:    whSecret,
		JobID:     jobID,
		BatchID:   job.BatchID,
		ProjectID: job.ProjectID,
		Payload: map[string]any{
			"event": "media.job." + string(job.Status),
			"job":   &jobSnapshot,
		},
		OnComplete: func(delivered bool) {
			if delivered {
				if cur, ok := e.store.GetJob(jobID); ok {
					cur.WebhookSent = true
					_ = e.store.SaveJob(cur)
				}
			}
		},
	})
}

func (e *Engine) assetsExist(assets []media.Asset) bool {
	if len(assets) == 0 {
		return false
	}
	for _, a := range assets {
		if _, err := e.vault.ResolvePath(a.ID); err != nil {
			return false
		}
	}
	return true
}

func (e *Engine) defaultModel(mod media.Modality) string {
	switch mod {
	case media.ModalityImage:
		if e.cfg.Routes.Image.DefaultModel != "" {
			return e.cfg.Routes.Image.DefaultModel
		}
		return "gpt-image-1"
	case media.ModalityAudio:
		if e.cfg.Routes.Audio.DefaultModel != "" {
			return e.cfg.Routes.Audio.DefaultModel
		}
		return "openai-tts-1"
	default:
		if e.cfg.Routes.Video.DefaultModel != "" {
			return e.cfg.Routes.Video.DefaultModel
		}
		return "seedance-2.5"
	}
}

func newJobID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "mgj_" + hex.EncodeToString(b[:])
}

func newBatchID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "mgb_" + hex.EncodeToString(b[:])
}

// Only use files registered in the current project. Keep base64 payloads on
// the transient provider request, never in the job WAL or event snapshots.
func (e *Engine) resolveInputAssets(r *media.JobRequest, adapter string) error {
	if adapter == "openai" && r.Modality != media.ModalityVideo && (r.InputImageURL != "" || len(r.ReferenceAssetIDs)+len(r.ReferenceURLs) > 0) {
		return fmt.Errorf("this OpenAI adapter only supports image references for video")
	}
	if r.InputImageURL != "" && !SupportsFirstFrame(adapter) {
		return fmt.Errorf("%s does not support a first frame", adapter)
	}
	if len(r.ReferenceAssetIDs)+len(r.ReferenceURLs) > 0 && adapter != "seedance" && adapter != "mock" &&
		adapter != "luma" && adapter != "runway" && adapter != "openai" {
		return fmt.Errorf("%s does not support reference images", adapter)
	}
	convert := func(id string) (string, error) {
		a, ok := e.store.GetAsset(id)
		if !ok || a.ProjectID != r.ProjectID || a.Modality != media.ModalityImage {
			return "", fmt.Errorf("reference image %q not found in project", id)
		}
		data, err := os.ReadFile(a.LocalPath)
		if err != nil {
			return "", err
		}
		if media.HashBytes(data) != a.SHA256 {
			return "", fmt.Errorf("corrupt reference image %q", id)
		}
		return "data:" + a.ContentType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
	}
	resolve := func(ref string) (string, error) {
		if strings.HasPrefix(ref, "asset_") || strings.HasPrefix(ref, "/assets/") {
			return convert(strings.TrimPrefix(ref, "/assets/"))
		}
		return ref, nil
	}
	var err error
	if r.InputImageURL, err = resolve(r.InputImageURL); err != nil {
		return err
	}
	refs := make([]string, 0, len(r.ReferenceAssetIDs)+len(r.ReferenceURLs))
	for _, ref := range r.ReferenceURLs {
		url, err := resolve(ref)
		if err != nil {
			return err
		}
		refs = append(refs, url)
	}
	for _, id := range r.ReferenceAssetIDs {
		url, err := convert(id)
		if err != nil {
			return err
		}
		refs = append(refs, url)
	}
	r.ReferenceURLs = refs
	r.ReferenceAssetIDs = nil
	return nil
}

func SupportsFirstFrame(provider string) bool {
	switch provider {
	case "seedance", "kling", "wan", "minimax", "fal", "mock", "luma", "runway", "openai":
		return true
	}
	return false
}
