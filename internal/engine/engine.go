package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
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
	return &Engine{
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
}

func (e *Engine) Config() *config.Config         { return e.cfg }
func (e *Engine) Catalog() *catalog.Catalog      { return e.catalog }
func (e *Engine) Store() *store.Store            { return e.store }
func (e *Engine) Vault() *vault.Vault            { return e.vault }
func (e *Engine) Budget() *budget.Guard          { return e.budget }
func (e *Engine) VCR() *vcr.Recorder             { return e.vcr }
func (e *Engine) Registry() *provider.Registry   { return e.registry }
func (e *Engine) Events() *events.Hub            { return e.events }
func (e *Engine) Webhooks() *webhook.Dispatcher  { return e.webhooks }

// Estimate runs a pre-flight cost estimate against the declarative pricing catalog.
func (e *Engine) Estimate(req media.EstimateRequest) (*media.EstimateResponse, error) {
	if strings.TrimSpace(req.Model) == "" {
		req.Model = e.defaultModel(req.Modality)
	}
	return e.catalog.Estimate(req, e.registry.IsConfigured)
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
		if proj.APIKey == "" {
			proj.APIKey = existing.APIKey
		}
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
	return &proj, nil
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
			HasAPIKey:       e.cfg.Server.APIKey != "",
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
			HasAPIKey:       p.APIKey != "",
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
	return e.store.ProviderStats(names, e.registry.IsConfigured, func(p string) bool { return localMap[p] }, counts)
}

// Submit creates and schedules (or immediately satisfies via cache/dry-run/vcr) a media job.
func (e *Engine) Submit(ctx context.Context, req media.JobRequest) (*media.Job, error) {
	return e.submitInternal(ctx, req, "")
}

func (e *Engine) submitInternal(ctx context.Context, req media.JobRequest, batchID string) (*media.Job, error) {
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

	// 1. Idempotency-Key lookup
	if req.IdempotencyKey != "" {
		if existing, found := e.store.GetJobByIdempotencyKey(req.IdempotencyKey); found {
			return existing, nil
		}
	}

	mode := e.cfg.Mode
	if req.ModeOverride != "" {
		mode = req.ModeOverride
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
	cacheKey := media.ComputeCacheKey(spec.Provider, req)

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
				_ = e.store.IncrProjectCounter(projectID, "cache_hits", 1)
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
		if req.Cache == media.CacheOnly {
			return nil, ErrCacheMissOnly
		}
	}

	// 3. Dry-Run fast path: $0.00 live spend, deterministic valid artifact, project/global/request budget caps still enforced
	if mode == media.ModeDryRun {
		if err := e.budget.CheckForProject(projectID, estimatedUSD, req.MaxCostUSD); err != nil {
			var be *budget.ExceededError
			if errors.As(err, &be) {
				e.events.Publish("budget.rejected", projectID, be)
			}
			return nil, err
		}
		if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
			_ = e.store.IncrProjectCounter(projectID, "cache_misses", 1)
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
	res, err := e.budget.ReserveForProject(jobID, projectID, estimatedUSD, req.MaxCostUSD)
	if err != nil {
		var be *budget.ExceededError
		if errors.As(err, &be) {
			e.events.Publish("budget.rejected", projectID, be)
		}
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
		_ = e.store.IncrProjectCounter(projectID, "cache_misses", 1)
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
	e.events.Publish("job.created", projectID, job)

	runCtx, cancel := context.WithTimeout(context.Background(), e.cfg.JobTimeoutDuration())
	e.mu.Lock()
	e.cancels[jobID] = cancel
	e.mu.Unlock()

	go e.runAsyncJob(runCtx, cancel, job, spec, res, mode, whURL, whSecret, start)

	if req.Wait {
		return e.WaitJob(ctx, jobID)
	}
	if snap, ok := e.store.GetJob(jobID); ok {
		return snap, nil
	}
	return job, nil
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
	_ = e.store.SaveAsset(asset)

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
		Assets:         []media.Asset{asset},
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

func (e *Engine) runAsyncJob(ctx context.Context, cancel context.CancelFunc, job *media.Job, primary catalog.ModelSpec, initialRes *budget.Reservation, mode media.Mode, whURL, whSecret string, start time.Time) {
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
			}
			e.budget.Release(activeRes)
			nextRes, err := e.budget.ReserveForProject(job.ID, job.ProjectID, candEst, job.Request.MaxCostUSD)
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
				activeRes = nil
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

		job.Status = media.StatusRunning
		job.Provider = cand.Provider
		job.Model = cand.ID
		job.UpdatedAt = time.Now().UTC()
		_ = e.store.SaveJob(job)
		e.events.Publish("job.updated", job.ProjectID, job)

		provReq := &provider.ProviderRequest{
			JobID:    job.ID,
			CacheKey: job.CacheKey,
			Model:    cand,
			Request:  job.Request,
		}

		resBytes, resBlobs, contentType, ext, sourceURL, remoteTaskID, mediaURLs, dlHeaders, err := e.invokeProvider(ctx, p, provReq)
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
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
			_ = e.store.SaveJob(job)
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
			_ = e.store.SaveJob(job)
			continue
		}

		// Record VCR cassette when in VCR mode
		if mode == media.ModeVCR && e.vcr.RecordEnabled() && len(primaryRaw) > 0 {
			_ = e.vcr.Save(vcr.Cassette{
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
			}, primaryRaw)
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
		if e.cfg.Cache.Enabled && job.Request.Cache != media.CacheBypass {
			_ = e.store.PutCache(job.CacheKey, job.ID)
		}
		if job.FallbackUsed {
			_ = e.store.IncrProjectCounter(job.ProjectID, "fallback_recoveries", 1)
		}
		_ = e.budget.Commit(activeRes, store.SpendEntry{
			Timestamp: now,
			ProjectID: job.ProjectID,
			JobID:     job.ID,
			Provider:  job.Provider,
			Model:     job.Model,
			CostUSD:   job.CostUSD,
		})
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
		} else {
			job.ErrorCode = "provider_error"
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

func (e *Engine) invokeProvider(ctx context.Context, p provider.Provider, req *provider.ProviderRequest) (
	raw []byte, blobs []provider.MediaBlob, contentType, ext, sourceURL, taskID string, mediaURLs []string, dlHeaders map[string]string, err error,
) {
	sub, err := p.Submit(ctx, req)
	if err != nil {
		return nil, nil, "", "", "", "", nil, nil, err
	}
	if sub.Done {
		return sub.MediaBytes, sub.MediaBlobs, sub.ContentType, sub.Extension, "", sub.TaskID, sub.MediaURLs, sub.DownloadHeaders, nil
	}

	pollInterval := e.cfg.PollIntervalDuration()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		pr, err := p.Poll(ctx, sub, req)
		if err != nil {
			return nil, nil, "", "", "", sub.TaskID, nil, nil, err
		}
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
			_ = p.Cancel(context.Background(), sub)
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
	if exists {
		cancel()
	}
	now := time.Now().UTC()
	j.Status = media.StatusCancelled
	j.UpdatedAt = now
	j.CompletedAt = &now
	_ = e.store.SaveJob(j)
	e.events.Publish("job.cancelled", j.ProjectID, j)
	e.broadcastDone(j)
	return j, nil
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
