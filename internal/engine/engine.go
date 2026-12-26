package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
)

// ErrCacheMissOnly is returned when cache="only" has no cached artifact.
var ErrCacheMissOnly = errors.New("cache miss with cache=only policy")

// Engine orchestrates caching, budget guards, VCR/dry-run modes, provider fallback chains,
// async polling, auto-mirroring, and webhook notifications.
type Engine struct {
	cfg        *config.Config
	catalog    *catalog.Catalog
	store      *store.Store
	vault      *vault.Vault
	budget     *budget.Guard
	vcr        *vcr.Recorder
	registry   *provider.Registry
	httpClient *http.Client

	mu       sync.Mutex
	cancels  map[string]context.CancelFunc
	waiters  map[string][]chan *media.Job
	sem      chan struct{}
	closed   bool
}

// New creates and initializes an Engine with all pillars wired together.
func New(cfg *config.Config, cat *catalog.Catalog, st *store.Store, v *vault.Vault, rec *vcr.Recorder, reg *provider.Registry) *Engine {
	workers := cfg.Server.Workers
	if workers <= 0 {
		workers = 4
	}
	return &Engine{
		cfg:        cfg,
		catalog:    cat,
		store:      st,
		vault:      v,
		budget:     budget.NewGuard(cfg.Budget, st),
		vcr:        rec,
		registry:   reg,
		httpClient: &http.Client{Timeout: 15 * time.Second},
		cancels:    make(map[string]context.CancelFunc),
		waiters:    make(map[string][]chan *media.Job),
		sem:        make(chan struct{}, workers),
	}
}

func (e *Engine) Config() *config.Config        { return e.cfg }
func (e *Engine) Catalog() *catalog.Catalog     { return e.catalog }
func (e *Engine) Store() *store.Store           { return e.store }
func (e *Engine) Vault() *vault.Vault           { return e.vault }
func (e *Engine) Budget() *budget.Guard         { return e.budget }
func (e *Engine) VCR() *vcr.Recorder            { return e.vcr }
func (e *Engine) Registry() *provider.Registry  { return e.registry }

// Estimate runs a pre-flight cost estimate against the declarative pricing catalog.
func (e *Engine) Estimate(req media.EstimateRequest) (*media.EstimateResponse, error) {
	if strings.TrimSpace(req.Model) == "" {
		req.Model = e.defaultModel(req.Modality)
	}
	return e.catalog.Estimate(req, e.registry.IsConfigured)
}

