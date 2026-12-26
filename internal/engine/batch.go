package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/webhook"
)

// SubmitBatch schedules a bounded-concurrency matrix of media jobs with a per-batch hard USD breaker.
func (e *Engine) SubmitBatch(ctx context.Context, req media.BatchRequest) (*media.Batch, error) {
	if len(req.Items) == 0 {
		return nil, fmt.Errorf("batch must contain at least one item")
	}
	return e.startBatch(ctx, req, "batch", nil)
}

// SubmitManifestBatch ingests an Open AI Video Suite `shot-manifest.json` v1.0, renders every shot
// through MuxGate's dedup cache / fallback / auto-mirror pipeline, and outputs a resolved manifest
// pointing to durable `/assets/...` URIs.
func (e *Engine) SubmitManifestBatch(ctx context.Context, req media.ManifestBatchRequest) (*media.Batch, error) {
	m := req.Manifest
	if strings.TrimSpace(m.SchemaVersion) != "1.0" {
		return nil, fmt.Errorf("unsupported shot-manifest schema_version %q; expected \"1.0\"", m.SchemaVersion)
	}
	if len(m.Shots) == 0 {
		return nil, fmt.Errorf("shot-manifest.json must contain at least one shot")
	}

	defaultModel := strings.TrimSpace(req.Model)
	if defaultModel == "" {
		defaultModel = e.defaultModel(media.ModalityVideo)
	}
	resolution := strings.TrimSpace(req.Resolution)
	if resolution == "" {
		resolution = "1080p"
	}
	aspectRatio := strings.TrimSpace(m.AspectRatio)
	if aspectRatio == "" {
		aspectRatio = "16:9"
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" {
		projectID = strings.TrimSpace(m.ProjectID)
	}

	items := make([]media.BatchItemRequest, 0, len(m.Shots))
	for i, shot := range m.Shots {
		shotID := strings.TrimSpace(shot.ID)
		if shotID == "" {
			shotID = fmt.Sprintf("shot-%03d", i+1)
		}
		prompt := ""
		if shot.Prompt != nil {
			prompt = strings.TrimSpace(*shot.Prompt)
		}
		if prompt == "" {
			prompt = strings.TrimSpace(shot.Title)
		}
		if prompt == "" {
			prompt = "Cinematic shot " + shotID
		}

		dur := shot.TimelineOutS - shot.TimelineInS
		if dur <= 0 {
			dur = shot.SourceOutS - shot.SourceInS
		}
		if dur <= 0 {
			dur = 5
		}
		if dur > 30 {
			dur = 30
		}

		model := strings.TrimSpace(shot.Model)
		if model == "" {
			model = defaultModel
		}
		shotRes := strings.TrimSpace(shot.Resolution)
		if shotRes == "" {
			shotRes = resolution
		}
		shotAudio := req.Audio
		if shot.Audio != nil {
			shotAudio = *shot.Audio
		}

		jr := media.JobRequest{
			Model:             model,
			Modality:          media.ModalityVideo,
			Prompt:            prompt,
			DurationSec:       math.Round(dur*100) / 100,
			Resolution:        shotRes,
			AspectRatio:       aspectRatio,
			Audio:             shotAudio,
			Seed:              shot.Seed,
			ReferenceAssetIDs: append([]string(nil), shot.ReferenceAssetIDs...),
			FallbackModels:    append([]string(nil), req.FallbackModels...),
			Cache:             req.Cache,
			ProjectID:         projectID,
		}
		items = append(items, media.BatchItemRequest{
			ID:      shotID,
			Title:   shot.Title,
			Request: jr,
		})
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(m.Title)
	}
	if name == "" {
		name = "shot-manifest batch"
	}

	mCopy := cloneShotManifest(&m)
	batchReq := media.BatchRequest{
		Name:           name,
		ProjectID:      projectID,
		Concurrency:    req.Concurrency,
		MaxCostUSD:     req.MaxCostUSD,
		DefaultModel:   defaultModel,
		FallbackModels: req.FallbackModels,
		WebhookURL:     req.WebhookURL,
		WebhookSecret:  req.WebhookSecret,
		Wait:           req.Wait,
		Items:          items,
	}
	return e.startBatch(ctx, batchReq, "shot-manifest", mCopy)
}