// Submit creates and schedules (or immediately satisfies via cache/dry-run/vcr) a media job.
func (e *Engine) Submit(ctx context.Context, req media.JobRequest) (*media.Job, error) {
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
	if req.Modality == "" {
		req.Modality = spec.Modality
	}
	if req.DurationSec <= 0 && spec.DefaultDurationSec > 0 {
		req.DurationSec = spec.DefaultDurationSec
	}
	if req.Cache == "" {
		req.Cache = media.CacheDefault
	}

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
				job := &media.Job{
					ID:             newJobID(),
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
					WebhookURL:     req.WebhookURL,
					CreatedAt:      now,
					UpdatedAt:      now,
					CompletedAt:    &now,
					LatencyMS:      max(time.Since(start).Milliseconds(), 1),
				}
				if err := e.store.SaveJob(job); err != nil {
					return nil, err
				}
				_ = e.store.IncrCounter("cache_hits", 1)
				_ = e.store.RecordSpend(store.SpendEntry{
					Timestamp: now,
					JobID:     job.ID,
					Provider:  job.Provider,
					Model:     job.Model,
					CostUSD:   0,
					SavedUSD:  estimatedUSD,
					CacheHit:  true,
					DryRun:    job.DryRun,
				})
				go e.notifyWebhook(job)
				return job, nil
			}
		}
		if req.Cache == media.CacheOnly {
			return nil, ErrCacheMissOnly
		}
	}

	// 3. Dry-Run fast path: $0.00 live spend, deterministic valid artifact, budget still checked for max_cost_usd/per_job awareness
	if mode == media.ModeDryRun {
		if req.MaxCostUSD != nil && estimatedUSD > *req.MaxCostUSD+1e-9 {
			_ = e.store.IncrCounter("budget_rejections", 1)
			st := e.budget.Status()
			return nil, &budget.ExceededError{
				LimitType:           "max_cost_usd",
				EstimatedUSD:        estimatedUSD,
				LimitUSD:            *req.MaxCostUSD,
				RemainingDailyUSD:   st.DailyRemainingUSD,
				RemainingMonthlyUSD: st.MonthlyRemainingUSD,
				Message:             fmt.Sprintf("estimated cost $%.4f exceeds request max_cost_usd $%.4f", estimatedUSD, *req.MaxCostUSD),
			}
		}
		if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
			_ = e.store.IncrCounter("cache_misses", 1)
		}
		return e.executeDryRun(ctx, spec, req, cacheKey, estimatedUSD, start)
	}

	// 4. VCR replay fast path (offline zero-cost replay if cassette exists)
	if mode == media.ModeVCR {
		if cassette, data, found, err := e.vcr.Load(cacheKey); err == nil && found {
			return e.executeVCRReplay(ctx, spec, req, cacheKey, estimatedUSD, cassette, data, start)
		} else if err != nil {
			return nil, err
		} else if !e.vcr.RecordEnabled() {
			return nil, fmt.Errorf("vcr cassette not found for cache key %s and recording is disabled", cacheKey[:12])
		}
	}

	// 5. Hard USD Budget Circuit Breaker pre-flight reservation (before calling any paid vendor!)
	jobID := newJobID()
	res, err := e.budget.Reserve(jobID, estimatedUSD, req.MaxCostUSD)
	if err != nil {
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass && req.Cache != media.CacheRefresh {
		_ = e.store.IncrCounter("cache_misses", 1)
	}

	now := time.Now().UTC()
	job := &media.Job{
		ID:             jobID,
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
		WebhookURL:     req.WebhookURL,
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

	go e.runAsyncJob(runCtx, cancel, job, spec, res, mode, start)

	if req.Wait {
		return e.WaitJob(ctx, jobID)
	}
	return job, nil
}

func (e *Engine) executeDryRun(ctx context.Context, spec catalog.ModelSpec, req media.JobRequest, cacheKey string, estimatedUSD float64, start time.Time) (*media.Job, error) {
	data, ct, ext := media.GenerateSyntheticMedia(spec.Modality, cacheKey, spec.ID, req.Prompt)
	asset, err := e.vault.StoreBytes(ctx, data, spec.Modality, ct, ext, "dry-run://synthetic", spec.Provider, spec.ID, req.Prompt)
	if err != nil {
		return nil, err
	}
	_ = e.store.SaveAsset(asset)

	now := time.Now().UTC()
	job := &media.Job{
		ID:             newJobID(),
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
		Assets:         []media.Asset{asset},
		Attempts: []media.Attempt{{
			Provider:     spec.Provider,
			Model:        spec.ID,
			Status:       "dry-run-ok",
			EstimatedUSD: estimatedUSD,
			LatencyMS:    max(time.Since(start).Milliseconds(), 1),
		}},
		WebhookURL:  req.WebhookURL,
		CreatedAt:   now,
		UpdatedAt:   now,
		CompletedAt: &now,
		LatencyMS:   max(time.Since(start).Milliseconds(), 1),
	}
	if err := e.store.SaveJob(job); err != nil {
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass {
		_ = e.store.PutCache(cacheKey, job.ID)
	}
	_ = e.store.IncrCounter("dry_run_jobs", 1)
	_ = e.store.RecordSpend(store.SpendEntry{
		Timestamp: now,
		JobID:     job.ID,
		Provider:  spec.Provider,
		Model:     spec.ID,
		CostUSD:   0,
		SavedUSD:  0,
		DryRun:    true,
	})
	go e.notifyWebhook(job)
	return job, nil
}

func (e *Engine) executeVCRReplay(ctx context.Context, spec catalog.ModelSpec, req media.JobRequest, cacheKey string, estimatedUSD float64, cassette *vcr.Cassette, data []byte, start time.Time) (*media.Job, error) {
	asset, err := e.vault.StoreBytes(ctx, data, spec.Modality, cassette.ContentType, cassette.Extension, cassette.SourceURL, cassette.Provider, cassette.Model, req.Prompt)
	if err != nil {
		return nil, err
	}
	_ = e.store.SaveAsset(asset)

	now := time.Now().UTC()
	job := &media.Job{
		ID:             newJobID(),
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
			LatencyMS:    max(time.Since(start).Milliseconds(), 1),
		}},
		WebhookURL:  req.WebhookURL,
		CreatedAt:   now,
		UpdatedAt:   now,
		CompletedAt: &now,
		LatencyMS:   max(time.Since(start).Milliseconds(), 1),
	}
	if err := e.store.SaveJob(job); err != nil {
		return nil, err
	}
	if e.cfg.Cache.Enabled && req.Cache != media.CacheBypass {
		_ = e.store.PutCache(cacheKey, job.ID)
	}
	_ = e.store.IncrCounter("vcr_replays", 1)
	_ = e.store.RecordSpend(store.SpendEntry{
		Timestamp: now,
		JobID:     job.ID,
		Provider:  job.Provider,
		Model:     job.Model,
		CostUSD:   0,
		SavedUSD:  estimatedUSD,
		VCRReplay: true,
	})
	go e.notifyWebhook(job)
	return job, nil
}

func (e *Engine) runAsyncJob(ctx context.Context, cancel context.CancelFunc, job *media.Job, primary catalog.ModelSpec, initialRes *budget.Reservation, mode media.Mode, start time.Time) {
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
			nextRes, err := e.budget.Reserve(job.ID, candEst, job.Request.MaxCostUSD)
			if err != nil {
				job.Attempts = append(job.Attempts, media.Attempt{
					Provider:     cand.Provider,
					Model:        cand.ID,
					Status:       "budget_rejected",
					Error:        err.Error(),
					EstimatedUSD: candEst,
					LatencyMS:    time.Since(attemptStart).Milliseconds(),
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
				LatencyMS:    time.Since(attemptStart).Milliseconds(),
			})
			continue
		}

		job.Status = media.StatusRunning
		job.Provider = cand.Provider
		job.Model = cand.ID
		job.UpdatedAt = time.Now().UTC()
		_ = e.store.SaveJob(job)

		provReq := &provider.ProviderRequest{
			JobID:    job.ID,
			CacheKey: job.CacheKey,
			Model:    cand,
			Request:  job.Request,
		}

		resBytes, contentType, ext, sourceURL, remoteTaskID, mediaURLs, dlHeaders, err := e.invokeProvider(ctx, p, provReq)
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
				LatencyMS:    time.Since(attemptStart).Milliseconds(),
			})
			_ = e.store.SaveJob(job)
			continue
		}

		// Transition to mirroring into Auto-Mirror Vault
		job.Status = media.StatusMirroring
		job.RemoteTaskID = remoteTaskID
		job.UpdatedAt = time.Now().UTC()
		_ = e.store.SaveJob(job)

		assets, primaryRaw, primaryCT, primaryExt, primarySrc, mirrorErr := e.mirrorOutputs(ctx, resBytes, contentType, ext, sourceURL, mediaURLs, dlHeaders, cand, job.Request.Prompt)
		if mirrorErr != nil {
			lastErr = mirrorErr
			job.Attempts = append(job.Attempts, media.Attempt{
				Provider:     cand.Provider,
				Model:        cand.ID,
				RemoteTaskID: remoteTaskID,
				Status:       "mirror_failed",
				Error:        mirrorErr.Error(),
				EstimatedUSD: candEst,
				LatencyMS:    time.Since(attemptStart).Milliseconds(),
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
			LatencyMS:    time.Since(attemptStart).Milliseconds(),
		})
		job.UpdatedAt = now
		job.CompletedAt = &now
		job.LatencyMS = max(time.Since(start).Milliseconds(), 1)

		_ = e.store.SaveJob(job)
		if e.cfg.Cache.Enabled && job.Request.Cache != media.CacheBypass {
			_ = e.store.PutCache(job.CacheKey, job.ID)
		}
		if job.FallbackUsed {
			_ = e.store.IncrCounter("fallback_recoveries", 1)
		}
		_ = e.budget.Commit(activeRes, store.SpendEntry{
			Timestamp: now,
			JobID:     job.ID,
			Provider:  job.Provider,
			Model:     job.Model,
			CostUSD:   job.CostUSD,
		})
		e.broadcastDone(job)
		go e.notifyWebhook(job)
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
	e.broadcastDone(job)
	go e.notifyWebhook(job)
}