func (e *Engine) startBatch(ctx context.Context, req media.BatchRequest, source string, sourceManifest *media.ShotManifest) (*media.Batch, error) {
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	if concurrency > 16 {
		concurrency = 16
	}
	if concurrency > len(req.Items) {
		concurrency = len(req.Items)
	}

	projectID := store.NormalizeProjectID(req.ProjectID)
	whURL, whSecret := e.resolveWebhook(req.WebhookURL, req.WebhookSecret, projectID)

	items := make([]media.BatchItem, len(req.Items))
	normalizedReqs := make([]media.JobRequest, len(req.Items))
	for i, it := range req.Items {
		itemID := strings.TrimSpace(it.ID)
		if itemID == "" {
			itemID = fmt.Sprintf("item-%03d", i+1)
		}
		jr := it.Request
		if strings.TrimSpace(jr.Model) == "" {
			if strings.TrimSpace(req.DefaultModel) != "" {
				jr.Model = req.DefaultModel
			} else {
				jr.Model = e.defaultModel(jr.Modality)
			}
		}
		if len(jr.FallbackModels) == 0 && len(req.FallbackModels) > 0 {
			jr.FallbackModels = append([]string(nil), req.FallbackModels...)
		}
		if jr.ProjectID == "" {
			jr.ProjectID = projectID
		}
		jr.Wait = true
		normalizedReqs[i] = jr
		items[i] = media.BatchItem{
			Index:  i,
			ID:     itemID,
			Title:  it.Title,
			Status: media.StatusQueued,
			Model:  jr.Model,
		}
	}

	now := time.Now().UTC()
	batch := &media.Batch{
		ID:             newBatchID(),
		Name:           req.Name,
		ProjectID:      projectID,
		Source:         source,
		Status:         media.BatchStatusRunning,
		Concurrency:    concurrency,
		MaxCostUSD:     req.MaxCostUSD,
		Total:          len(items),
		Items:          items,
		WebhookURL:     whURL,
		SourceManifest: sourceManifest,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := e.store.SaveBatch(batch); err != nil {
		return nil, err
	}
	e.events.Publish("batch.created", projectID, map[string]any{
		"id":          batch.ID,
		"name":        batch.Name,
		"source":      batch.Source,
		"total":       batch.Total,
		"concurrency": batch.Concurrency,
		"project_id":  batch.ProjectID,
	})

	go e.runBatch(batch, normalizedReqs, whURL, whSecret, time.Now())

	if req.Wait {
		return e.WaitBatch(ctx, batch.ID)
	}
	return batch, nil
}

func (e *Engine) runBatch(batch *media.Batch, reqs []media.JobRequest, whURL, whSecret string, start time.Time) {
	var (
		mu              sync.Mutex
		committedEstUSD float64
		inflightMu      sync.Mutex
		inflightKeys    = make(map[string]chan struct{})
	)

	// Per-cacheKey singleflight ensures duplicate items inside the same concurrent batch
	// wait for the first copy to populate cache and then hit at $0.00!
	acquireKey := func(cacheKey string) (release func()) {
		if cacheKey == "" {
			return func() {}
		}
		for {
			inflightMu.Lock()
			ch, busy := inflightKeys[cacheKey]
			if !busy {
				done := make(chan struct{})
				inflightKeys[cacheKey] = done
				inflightMu.Unlock()
				return func() {
					inflightMu.Lock()
					delete(inflightKeys, cacheKey)
					close(done)
					inflightMu.Unlock()
				}
			}
			inflightMu.Unlock()
			<-ch
		}
	}

	workCh := make(chan int, len(reqs))
	for i := range reqs {
		workCh <- i
	}
	close(workCh)

	var wg sync.WaitGroup
	for w := 0; w < batch.Concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range workCh {
				jr := reqs[idx]

				// Pre-compute cache key & price estimate for batch hard-breaker check
				var cacheKey string
				var itemEst float64
				if spec, ok := e.catalog.Resolve(jr.Model); ok {
					jrCopy := jr
					jrCopy.Model = spec.ID
					if jrCopy.Modality == "" {
						jrCopy.Modality = spec.Modality
					}
					if jrCopy.DurationSec <= 0 && spec.DefaultDurationSec > 0 {
						jrCopy.DurationSec = spec.DefaultDurationSec
					}
					cacheKey = media.ComputeCacheKey(spec.Provider, jrCopy)
					if er, err := e.catalog.Estimate(media.EstimateRequest{
						Model:       spec.ID,
						Modality:    spec.Modality,
						Prompt:      jrCopy.Prompt,
						DurationSec: jrCopy.DurationSec,
						Resolution:  jrCopy.Resolution,
						AspectRatio: jrCopy.AspectRatio,
						Audio:       jrCopy.Audio,
						Count:       jrCopy.Count,
					}, e.registry.IsConfigured); err == nil {
						itemEst = er.Primary.EstimatedUSD
					}
				}

				releaseKey := acquireKey(cacheKey)

				// Check whether item will hit cache (marginal cost $0.00) or consume batch USD budget
				willHitCache := false
				if cacheKey != "" && e.cfg.Cache.Enabled && jr.Cache != media.CacheBypass && jr.Cache != media.CacheRefresh {
					if cached, hit := e.store.LookupCache(cacheKey); hit && e.assetsExist(cached.Assets) {
						willHitCache = true
					}
				}

				budgetExceeded := false
				reservedBatchCost := 0.0
				mu.Lock()
				if !willHitCache && batch.MaxCostUSD != nil && *batch.MaxCostUSD >= 0 {
					if committedEstUSD+itemEst > *batch.MaxCostUSD+1e-9 {
						budgetExceeded = true
						batch.BudgetTripped = true
					} else {
						committedEstUSD += itemEst
						reservedBatchCost = itemEst
					}
				}
				if !budgetExceeded {
					batch.Items[idx].Status = media.StatusRunning
				}
				mu.Unlock()

				if budgetExceeded {
					releaseKey()
					errMsg := fmt.Sprintf("batch max_cost_usd ($%.2f) exceeded before item %s (est $%.4f)", *batch.MaxCostUSD, batch.Items[idx].ID, itemEst)
					mu.Lock()
					batch.Items[idx].Status = media.StatusFailed
					batch.Items[idx].EstimatedUSD = itemEst
					batch.Items[idx].Error = errMsg
					batch.Failed++
					batch.Completed++
					batch.UpdatedAt = time.Now().UTC()
					_ = e.store.SaveBatch(batch)
					mu.Unlock()
					_ = e.store.IncrProjectCounter(batch.ProjectID, "budget_rejections", 1)
					e.events.Publish("budget.rejected", batch.ProjectID, map[string]any{
						"batch_id":      batch.ID,
						"item_id":       batch.Items[idx].ID,
						"limit_type":    "batch_max_cost_usd",
						"estimated_usd": itemEst,
						"limit_usd":     *batch.MaxCostUSD,
						"message":       errMsg,
					})
					continue
				}

				job, err := e.submitInternal(context.Background(), jr, batch.ID)
				releaseKey()

				mu.Lock()
				if err != nil {
					committedEstUSD -= reservedBatchCost
					batch.Items[idx].Status = media.StatusFailed
					batch.Items[idx].EstimatedUSD = itemEst
					batch.Items[idx].Error = err.Error()
					batch.Failed++
					batch.Completed++
				} else {
					if job.CacheHit || job.Status != media.StatusSucceeded {
						committedEstUSD -= reservedBatchCost
					}
					it := &batch.Items[idx]
					it.JobID = job.ID
					it.Status = job.Status
					it.Model = job.Model
					it.Provider = job.Provider
					it.CacheHit = job.CacheHit
					it.FallbackUsed = job.FallbackUsed
					it.EstimatedUSD = job.EstimatedUSD
					it.CostUSD = job.CostUSD
					it.SavedUSD = job.SavedUSD
					it.Error = job.Error
					it.LatencyMS = job.LatencyMS
					if len(job.Assets) > 0 {
						it.AssetURL = job.Assets[0].URL
						it.AssetID = job.Assets[0].ID
						it.SHA256 = job.Assets[0].SHA256
					}
					batch.EstimatedUSD = round4(batch.EstimatedUSD + job.EstimatedUSD)
					batch.CostUSD = round4(batch.CostUSD + job.CostUSD)
					batch.SavedUSD = round4(batch.SavedUSD + job.SavedUSD)
					if job.CacheHit {
						batch.Cached++
					}
					if job.Status == media.StatusSucceeded {
						batch.Succeeded++
					} else {
						batch.Failed++
					}
					batch.Completed++
				}
				batch.UpdatedAt = time.Now().UTC()
				_ = e.store.SaveBatch(batch)
				snap := map[string]any{
					"id":        batch.ID,
					"completed": batch.Completed,
					"total":     batch.Total,
					"succeeded": batch.Succeeded,
					"failed":    batch.Failed,
					"cached":    batch.Cached,
					"saved_usd": batch.SavedUSD,
					"cost_usd":  batch.CostUSD,
				}
				mu.Unlock()
				e.events.Publish("batch.progress", batch.ProjectID, snap)
			}
		}()
	}
	wg.Wait()

	now := time.Now().UTC()
	if batch.Failed == 0 {
		batch.Status = media.BatchStatusCompleted
	} else if batch.Succeeded == 0 {
		batch.Status = media.BatchStatusFailed
	} else {
		batch.Status = media.BatchStatusPartial
	}
	batch.ResolvedManifest = buildResolvedManifest(batch)
	batch.UpdatedAt = now
	batch.CompletedAt = &now
	batch.LatencyMS = max(time.Since(start).Milliseconds(), 1)
	_ = e.store.SaveBatch(batch)

	e.events.Publish("batch.completed", batch.ProjectID, batch)
	e.broadcastBatchDone(batch)

	if strings.TrimSpace(whURL) != "" {
		batchID := batch.ID
		evName := "media.batch." + string(batch.Status)
		e.webhooks.DispatchAsync(webhook.DispatchRequest{
			Event:     evName,
			TargetURL: whURL,
			Secret:    whSecret,
			BatchID:   batchID,
			ProjectID: batch.ProjectID,
			Payload: map[string]any{
				"event": evName,
				"batch": batch,
			},
			OnComplete: func(delivered bool) {
				if delivered {
					if cur, ok := e.store.GetBatch(batchID); ok {
						cur.WebhookSent = true
						_ = e.store.SaveBatch(cur)
					}
				}
			},
		})
	}
}