func (e *Engine) invokeProvider(ctx context.Context, p provider.Provider, req *provider.ProviderRequest) (
	raw []byte, contentType, ext, sourceURL, taskID string, mediaURLs []string, dlHeaders map[string]string, err error,
) {
	sub, err := p.Submit(ctx, req)
	if err != nil {
		return nil, "", "", "", "", nil, nil, err
	}
	if sub.Done {
		return sub.MediaBytes, sub.ContentType, sub.Extension, "", sub.TaskID, sub.MediaURLs, sub.DownloadHeaders, nil
	}

	pollInterval := e.cfg.PollIntervalDuration()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		pr, err := p.Poll(ctx, sub, req)
		if err != nil {
			return nil, "", "", "", sub.TaskID, nil, nil, err
		}
		switch pr.State {
		case media.StatusSucceeded:
			return pr.MediaBytes, pr.ContentType, pr.Extension, "", sub.TaskID, pr.MediaURLs, pr.DownloadHeaders, nil
		case media.StatusFailed:
			msg := pr.Error
			if msg == "" {
				msg = "upstream task failed"
			}
			return nil, "", "", "", sub.TaskID, nil, nil, errors.New(msg)
		case media.StatusCancelled:
			return nil, "", "", "", sub.TaskID, nil, nil, context.Canceled
		}
		select {
		case <-ctx.Done():
			_ = p.Cancel(context.Background(), sub)
			return nil, "", "", "", sub.TaskID, nil, nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (e *Engine) mirrorOutputs(ctx context.Context, raw []byte, contentType, ext, sourceURL string, mediaURLs []string, dlHeaders map[string]string, spec catalog.ModelSpec, prompt string) (
	[]media.Asset, []byte, string, string, string, error,
) {
	var assets []media.Asset
	var firstRaw []byte
	var firstCT, firstExt, firstSrc string

	if len(raw) > 0 {
		a, err := e.vault.StoreBytes(ctx, raw, spec.Modality, contentType, ext, sourceURL, spec.Provider, spec.ID, prompt)
		if err != nil {
			return nil, nil, "", "", "", err
		}
		_ = e.store.SaveAsset(a)
		assets = append(assets, a)
		firstRaw, firstCT, firstExt, firstSrc = raw, a.ContentType, a.Extension, sourceURL
	}
	for _, u := range mediaURLs {
		a, dlBytes, err := e.vault.MirrorURL(ctx, u, dlHeaders, spec.Modality, spec.Provider, spec.ID, prompt)
		if err != nil {
			return nil, nil, "", "", "", err
		}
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

func (e *Engine) notifyWebhook(job *media.Job) {
	if strings.TrimSpace(job.WebhookURL) == "" {
		return
	}
	b, err := json.Marshal(map[string]any{
		"event": "media.job." + string(job.Status),
		"job":   job,
	})
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodPost, job.WebhookURL, bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "muxgate-webhook/1.0")
	resp, err := e.httpClient.Do(req)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			job.WebhookSent = true
			_ = e.store.SaveJob(job)
		}
	}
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