// WaitBatch blocks until batchID reaches a terminal state or ctx is cancelled.
func (e *Engine) WaitBatch(ctx context.Context, batchID string) (*media.Batch, error) {
	if b, ok := e.store.GetBatch(batchID); ok && b.Status.IsTerminal() {
		return b, nil
	}
	ch := make(chan *media.Batch, 1)
	e.mu.Lock()
	if b, ok := e.store.GetBatch(batchID); ok && b.Status.IsTerminal() {
		e.mu.Unlock()
		return b, nil
	}
	e.batchWaiters[batchID] = append(e.batchWaiters[batchID], ch)
	e.mu.Unlock()

	select {
	case b := <-ch:
		return b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *Engine) broadcastBatchDone(batch *media.Batch) {
	e.mu.Lock()
	waiters := e.batchWaiters[batch.ID]
	delete(e.batchWaiters, batch.ID)
	e.mu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- batch:
		default:
		}
	}
}

func buildResolvedManifest(batch *media.Batch) *media.ShotManifest {
	if batch.SourceManifest != nil {
		res := cloneShotManifest(batch.SourceManifest)
		res.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
		if res.Metadata == nil {
			res.Metadata = map[string]any{}
		}
		res.Metadata["muxgate"] = map[string]any{
			"batch_id":       batch.ID,
			"project_id":     batch.ProjectID,
			"succeeded":      batch.Succeeded,
			"failed":         batch.Failed,
			"cached":         batch.Cached,
			"cost_usd":       batch.CostUSD,
			"saved_usd":      batch.SavedUSD,
			"budget_tripped": batch.BudgetTripped,
		}
		for i := range res.Shots {
			if i >= len(batch.Items) {
				break
			}
			it := batch.Items[i]
			if it.AssetURL != "" {
				res.Shots[i].SourceURI = it.AssetURL
			}
			if res.Shots[i].Metadata == nil {
				res.Shots[i].Metadata = map[string]any{}
			}
			res.Shots[i].Metadata["muxgate_job_id"] = it.JobID
			res.Shots[i].Metadata["muxgate_asset_id"] = it.AssetID
			res.Shots[i].Metadata["muxgate_sha256"] = it.SHA256
			res.Shots[i].Metadata["muxgate_cache_hit"] = it.CacheHit
			res.Shots[i].Metadata["muxgate_model"] = it.Model
		}
		return res
	}

	// Synthesize a valid shot-manifest.json v1.0 even for plain batch submissions
	shots := make([]media.ShotManifestShot, 0, len(batch.Items))
	cursor := 0.0
	for _, it := range batch.Items {
		dur := 5.0
		title := it.Title
		if title == "" {
			title = it.ID
		}
		cut := "cut"
		shots = append(shots, media.ShotManifestShot{
			ID:            it.ID,
			Title:         title,
			SourceURI:     it.AssetURL,
			SourceInS:     0,
			SourceOutS:    dur,
			TimelineInS:   cursor,
			TimelineOutS:  cursor + dur,
			Speed:         1,
			TransitionIn:  &cut,
			TransitionOut: &cut,
			Model:         it.Model,
			Metadata: map[string]any{
				"muxgate_job_id":    it.JobID,
				"muxgate_asset_id":  it.AssetID,
				"muxgate_sha256":    it.SHA256,
				"muxgate_cache_hit": it.CacheHit,
			},
		})
		cursor += dur
	}
	return &media.ShotManifest{
		SchemaVersion: "1.0",
		SourceTool:    "muxgate",
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		ProjectID:     batch.ProjectID,
		Title:         batch.Name,
		FPS:           30,
		AspectRatio:   "16:9",
		Tracks:        []media.ShotManifestTrack{{ID: "v1", Kind: "video", Name: "V1 Main"}},
		Shots:         shots,
		Metadata: map[string]any{
			"muxgate": map[string]any{
				"batch_id":   batch.ID,
				"project_id": batch.ProjectID,
				"succeeded":  batch.Succeeded,
				"failed":     batch.Failed,
				"cached":     batch.Cached,
				"cost_usd":   batch.CostUSD,
				"saved_usd":  batch.SavedUSD,
			},
		},
	}
}

func cloneShotManifest(m *media.ShotManifest) *media.ShotManifest {
	if m == nil {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		cp := *m
		return &cp
	}
	var out media.ShotManifest
	if err := json.Unmarshal(raw, &out); err != nil {
		cp := *m
		return &cp
	}
	return &out
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
